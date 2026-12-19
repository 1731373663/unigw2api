// Package provider implements direct passthrough to third-party OpenAI-compatible APIs.
package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Config is one third-party OpenAI-compatible provider.
type Config struct {
	Name    string  `json:"name"`
	BaseURL string  `json:"base_url"`
	APIKey  string  `json:"api_key"`
	Models  []Model `json:"models,omitempty"`
	// ModelsSet records that a model list was explicitly saved, so an empty
	// list means "expose no models" instead of "fall back to upstream".
	ModelsSet bool `json:"models_set,omitempty"`
	// Protocol selects the upstream API shape: chat_completions (default) or responses.
	Protocol string `json:"protocol,omitempty"`
}

// Model is one model exposed by a provider. ID is the upstream model id used for
// requests; Name is the public display name shown to clients.
type Model struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	OwnedBy string `json:"owned_by,omitempty"`
	// Efforts/DefaultEffort declare the reasoning levels this upstream model
	// accepts. Empty means "unknown", in which case reasoning_effort is stripped
	// before forwarding (many upstreams reject the OpenAI field outright).
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"default_effort,omitempty"`
	// ContextLength / MaxOutput expose the model window to clients.
	ContextLength int64 `json:"context_length,omitempty"`
	MaxOutput     int64 `json:"max_output_tokens,omitempty"`
}

// Client forwards chat requests to configured third-party providers.
type Client struct {
	providers map[string]Config
	http      *http.Client
}

// New builds a provider client. Invalid entries are skipped.
func New(configs []Config) *Client {
	c := &Client{
		providers: make(map[string]Config, len(configs)),
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:                 providerProxyFromEnvironment,
				MaxIdleConns:          64,
				MaxIdleConnsPerHost:   16,
				IdleConnTimeout:       90 * time.Second,
				ResponseHeaderTimeout: 60 * time.Second,
			},
		},
	}
	for _, cfg := range configs {
		name := strings.TrimSpace(cfg.Name)
		base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		if name == "" || base == "" {
			continue
		}
		cfg.Name = name
		cfg.BaseURL = base
		cfg.Protocol = normalizeProtocol(cfg.Protocol)
		// Gemini Code Assist talks to a fixed Cloud Code endpoint and has no
		// user-supplied base URL; accept the placeholder.
		if cfg.Protocol == ProtocolGeminiCodeAssist && cfg.BaseURL == "-" {
			cfg.BaseURL = ""
		}
		c.providers[name] = cfg
	}
	return c
}

// providerProxyFromEnvironment ignores loopback HTTP proxies inherited from a
// host into a container. A common Windows setup exports
// HTTP(S)_PROXY=http://127.0.0.1:7897; inside Docker that address points at the
// container itself and every provider request fails unless it is bypassed.
func providerProxyFromEnvironment(req *http.Request) (*url.URL, error) {
	if host := req.URL.Hostname(); host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return nil, nil
	}
	proxy, err := http.ProxyFromEnvironment(req)
	if err != nil || proxy == nil {
		return proxy, err
	}
	ph := strings.ToLower(proxy.Hostname())
	if ph == "127.0.0.1" || ph == "localhost" || ph == "::1" {
		return nil, nil
	}
	return proxy, nil
}

// Enabled reports whether at least one provider is configured.
func (c *Client) Enabled() bool { return c != nil && len(c.providers) > 0 }

// Has reports whether name is a configured provider.
func (c *Client) Has(name string) bool {
	if c == nil {
		return false
	}
	_, ok := c.providers[strings.TrimSpace(name)]
	return ok
}

// Names returns configured provider names.
func (c *Client) Names() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.providers))
	for name := range c.providers {
		out = append(out, name)
	}
	return out
}

// ConfiguredModels returns the saved model list for a provider. When the
// provider has no saved list yet, it falls back to fetching from the upstream
// /models endpoint so the first setup still works.
func (c *Client) ConfiguredModels(ctx context.Context, name string) ([]Model, error) {
	if c == nil {
		return nil, fmt.Errorf("provider client disabled")
	}
	cfg, ok := c.providers[strings.TrimSpace(name)]
	if !ok {
		return nil, fmt.Errorf("provider %q not found", name)
	}
	if cfg.ModelsSet || cfg.Models != nil {
		return cfg.Models, nil
	}
	return c.listModels(ctx, cfg)
}

// ResolveModel maps a public display name back to the upstream model id. When
// the model is not in the saved list it is passed through unchanged so direct
// ids still work.
func (c *Client) ResolveModel(providerName, publicName string) string {
	if c == nil {
		return publicName
	}
	cfg, ok := c.providers[strings.TrimSpace(providerName)]
	if !ok {
		return publicName
	}
	for _, m := range cfg.Models {
		if m.ID == publicName {
			return publicName
		}
		name := strings.TrimSpace(m.Name)
		if name == publicName {
			return m.ID
		}
		// The model list disambiguates duplicate display names as
		// "<name> [<id>]"; accept that form here too.
		if name != "" && publicName == name+" ["+m.ID+"]" {
			return m.ID
		}
	}
	return publicName
}

// ListModels fetches models from all configured providers. A failing provider is
// skipped so one bad supplier cannot hide the others.
func (c *Client) ListModels(ctx context.Context) map[string][]Model {
	out, _ := c.ListModelsDetailed(ctx)
	return out
}

// ListModelsDetailed is ListModels plus per-provider errors. The returned map
// still contains only successful providers, so callers can keep the existing
// one-bad-provider-does-not-hide-the-others behavior while logging the cause.
func (c *Client) ListModelsDetailed(ctx context.Context) (map[string][]Model, map[string]error) {
	out := make(map[string][]Model, len(c.providers))
	errs := make(map[string]error)
	for name, cfg := range c.providers {
		models, err := c.listModels(ctx, cfg)
		if err != nil {
			errs[name] = err
			continue
		}
		if len(models) == 0 {
			errs[name] = fmt.Errorf("provider returned an empty model list")
			continue
		}
		out[name] = models
	}
	return out, errs
}

// ListProviderModels fetches models from one provider.
func (c *Client) ListProviderModels(ctx context.Context, name string) ([]Model, error) {
	if c == nil {
		return nil, fmt.Errorf("provider client disabled")
	}
	cfg, ok := c.providers[strings.TrimSpace(name)]
	if !ok {
		return nil, fmt.Errorf("provider %q not found", name)
	}
	return c.listModels(ctx, cfg)
}

func (c *Client) listModels(ctx context.Context, cfg Config) ([]Model, error) {
	if normalizeProtocol(cfg.Protocol) == ProtocolGeminiCodeAssist {
		models := listGeminiModels(ctx, cfg)
		if len(models) == 0 {
			return nil, fmt.Errorf("gemini provider %q returned no models", cfg.Name)
		}
		return models, nil
	}
	endpoint := cfg.BaseURL + "/models"
	if _, err := url.ParseRequestURI(endpoint); err != nil {
		return nil, fmt.Errorf("invalid models url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req, cfg)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("models status %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var env struct {
		Data []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
		Models []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			OwnedBy string `json:"owned_by"`
		} `json:"models"`
	}
	// Normalize the optional models URL. Some GUI/config writers emit "<nil>" for an absent value.
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("models parse: %w", err)
	}
	items := env.Data
	if len(items) == 0 {
		items = env.Models
	}
	out := make([]Model, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = id
		}
		out = append(out, Model{ID: id, Name: name, OwnedBy: strings.TrimSpace(item.OwnedBy)})
	}
	return out, nil
}

// Stream forwards a chat completion request and returns the upstream body.
// The upstream protocol is selected per provider: chat_completions or responses.
func (c *Client) Stream(ctx context.Context, providerName, model string, body []byte) (io.ReadCloser, int, []byte, error) {
	if c == nil {
		return nil, 0, nil, fmt.Errorf("provider client disabled")
	}
	cfg, ok := c.providers[strings.TrimSpace(providerName)]
	if !ok {
		return nil, 0, nil, fmt.Errorf("provider %q not found", providerName)
	}
	protocol := normalizeProtocol(cfg.Protocol)
	if protocol == ProtocolGeminiCodeAssist {
		return streamGemini(ctx, cfg, model, body)
	}
	endpoint := cfg.BaseURL + "/chat/completions"
	requestBody := body
	if protocol == "responses" {
		endpoint = cfg.BaseURL + "/responses"
		converted, err := chatToResponses(body, model, declaredEfforts(cfg, model))
		if err != nil {
			return nil, 0, nil, err
		}
		requestBody = converted
	} else {
		rewritten, err := rewriteModelWithEfforts(body, model, declaredEfforts(cfg, model))
		if err != nil {
			return nil, 0, nil, err
		}
		requestBody = rewritten
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return nil, 0, nil, err
	}
	c.setHeaders(req, cfg)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		return nil, resp.StatusCode, raw, nil
	}
	if protocol == "responses" {
		if isEventStream(resp.Header.Get("Content-Type")) {
			return newResponsesToChatReader(resp.Body, model), resp.StatusCode, nil, nil
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, resp.StatusCode, nil, readErr
		}
		converted, convErr := responsesToChat(raw, model)
		if convErr != nil {
			return nil, resp.StatusCode, raw, convErr
		}
		return io.NopCloser(bytes.NewReader(converted)), resp.StatusCode, nil, nil
	}
	return resp.Body, resp.StatusCode, nil, nil
}

func isEventStream(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "text/event-stream")
}

func chatToResponses(body []byte, model string, efforts []string) ([]byte, error) {
	var in map[string]any
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("parse chat request: %w", err)
	}
	out := map[string]any{"model": model}
	// 推理档位：Chat 的 reasoning_effort → Responses 的 reasoning.effort。
	// 只有模型声明了 efforts 时才转发，未声明时与 Chat 路径一样剥离，
	// 避免不接受该字段的上游直接 400。
	if len(efforts) > 0 {
		if v, ok := in["reasoning_effort"].(string); ok && strings.TrimSpace(v) != "" {
			out["reasoning"] = map[string]any{"effort": v}
		} else if v, ok := in["reasoningEffort"].(string); ok && strings.TrimSpace(v) != "" {
			out["reasoning"] = map[string]any{"effort": v}
		} else if v, ok := in["reasoning"].(map[string]any); ok {
			out["reasoning"] = v
		}
	} else if v, ok := in["reasoning"].(map[string]any); ok {
		// 客户端本来就按 Responses 协议给出 reasoning 对象：原样保留。
		out["reasoning"] = v
	}
	if v, ok := in["stream"]; ok {
		out["stream"] = v
	}
	if v, ok := in["stream_options"]; ok {
		out["stream_options"] = v
	}
	if v, ok := in["temperature"]; ok {
		out["temperature"] = v
	}
	if v, ok := in["top_p"]; ok {
		out["top_p"] = v
	}
	if v, ok := in["max_tokens"]; ok {
		out["max_output_tokens"] = v
	}
	if v, ok := in["max_completion_tokens"]; ok {
		out["max_output_tokens"] = v
	}
	if v, ok := in["instructions"]; ok {
		out["instructions"] = v
	}
	if msgs, ok := in["messages"].([]any); ok {
		var input []any
		var instructions []string
		for _, raw := range msgs {
			m, _ := raw.(map[string]any)
			if m == nil {
				continue
			}
			role, _ := m["role"].(string)
			if role == "system" || role == "developer" {
				if text := contentText(m["content"]); text != "" {
					instructions = append(instructions, text)
				}
				continue
			}
			if role == "tool" {
				// tool 消息 → function_call_output：output 是字符串/内容数组，
				// 不能带 role/content 外壳（Responses 协议不接受 role=tool）。
				output := toolOutputContent(m["content"])
				if output != "" {
					input = append(input, map[string]any{
						"type": "function_call_output", "call_id": m["tool_call_id"], "output": output,
					})
				}
				continue
			}
			if calls, ok := m["tool_calls"].([]any); ok && len(calls) > 0 {
				for _, rawCall := range calls {
					call, _ := rawCall.(map[string]any)
					if call == nil {
						continue
					}
					fn, _ := call["function"].(map[string]any)
					args := "{}"
					if s, ok := fn["arguments"].(string); ok && s != "" {
						args = s
					}
					input = append(input, map[string]any{
						"type": "function_call", "call_id": call["id"], "name": fn["name"], "arguments": args,
					})
				}
			}
			content := responsesContent(role, m["content"])
			// assistant 历史消息 content 为空（只有 tool_calls 的轮次）时不发
			// role=assistant/content=null 的项：上游通常直接 400。
			if content == nil {
				continue
			}
			input = append(input, map[string]any{"role": role, "content": content})
		}
		if len(instructions) > 0 {
			out["instructions"] = strings.Join(instructions, "\n\n")
		}
		out["input"] = input
	}
	if tools, ok := in["tools"]; ok {
		out["tools"] = chatToolsToResponses(tools)
	}
	if v, ok := in["tool_choice"]; ok {
		out["tool_choice"] = v
	}
	if v, ok := in["prompt_cache_key"]; ok {
		out["prompt_cache_key"] = v
	}
	return json.Marshal(out)
}

func chatToolsToResponses(raw any) any {
	tools, ok := raw.([]any)
	if !ok {
		return raw
	}
	out := make([]any, 0, len(tools))
	for _, item := range tools {
		tool, _ := item.(map[string]any)
		if tool == nil {
			continue
		}
		if typ, _ := tool["type"].(string); typ == "function" {
			if fn, ok := tool["function"].(map[string]any); ok {
				converted := map[string]any{"type": "function", "name": fn["name"]}
				for _, k := range []string{"description", "parameters", "strict"} {
					if v, ok := fn[k]; ok && v != nil {
						converted[k] = v
					}
				}
				out = append(out, converted)
				continue
			}
		}
		out = append(out, tool)
	}
	return out
}

// responsesContent 把 Chat 消息内容转换成 Responses input 内容。
// assistant 文本要求 output_text，user/其它角色用 input_text；空内容返回 nil
// （调用方据此跳过该消息项）。
func responsesContent(role string, raw any) any {
	textType := "input_text"
	if role == "assistant" {
		textType = "output_text"
	}
	switch v := raw.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []any{map[string]any{"type": textType, "text": v}}
	case []any:
		out := make([]any, 0, len(v))
		for _, partRaw := range v {
			part, _ := partRaw.(map[string]any)
			if part == nil {
				continue
			}
			typ, _ := part["type"].(string)
			switch typ {
			case "text", "input_text", "output_text":
				if text, ok := part["text"].(string); ok {
					out = append(out, map[string]any{"type": textType, "text": text})
				}
			case "image_url":
				out = append(out, map[string]any{"type": "input_image", "image_url": part["image_url"]})
			default:
				out = append(out, part)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	default:
		return nil
	}
}

// toolOutputContent 把 Chat tool 消息的 content 转成 function_call_output.output。
func toolOutputContent(raw any) any {
	switch v := raw.(type) {
	case string:
		if v == "" {
			return "{}"
		}
		return v
	case []any:
		parts := make([]any, 0, len(v))
		for _, partRaw := range v {
			part, _ := partRaw.(map[string]any)
			if part == nil {
				continue
			}
			if typ, _ := part["type"].(string); typ == "text" || typ == "input_text" || typ == "output_text" {
				if text, ok := part["text"].(string); ok {
					parts = append(parts, map[string]any{"type": "input_text", "text": text})
				}
			} else {
				parts = append(parts, part)
			}
		}
		if len(parts) > 0 {
			return parts
		}
		return "{}"
	default:
		if raw == nil {
			return "{}"
		}
		if raw, err := json.Marshal(raw); err == nil {
			return string(raw)
		}
		return "{}"
	}
}

func contentText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, partRaw := range v {
			part, _ := partRaw.(map[string]any)
			if part == nil {
				continue
			}
			if text, ok := part["text"].(string); ok {
				b.WriteString(text)
			}
		}
		return b.String()
	default:
		return ""
	}
}

type toolCallStreamState struct {
	index   int
	itemID  string
	callID  string
	name    string
	emitted bool // 是否已发出带 index/id/name 的首片
	args    strings.Builder
	sentArg int // 已发出的参数字节数（含首片里夹带的缓冲参数）
}

type responsesToChatReader struct {
	src     io.ReadCloser
	rd      *bufio.Reader
	model   string
	done    bool
	buf     bytes.Buffer
	id      string
	created int64

	toolByItem map[string]*toolCallStreamState
	toolOrder  []*toolCallStreamState
	nextIndex  int
	sawTool    bool
	sawFinish  bool
	errored    bool
}

func newResponsesToChatReader(src io.ReadCloser, model string) io.ReadCloser {
	return &responsesToChatReader{
		src: src, rd: bufio.NewReaderSize(src, 64*1024), created: time.Now().Unix(),
		id: fmt.Sprintf("chatcmpl-provider-%d", time.Now().UnixNano()), model: model,
		toolByItem: map[string]*toolCallStreamState{},
	}
}

// responsesStreamEvent 覆盖 Responses 流式事件里我们关心到的全部字段。
type responsesStreamEvent struct {
	Type        string `json:"type"`
	Delta       string `json:"delta"`
	ItemID      string `json:"item_id"`
	OutputIndex *int   `json:"output_index"`
	Item        *struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		CallID  string `json:"call_id"`
		Name    string `json:"name"`
		Args    string `json:"arguments"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Summary []struct {
			Text string `json:"text"`
		} `json:"summary"`
	} `json:"item"`
	Response *struct {
		Usage map[string]any `json:"usage"`
		Error *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Output []struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			CallID  string `json:"call_id"`
			Name    string `json:"name"`
			Args    string `json:"arguments"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Summary []struct {
				Text string `json:"text"`
			} `json:"summary"`
		} `json:"output"`
	} `json:"response"`
	Message string `json:"message"`
	Code    string `json:"code"`
}

func (r *responsesToChatReader) Read(p []byte) (int, error) {
	for r.buf.Len() == 0 && !r.done {
		line, err := r.rd.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				r.finishStream()
				break
			}
			var ev responsesStreamEvent
			if json.Unmarshal([]byte(payload), &ev) == nil {
				r.handleEvent(&ev)
			}
		}
		if err != nil {
			if err == io.EOF {
				r.finishStream()
				break
			}
			return 0, err
		}
	}
	if r.done && r.buf.Len() == 0 {
		if r.src != nil {
			_ = r.src.Close()
		}
		return 0, io.EOF
	}
	return r.buf.Read(p)
}

func (r *responsesToChatReader) Close() error { return r.src.Close() }

func (r *responsesToChatReader) handleEvent(ev *responsesStreamEvent) {
	switch ev.Type {
	case "response.output_text.delta":
		if ev.Delta != "" {
			r.writeDelta(ev.Delta, nil)
		}
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning.delta":
		if ev.Delta != "" {
			r.writeReasoningDelta(ev.Delta)
		}
	case "response.output_item.added", "response.output_item.done":
		if ev.Item == nil {
			return
		}
		switch ev.Item.Type {
		case "function_call":
			st := r.toolState(ev.Item.ID, ev.Item.CallID, ev.OutputIndex)
			if ev.Item.CallID != "" {
				st.callID = ev.Item.CallID
			}
			if ev.Item.Name != "" {
				st.name = ev.Item.Name
			}
			// done 事件带完整 arguments：只在尚未起手且未收到任何 delta 时才补齐，
			// 避免和已转发的 delta 参数重复拼接。
			if ev.Type == "response.output_item.done" && ev.Item.Args != "" && st.args.Len() == 0 && !st.emitted {
				st.args.WriteString(ev.Item.Args)
			}
			r.emitToolStart(st)
			r.flushToolArgs(st)
		case "reasoning":
			// 非流式风格只给 done item 的情况（部分上游不逐段发 delta）。
			if ev.Type == "response.output_item.done" {
				for _, part := range ev.Item.Summary {
					if part.Text != "" {
						r.writeReasoningDelta(part.Text)
					}
				}
			}
		}
	case "response.function_call_arguments.delta":
		if ev.Delta == "" {
			return
		}
		st := r.toolState(ev.ItemID, "", ev.OutputIndex)
		st.args.WriteString(ev.Delta)
		if st.emitted {
			r.flushToolArgs(st)
		}
	case "response.function_call_arguments.done":
		if ev.Delta == "" {
			return
		}
		st := r.toolState(ev.ItemID, "", ev.OutputIndex)
		if st.args.Len() == 0 {
			st.args.WriteString(ev.Delta)
			if st.emitted {
				r.flushToolArgs(st)
			}
		}
	case "response.completed":
		var usage map[string]any
		if ev.Response != nil {
			r.ensureFinalOutputFromResponse(ev)
			if ev.Response.Usage != nil {
				usage = responsesUsageToChat(ev.Response.Usage)
			}
		}
		r.finishStreamWithUsage(usage)
	case "response.failed", "response.error", "error":
		msg := "upstream response failed"
		if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
			msg = ev.Response.Error.Message
		} else if ev.Message != "" {
			msg = ev.Message
		}
		r.writeError(msg, ev.Code)
		r.errored = true
		r.finishStream()
	}
}

// ensureFinalOutputFromResponse 处理只在 response.completed 里带完整 output
// 的上游（没有逐 item 的 delta 事件）：此时把 output 里的内容补发出去。
func (r *responsesToChatReader) ensureFinalOutputFromResponse(ev *responsesStreamEvent) {
	if ev.Response == nil || len(ev.Response.Output) == 0 {
		return
	}
	// 只有当流里重来没有发过任何 tool 事件且没有 tool 状态时才回放，避免重复。
	for _, item := range ev.Response.Output {
		switch item.Type {
		case "function_call":
			if _, seen := r.toolByItem[item.ID]; seen {
				continue
			}
			st := r.toolState(item.ID, item.CallID, nil)
			st.name = item.Name
			st.args.WriteString(item.Args)
			r.emitToolStart(st)
			r.flushToolArgs(st)
		case "message":
			// 文本只在从未发过 content 时补发；这里没有计数器，忽略以防重复，
			// 常规上游都会发 output_text.delta。
		case "reasoning":
			// 同上：reasoning delta 已逐段转发。
		}
	}
}

// toolState 取或创建某个 function_call item 的流式状态。
// 优先按 item_id 关联；没有 item_id 时退到 output_index 键。
func (r *responsesToChatReader) toolState(itemID, callID string, outputIndex *int) *toolCallStreamState {
	key := itemID
	if key == "" && callID != "" {
		key = "call:" + callID
	}
	if key == "" && outputIndex != nil {
		key = fmt.Sprintf("idx:%d", *outputIndex)
	}
	if st, ok := r.toolByItem[key]; ok {
		return st
	}
	st := &toolCallStreamState{index: r.nextIndex, itemID: itemID, callID: callID}
	r.nextIndex++
	r.toolByItem[key] = st
	r.toolOrder = append(r.toolOrder, st)
	r.sawTool = true
	return st
}

// emitToolStart 首次为某个 tool call 发出带 index/id/name/type 的起手帧。
func (r *responsesToChatReader) emitToolStart(st *toolCallStreamState) {
	if st.emitted {
		return
	}
	id := firstNonEmpty(st.callID, st.itemID)
	if id == "" {
		id = fmt.Sprintf("call_%d", st.index)
	}
	call := map[string]any{
		"index": st.index, "id": id, "type": "function",
		"function": map[string]any{"name": st.name, "arguments": ""},
	}
	r.writeToolChunk(call)
	st.emitted = true
}

// flushToolArgs 把尚未发出的参数缓冲作为增量帧发出。
func (r *responsesToChatReader) flushToolArgs(st *toolCallStreamState) {
	if !st.emitted {
		return
	}
	full := st.args.String()
	if len(full) <= st.sentArg {
		return
	}
	delta := full[st.sentArg:]
	st.sentArg = len(full)
	r.writeToolChunk(map[string]any{
		"index": st.index, "function": map[string]any{"arguments": delta},
	})
}

// finishStream 结束前补发尚未起手的 tool call（只有参数没有 added 的畸形流），
// 再写带 finish_reason 的收尾帧。幂等。
func (r *responsesToChatReader) finishStream() {
	r.finishStreamWithUsage(nil)
}

func (r *responsesToChatReader) finishStreamWithUsage(usage map[string]any) {
	if r.done {
		return
	}
	for _, st := range r.toolOrder {
		if !st.emitted {
			r.emitToolStart(st)
		}
		r.flushToolArgs(st)
	}
	if !r.sawFinish && !r.errored {
		finish := "stop"
		if r.sawTool {
			finish = "tool_calls"
		}
		r.writeFinish(finish)
	}
	// usage 帧在 finish 帧之后写出（Chat SSE 惯例：带 finish_reason 的 choice 先到，
	// 末尾空 choices 的 usage 帧收尾）。
	if usage != nil {
		r.writeUsage(usage)
	}
	r.done = true
}

func (r *responsesToChatReader) writeReasoningDelta(text string) {
	chunk := map[string]any{"id": r.id, "object": "chat.completion.chunk", "created": r.created, "model": r.model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"reasoning_content": text}, "finish_reason": nil}}}
	raw, _ := json.Marshal(chunk)
	r.buf.WriteString("data: ")
	r.buf.Write(raw)
	r.buf.WriteString("\n\n")
}

func (r *responsesToChatReader) writeDelta(text string, usage map[string]any) {
	chunk := map[string]any{"id": r.id, "object": "chat.completion.chunk", "created": r.created, "model": r.model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}, "finish_reason": nil}}}
	if usage != nil {
		chunk["usage"] = usage
	}
	raw, _ := json.Marshal(chunk)
	r.buf.WriteString("data: ")
	r.buf.Write(raw)
	r.buf.WriteString("\n\n")
}

func (r *responsesToChatReader) writeToolChunk(call map[string]any) {
	chunk := map[string]any{"id": r.id, "object": "chat.completion.chunk", "created": r.created, "model": r.model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{call}}, "finish_reason": nil}}}
	raw, _ := json.Marshal(chunk)
	r.buf.WriteString("data: ")
	r.buf.Write(raw)
	r.buf.WriteString("\n\n")
}

func (r *responsesToChatReader) writeFinish(finish string) {
	r.sawFinish = true
	chunk := map[string]any{"id": r.id, "object": "chat.completion.chunk", "created": r.created, "model": r.model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}}
	raw, _ := json.Marshal(chunk)
	r.buf.WriteString("data: ")
	r.buf.Write(raw)
	r.buf.WriteString("\n\n")
}

func (r *responsesToChatReader) writeError(message, code string) {
	if code == "" {
		code = "upstream_error"
	}
	frame := map[string]any{"error": map[string]any{"message": message, "type": "upstream_error", "code": code}}
	raw, _ := json.Marshal(frame)
	r.buf.WriteString("data: ")
	r.buf.Write(raw)
	r.buf.WriteString("\n\n")
}

func (r *responsesToChatReader) writeUsage(usage map[string]any) {
	if usage == nil {
		return
	}
	chunk := map[string]any{"id": r.id, "object": "chat.completion.chunk", "created": r.created, "model": r.model, "choices": []any{}, "usage": usage}
	raw, _ := json.Marshal(chunk)
	r.buf.WriteString("data: ")
	r.buf.Write(raw)
	r.buf.WriteString("\n\n")
}

// responsesUsageToChat 把 Responses 的 usage（input_tokens/output_tokens 及
// *_tokens_details）转换成 Chat Completions 的 usage 字段，并保留原字段供
// 只认 Responses 形态的调用方读取。
func responsesUsageToChat(u map[string]any) map[string]any {
	prompt := firstInt(u["input_tokens"], u["prompt_tokens"])
	completion := firstInt(u["output_tokens"], u["completion_tokens"])
	total := firstInt(u["total_tokens"])
	if total == 0 {
		total = prompt + completion
	}
	out := map[string]any{
		"prompt_tokens":     prompt,
		"completion_tokens": completion,
		"total_tokens":      total,
	}
	if d, ok := u["input_tokens_details"].(map[string]any); ok {
		if cached, ok := d["cached_tokens"]; ok {
			out["prompt_tokens_details"] = map[string]any{"cached_tokens": cached}
		}
	}
	if d, ok := u["output_tokens_details"].(map[string]any); ok {
		details := map[string]any{}
		if rt, ok := d["reasoning_tokens"]; ok {
			details["reasoning_tokens"] = rt
		}
		if len(details) > 0 {
			out["completion_tokens_details"] = details
		}
	}
	return out
}

// firstInt 依次取第一个可转成整数的值（JSON number 或数字字符串）。
func firstInt(values ...any) int64 {
	for _, v := range values {
		switch n := v.(type) {
		case float64:
			return int64(n)
		case int64:
			return n
		case int:
			return int64(n)
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return i
			}
		}
	}
	return 0
}

func responsesToChat(raw []byte, model string) ([]byte, error) {
	var env struct {
		ID     string `json:"id"`
		Model  string `json:"model"`
		Output []struct {
			Type    string `json:"type"`
			CallID  string `json:"call_id"`
			Name    string `json:"name"`
			Args    string `json:"arguments"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Summary []struct {
				Text string `json:"text"`
			} `json:"summary"`
		} `json:"output"`
		Usage map[string]any `json:"usage"`
		Error *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse responses response: %w", err)
	}
	if env.Error != nil && env.Error.Message != "" {
		return nil, fmt.Errorf("responses error: %s", env.Error.Message)
	}
	var text strings.Builder
	var reasoning strings.Builder
	var calls []any
	for _, item := range env.Output {
		switch item.Type {
		case "reasoning":
			for _, part := range item.Summary {
				if reasoning.Len() > 0 && part.Text != "" {
					reasoning.WriteString("\n")
				}
				reasoning.WriteString(part.Text)
			}
		case "message":
			for _, part := range item.Content {
				if part.Type == "output_text" || part.Text != "" {
					text.WriteString(part.Text)
				}
			}
		case "function_call":
			args := item.Args
			if args == "" {
				args = "{}"
			}
			calls = append(calls, map[string]any{"id": item.CallID, "type": "function", "function": map[string]any{"name": item.Name, "arguments": args}})
		}
	}
	message := map[string]any{"role": "assistant", "content": text.String()}
	if reasoning.Len() > 0 {
		message["reasoning_content"] = reasoning.String()
	}
	finish := "stop"
	if len(calls) > 0 {
		message["tool_calls"] = calls
		finish = "tool_calls"
	}
	resp := map[string]any{"id": env.ID, "object": "chat.completion", "model": firstNonEmpty(env.Model, model), "choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}}}
	if env.Usage != nil {
		resp["usage"] = responsesUsageToChat(env.Usage)
	}
	return json.Marshal(resp)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func normalizeProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "responses", "response", "responses_api", "openai_responses":
		return "responses"
	case "gemini_code_assist", "gemini", "code_assist", "google_gemini":
		return ProtocolGeminiCodeAssist
	default:
		return "chat_completions"
	}
}

// Protocol returns the configured upstream protocol for a provider.
func (c *Client) Protocol(name string) string {
	if c == nil {
		return ""
	}
	cfg, ok := c.providers[strings.TrimSpace(name)]
	if !ok {
		return ""
	}
	return normalizeProtocol(cfg.Protocol)
}

func (c *Client) setHeaders(req *http.Request, cfg Config) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
}

// declaredEfforts returns the effort levels declared for a provider model.
// It matches by upstream id first, then by public display name.
func declaredEfforts(cfg Config, model string) []string {
	for _, m := range cfg.Models {
		if m.ID == model || strings.TrimSpace(m.Name) == model {
			return m.Efforts
		}
	}
	return nil
}

func rewriteModel(body []byte, model string) ([]byte, error) {
	return rewriteModelWithEfforts(body, model, nil)
}

// rewriteModelWithEfforts rewrites the model field and strips the OpenAI
// reasoning_effort / reasoningEffort fields. Third-party upstreams vary widely:
// Claude behind an Anthropic-compatible gateway rejects the OpenAI field with
// HTTP 400 and expects its own thinking object instead, so the gateway never
// forwards it. Declared efforts are used only for /v1/models advertisement.
func rewriteModelWithEfforts(body []byte, model string, efforts []string) ([]byte, error) {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, fmt.Errorf("parse request body: %w", err)
	}
	obj["model"] = model
	if len(efforts) == 0 {
		delete(obj, "reasoning_effort")
		delete(obj, "reasoningEffort")
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n]
}
