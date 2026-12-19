package server

import (
	"sort"
	"strings"

	"unigw2api/internal/pool"
)

func stripRealmPrefix(model string) string {
	if idx := strings.IndexByte(model, ':'); idx > 0 {
		p := model[:idx]
		if p == "cn" || p == "global" || p == "codearts" {
			return model[idx+1:]
		}
	}
	return model
}

// realmSettings 返回某 realm 下各账号的模型设置（按 uid 排序的确定性顺序）。
// 别名只在本 realm 内生效：CN 账号的 alias 不得映射 global 请求，反向亦然；
// 同 realm 多账号同别名冲突时按 uid 字典序取第一个，避免 map 迭代随机性导致
// 同一请求在不同时刻解析到不同模型。
func (h *Handler) realmSettings(realm string) []pool.AccountModelSettings {
	all := pool.AllAccountModelSettings()
	if h.cfg.Pool == nil {
		return nil
	}
	uids := make([]string, 0, len(all))
	for uid := range all {
		uids = append(uids, uid)
	}
	sort.Strings(uids)
	out := make([]pool.AccountModelSettings, 0, len(uids))
	for _, uid := range uids {
		acct := h.cfg.Pool.AuthByUID(uid)
		if acct == nil || acct.Realm() != realm {
			continue
		}
		out = append(out, all[uid])
	}
	return out
}

// publicModelID applies the first account alias found for a real model (realm-scoped).
func (h *Handler) publicModelID(realm, realModel string) string {
	for _, settings := range h.realmSettings(realm) {
		if alias := strings.TrimSpace(settings.PublicModelName(realModel)); alias != realModel {
			return listedModelID(realm, alias)
		}
	}
	return listedModelID(realm, realModel)
}

// realModelName maps any account's public alias back to the real upstream model (realm-scoped).
func (h *Handler) realModelName(realm, publicModel string) string {
	realModel := stripRealmPrefix(publicModel)
	if realm == "global" && isGPTModelID(realModel) {
		return realModel
	}
	for _, settings := range h.realmSettings(realm) {
		if real := settings.RealModelName(realModel); real != realModel {
			return real
		}
	}
	return realModel
}

// modelEnabledForAccount reports whether an account may serve the requested model.
func (h *Handler) modelEnabledForAccount(uid, realm, publicModel string) bool {
	realModel := h.realModelName(realm, publicModel)
	return pool.GetAccountModelSettings(uid).ModelEnabled(realModel)
}

// modelVisibleForRealm reports whether a real model should appear in the public
// model list for a realm.
//
// Account-level model controls are realm-scoped: CN settings must not hide
// global models, and global settings must not hide CN models. When a realm has
// at least one account with an explicit enable list, that realm's public list
// becomes the union of those explicit lists. Accounts without an explicit list
// in the same realm do not keep every model visible, otherwise disabling a model
// on the only configured account would have no visible effect.
func (h *Handler) modelVisibleForRealm(realm, realModel string) bool {
	realModel = strings.TrimSpace(realModel)
	if realModel == "" {
		return false
	}
	settings := pool.AllAccountModelSettings()
	if len(settings) == 0 {
		return true
	}
	seenRealmPolicy := false
	for uid, s := range settings {
		acct := h.cfg.Pool.AuthByUID(uid)
		if acct == nil || acct.Realm() != realm {
			continue
		}
		if len(s.EnabledModels) == 0 {
			continue
		}
		seenRealmPolicy = true
		if s.ModelEnabled(realModel) {
			return true
		}
	}
	return !seenRealmPolicy
}
