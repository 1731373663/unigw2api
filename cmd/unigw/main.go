// main.go workbuddy2api 入口：加载配置、构建 pool、起调度器与 HTTP 服务。
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"unigw2api/integration"

	codeartauth "unigw2api/codearts/auth"
	codeartpool "unigw2api/codearts/pool"
	codeartscheduler "unigw2api/codearts/scheduler"
	codeartserver "unigw2api/codearts/server"
	codeartupstream "unigw2api/codearts/upstream"
	"unigw2api/gui/api"
	"unigw2api/gui/authstore"
	guiconfig "unigw2api/gui/config"
	"unigw2api/gui/gateway"
	"unigw2api/gui/ops"
	"unigw2api/gui/webui"
	guipstream "unigw2api/gui/workbuddy"
	"unigw2api/internal/auth"
	"unigw2api/internal/buildinfo"
	"unigw2api/internal/metrics"
	"unigw2api/internal/pool"
	"unigw2api/internal/provider"
	"unigw2api/internal/redisstore"
	"unigw2api/internal/scheduler"
	"unigw2api/internal/server"
	"unigw2api/internal/session"
	"unigw2api/internal/upstream"
)

// modelJSONPath 由 state.json 路径推导 model.json 路径（同目录同名换缀）：
// 两者同为数据目录持久化物（Docker ./data volume），配套而非各自配置。
// state 路径为空（纯内存测试形态）→ 空 = 禁用 model.json 落盘（内存 + 种子仍可用）。
func modelJSONPath(stateFile string) string {
	if stateFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(stateFile), "model.json")
}

func main() {
	cfgPath := flag.String("config", "config.json", "path to config json")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := Load(*cfgPath)
	if err != nil {
		// 配置文件不存在时给一次机会用纯默认 + env
		if errors.Is(err, os.ErrNotExist) {
			log.Printf("config %s not found, using defaults+env", *cfgPath)
			cfg, err = Load("")
		}
		if err != nil {
			log.Fatalf("load config: %v", err)
		}
	}

	auths, err := auth.LoadDir(cfg.AuthDir)
	if err != nil {
		log.Fatalf("load auths: %v", err)
	}
	log.Printf("loaded %d account(s) from %s", len(auths), cfg.AuthDir)

	// global realm 路由开关（config global.enabled，缺省 true）：注入 auth 包全局闸。
	// Realm()/IsGlobal() 先过此闸——显式 false 时恒 cn（逃生门：纯 CN 锁定的第一道闸）。
	auth.SetGlobalEnabled(cfg.Global.Enabled)

	// model.json 本地缓存接线（context_length 四级查找链第 3 级）：数据目录与
	// state.json 同风格（Docker volume 持久化路径 ./data）。首次缺失/损坏自动回落
	// 仓库种子 embed；models.dev 按需拉取成功后原子写回。
	upstream.SetModelCatalogPath(modelJSONPath(cfg.StateFile))
	pool.SetAccountModelSettingsPath(filepath.Join(filepath.Dir(cfg.StateFile), "account_models.json"))

	// redisstore：未配置/连接失败 → Noop（纯内存模式，一切功能照常）。
	store := redisstore.New(cfg.Upstash.URL, cfg.Upstash.Token)

	p := pool.New(cfg.StateFile)
	defer p.Close() // 进程退出前停后台落盘 goroutine + 最后补一次落盘（FIX-4:goroutine 泄漏）
	p.SetStore(store)
	p.RestoreFromSnapshot() // 择新恢复：Redis 快照比本地新才采用，否则本地优先
	p.SyncToDir(auths)      // 与 auths 目录对齐：新账号加入、已删除文件账号剔除（状态保留）

	// 熔断器 + 在途上限 + 三因子加权调优（从 config 注入，非正值回退默认）。
	p.SetBreaker(cfg.Pool.BreakerThreshold, cfg.BreakerCooldownDur, cfg.BreakerCooldownMaxD)
	// 连败降权（issue #114）：ErrClient/传输层连败 N 次临时出池。
	p.SetDegrade(cfg.Pool.DegradeThreshold, cfg.DegradeCooldownDur, cfg.DegradeCooldownMaxD)
	p.SetMaxInFlight(cfg.Pool.MaxInFlight)
	p.SetMaxInFlightGlobal(cfg.Pool.MaxInFlightGlobal) // global 域在途分档（WAF 403 修复 P1-1，默认 2）
	p.SetSoftRateMax(cfg.SoftRateMaxDur)               // 软冷却指数退避封顶（soft_rate_max，默认 2h）
	p.SetWeights(cfg.Pool.IdleWeightPerHour, cfg.Pool.IdleWeightMax)
	p.SetModelAllowedHook(func(uid, model string) bool {
		return pool.GetAccountModelSettings(uid).ModelEnabled(model)
	})

	// 会话粘性路由（可配关闭）。
	var sessRouter *session.Router
	redisMode := "noop"
	if _, ok := store.(redisstore.Noop); !ok {
		redisMode = "upstash"
	}
	if cfg.SessionSticky.Enabled {
		sessRouter = session.New(session.Config{
			TTL:        cfg.SessionTTL,
			GCInterval: cfg.SessionGCInterval,
			Store:      store,
			Available:  p.AvailableUIDs,
			// 按模型的可用性口径：绑定号在当前模型被 6004 限额时重分配，
			// 而不是被钉在这个号上反复失败。
			// realm 感知闭包：带前缀模型名按 realm 过滤可用账号（跨 realm 不泄漏，
			// 见 wiring.go）；裸名走 cn（现状零回归）。
			AvailableForModel: realmAwareAvailableForModel(p),
		})
		sessRouter.LoadFromStore() // 启动时从 Redis 恢复粘性（读操作仅此处）
		sessRouter.StartGC()
		defer sessRouter.StopGC()
	}
	sessCount := func() int {
		if sessRouter != nil {
			return sessRouter.Count()
		}
		return 0
	}

	up := upstream.New()
	// 短 RPC 总时长上限（refresh/checkin/balance/FetchModels），语义不变。
	up.HTTP.Timeout = time.Duration(cfg.Upstream.TimeoutSeconds) * time.Second
	// 聊天 SSE 首字节前（响应头）上限：cfg 已 normalize（缺省回落 timeout_seconds）。
	up.HeaderTimeout = time.Duration(cfg.Upstream.HeaderTimeoutSeconds) * time.Second
	if tr, ok := up.ChatHTTP.Transport.(*http.Transport); ok {
		tr.ResponseHeaderTimeout = up.HeaderTimeout
	}
	// 聊天 SSE 流中空闲上限（S3 空闲监控读取）。
	up.IdleTimeout = time.Duration(cfg.Upstream.IdleTimeoutSeconds) * time.Second
	up.SanitizeFingerprints = cfg.Features.SanitizeBlacklistFingerprints
	// 出站产品名归一的目标名（空 = 内置默认）：请求体里自称的客户端产品名整词
	// 替换为该值，打断上游按连续文本片段做的渠道指纹匹配（见 upstream/brand.go）。
	upstream.SetBrandAlias(cfg.Upstream.BrandAlias)
	// 出站 UA（A 段）：非空才做显式覆盖，空 = 默认 WorkBuddy 三段式
	// `WorkBuddy/<client_version> WorkBuddy/<client_version> CLI/<cli_version>`。
	up.UserAgent = cfg.Upstream.UserAgent
	// 版本段（upstream.client_version / cli_version）：空 = 各走内置默认。
	up.ClientVersion = cfg.Upstream.ClientVersion
	up.CliVersion = cfg.Upstream.CliVersion
	// 设备风控头（X-Device-Token）全局兜底 + 文件读取路径；空 = 不注入。
	up.DeviceToken = cfg.Upstream.DeviceToken
	up.DeviceTokenFile = cfg.Upstream.DeviceTokenFile
	// 用量归属头（X-Product/X-IDE-*）+ 客户端 IP 透传开关（见 ChatHeaders / handler）。
	up.ClientName = cfg.Upstream.ClientName
	up.PassthroughIP = cfg.Upstream.PassthroughIP
	// global realm 双域路由（config global 段）：base 空回落内置默认 https://www.workbuddy.ai；
	// GlobalEnabled 与 auth 包开关一致（双保险第二道闸在 upstream.globalOn）。
	up.ChatBaseGlobal = cfg.Global.ChatBase
	up.BillingBaseGlobal = cfg.Global.BillingBase
	up.GlobalEnabled = cfg.Global.Enabled

	sch := scheduler.New(scheduler.Config{
		Pool:                p,
		Upstream:            up,
		CheckinHours:        cfg.Schedule.CheckinHours,
		TravelHours:         cfg.Schedule.TravelHours,
		ActivityHours:       cfg.Schedule.ActivityHours,
		KeepaliveHours:      cfg.Schedule.KeepaliveHours,
		SchoolHours:         cfg.Schedule.SchoolHours,
		CatHours:            cfg.Schedule.CatHours,
		ActivityReportCount: cfg.Schedule.ActivityReportCount,
		ExpiringSoonWindow:  cfg.ExpiringSoonDur, // 快过期积分优先消耗（issue:积分过期）
		CheckinDisabled:     !cfg.Schedule.CheckinEnabled,
		TravelDisabled:      !cfg.Schedule.TravelEnabled,
		ActivityDisabled:    !cfg.Schedule.ActivityEnabled,
		KeepaliveDisabled:   !cfg.Schedule.KeepaliveEnabled,
		SchoolDisabled:      !cfg.Schedule.SchoolEnabled,
		CatDisabled:         !cfg.Schedule.CatEnabled,
	})
	switch {
	case !cfg.Schedule.CheckinEnabled:
		log.Printf("签到已禁用（schedule.checkin_enabled=false）")
	default:
		log.Printf("签到已启用：%v 点（签到 + 余额查询解冻）", cfg.Schedule.CheckinHours)
	}
	switch {
	case !cfg.Schedule.TravelEnabled:
		log.Printf("猫猫旅行已禁用（schedule.travel_enabled=false）")
	default:
		log.Printf("猫猫旅行已启用：%v 点（独立排程：领养 / 派出 / 领奖）", cfg.Schedule.TravelHours)
	}
	switch {
	case !cfg.Schedule.ActivityEnabled:
		log.Printf("活跃上报已禁用（schedule.activity_enabled=false）")
	default:
		log.Printf("活跃上报已启用：%v 点（每号 %d 条，点亮连登 + 补满领猫对话门槛）", cfg.Schedule.ActivityHours, cfg.Schedule.ActivityReportCount)
	}
	if !cfg.Schedule.KeepaliveEnabled {
		log.Printf("token 保活已禁用（schedule.keepalive_enabled=false）")
	} else {
		log.Printf("token 保活已启用：%v 点", cfg.Schedule.KeepaliveHours)
	}
	if !cfg.Schedule.SchoolEnabled {
		log.Printf("开学季任务已禁用（schedule.school_enabled=false）")
	} else {
		log.Printf("开学季任务已启用：%v 点（school_open_day_2026.py ALL --run --yes）", cfg.Schedule.SchoolHours)
	}
	if !cfg.Schedule.CatEnabled {
		log.Printf("夜猫子任务已禁用（schedule.cat_enabled=false）")
	} else {
		log.Printf("夜猫子任务已启用：%v 点（task_runner.py ALL --yes --only black_cat）", cfg.Schedule.CatHours)
	}

	// 请求统计收集器：网关是所有流量的必经点，在此采集（含绕过面板的客户端）。
	var metricsCollector *metrics.Collector
	if cfg.Server.MetricsEnabled {
		metricsCollector = metrics.New(cfg.Server.MetricsFile)
		defer metricsCollector.Flush() // 退出前落盘
	}

	var codeArts *integration.CodeArtsAdapter
	var codeArtsHandler *codeartserver.Handler
	if cfg.CodeArtsEnabled {
		caAuths, caErr := codeartauth.LoadDir(cfg.AuthDir)
		if caErr != nil {
			log.Fatalf("load CodeArts auths: %v", caErr)
		}
		caPool, caErr := codeartpool.New(caAuths, codeartpool.Config{
			MaxConcurrent:   cfg.MaxConcurrent,
			LoginConfig:     codeartupstream.DefaultLoginConfig(),
			UpstreamTimeout: time.Duration(cfg.Upstream.TimeoutSeconds) * time.Second,
		}, cfg.StateFile+".codearts.json")
		if caErr != nil {
			log.Fatalf("build CodeArts pool: %v", caErr)
		}
		caUp := codeartupstream.New(time.Duration(cfg.Upstream.TimeoutSeconds) * time.Second)
		caUp.SetBenefitAutoClaim(cfg.CodeArts.BenefitAutoClaim)
		caHandler := codeartserver.NewHandler(codeartserver.Config{
			Pool:              caPool,
			Upstream:          caUp,
			APIKey:            cfg.APIKey,
			MaxRotate:         3,
			DefaultModel:      "GLM-5.2",
			AuthDir:           cfg.AuthDir,
			Listen:            cfg.Listen,
			OAuthClient:       codeartupstream.New(15 * time.Second),
			LoginConfig:       codeartupstream.DefaultLoginConfig(),
			OAuthCallbackHost: cfg.CodeArts.OAuthCallbackHost,
			QueueMaxAttempts:  30,
			ConvStateFile:     cfg.StateFile + ".codearts.chats.json",
			SoftCooldown:      cfg.SoftRateDur,
			HistoryFile:       cfg.StateFile + ".codearts.history.jsonl",
			HistoryLimit:      500,
		})
		codeArts = integration.NewCodeArtsAdapter(caHandler)
		codeArtsHandler = caHandler
		go codeartscheduler.New(codeartscheduler.Config{
			Pool: caPool, Enabled: cfg.CodeArts.WatchEnabled,
			CreditsAutoClaim: cfg.CodeArts.CreditsAutoClaim,
		}).Run(ctx)
		caHandler.StartAvailabilityProber(ctx)
		log.Printf("CodeArts namespace enabled (%d account(s))", len(caAuths))
	}

	providerClient := provider.New(cfg.Providers)
	gatewayHandler := server.NewHandler(server.Config{
		Service: "unigw2api",
		ExtraReadiness: func() (int, int, bool) {
			if codeArtsHandler == nil {
				return 0, 0, false
			}
			return codeArtsHandler.Readiness()
		},
		Pool:         p,
		Upstream:     up,
		APIKey:       cfg.APIKey,
		Session:      sessRouter,
		StickyCount:  sessCount,
		RedisMode:    redisMode,
		SoftCooldown: cfg.SoftRateDur,
		PromptMode:   cfg.Prompt.Mode,
		PromptText:   cfg.PromptText,
		MaxBodyBytes: int64(cfg.Server.MaxBodyMB) << 20, // MB → 字节
		// global realm 开关（handler 侧第三道闸：modelList 据此决定是否列 global 名单）。
		GlobalEnabled: cfg.Global.Enabled,
		Providers:     providerClient,
		CodeArtsModelEntries: func(ctx context.Context) []map[string]any {
			if codeArts == nil {
				return nil
			}
			return codeArts.ModelEntries(ctx)
		},
		CodeArtsChat: func(w http.ResponseWriter, r *http.Request, body []byte, publicModel, bareModel string, stream bool) {
			if codeArts == nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"message":"CodeArts namespace is disabled","type":"api_error","code":"provider_disabled"}}`))
				return
			}
			codeArts.Chat(w, r, body, publicModel, bareModel, stream)
		},
		Metrics: metricsCollector,
	})

	if cfg.Server.MetricsEnabled {
		log.Printf("请求统计: 已启用 → %s（GET /v1/stats）", cfg.Server.MetricsFile)
	} else {
		log.Printf("请求统计: 已禁用（server.metrics_enabled=false）")
	}

	go sch.Run(ctx)

	var adminHandler http.Handler
	if cfg.GUIEnabled {
		adminHandler, err = guiAdminHandler(cfg, *cfgPath, codeArtsHandler, func() error {
			accounts, loadErr := auth.LoadDir(cfg.AuthDir)
			if loadErr != nil {
				return loadErr
			}
			p.SyncToDir(accounts)
			return nil
		})
		if err != nil {
			log.Fatalf("build GUI: %v", err)
		}
	}
	root := unifiedRouter(gatewayHandler, adminHandler, codeArtsHandler)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           root,
		ReadHeaderTimeout: 30 * time.Second,
		// ReadTimeout 覆盖整个请求读取（含 body）：防慢速 body 拖死连接。
		// 取值大于 MaxBodyMB 在常规带宽下的上传耗时；聊天请求体上限默认 8MB。
		ReadTimeout: 60 * time.Second,
		// IdleTimeout keep-alive 空闲连接回收：配合 ctx 传播（FIX-2）防连接泄漏堆积。
		// 注意：SSE 流式响应期间连接非空闲，不受此项掐断；不设全局 WriteTimeout
		// （长流式生成合法时长可达数分钟，全局 WriteTimeout 会误杀在途 SSE）。
		IdleTimeout: 120 * time.Second,
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		p.Flush() // 信号触发：先落盘再做优雅停机
		// Flush 已把最后一笔状态快照提交给 Redis（fire-and-forget）；store.Close
		// 等 Upstash 在途/排队写排空再关连接——最后一笔镜像必须写完才退出（发现 4）。
		// Noop 的 Close 是空操作；单写上限 5s × 上限 8，Close 内部另有超时兜底。
		if cErr := store.Close(); cErr != nil {
			log.Printf("WARN: [server] redisstore close: %v", cErr)
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	if cfg.Global.Enabled {
		log.Printf("global realm 已启用（chat_base=%q billing_base=%q，空=默认 workbuddy.ai）",
			cfg.Global.ChatBase, cfg.Global.BillingBase)
	} else {
		log.Printf("global realm 已禁用（config global.enabled=false，纯 CN）")
	}
	log.Printf("unigw2api listening on %s (gui=%v codearts=%v)", cfg.Listen, cfg.GUIEnabled, cfg.CodeArtsEnabled)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http: %v", err)
	}
	<-shutdownDone
	log.Printf("bye")
}

func guiAdminHandler(cfg *Config, cfgPath string, codeArts http.Handler, reload func() error) (http.Handler, error) {
	userCfg, err := guiconfig.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	userCfg.Listen = cfg.Listen
	userCfg.GatewayURL = loopbackURL(cfg.Listen)
	userCfg.UpstreamAuthDir = cfg.AuthDir
	userCfg.UpstreamConfigFile = cfgPath
	userCfg.GatewayAPIKey = cfg.APIKey
	userCfg.CodeArtsEnabled = cfg.CodeArtsEnabled
	userCfg.TimeoutSeconds = cfg.Upstream.TimeoutSeconds
	if err := userCfg.LoadStoredCredentials(); err != nil {
		return nil, err
	}

	store, err := authstore.New(userCfg.UpstreamAuthDir)
	if err != nil {
		return nil, err
	}
	gw := gateway.New(userCfg.GatewayURL, func() string { return cfg.APIKey }, userCfg.Timeout())
	up := guipstream.New(userCfg.Timeout())
	svc := ops.New(userCfg, store, gw, up)
	svc.SetReloadAuth(reload)
	static, err := webui.Handler()
	if err != nil {
		return nil, err
	}
	console := api.NewServer(userCfg, svc, static, buildinfo.SHA())
	// An explicitly nil interface is required when the optional provider is disabled.
	if cfg.CodeArtsEnabled {
		console.SetCodeArtsHandler(codeArts)
	}
	return console.Handler(), nil
}
