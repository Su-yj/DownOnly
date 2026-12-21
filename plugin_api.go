package main

import (
	"encoding/json"
	"net/http"
)

// handlePlugins 返回当前已加载插件列表
func (app *App) handlePlugins(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if app.plugins == nil {
		json.NewEncoder(w).Encode(map[string]any{"plugins": []any{}})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"plugins": app.plugins.List()})
}

// handlePluginsReload 立即重扫 data/plugins/，用于热加载或卸载后刷新面板
func (app *App) handlePluginsReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "", http.StatusMethodNotAllowed)
		return
	}
	if app.plugins != nil {
		app.plugins.Scan()
	}
	w.Header().Set("Content-Type", "application/json")
	list := []any{}
	if app.plugins != nil {
		infos := app.plugins.List()
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "plugins": infos})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "plugins": list})
}

// handlePluginConfig 读取或更新指定插件配置。GET 返回脱敏后的密钥字段。
func (app *App) handlePluginConfig(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	w.Header().Set("Content-Type", "application/json")
	if name == "" || app.plugins == nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "缺少插件名称"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := app.plugins.PublicConfig(name)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": name, "config": cfg})
	case http.MethodPost:
		var cfg map[string]any
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "请求格式错误"})
			return
		}
		if err := app.plugins.SaveConfig(name, cfg); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		app.mu.Lock()
		app.addLog("已更新插件配置: " + name)
		app.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	default:
		http.Error(w, "", http.StatusMethodNotAllowed)
	}
}
