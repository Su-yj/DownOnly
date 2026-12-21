package main

import (
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"downonly/pluginapi"
)

const (
	defaultListTTL          = 10 * time.Minute
	pluginPrepareSkew       = 5 * time.Second
	maxConsecutiveFileFails = 3
)

// downloadSpec 一次实际 HTTP 下载请求。直链展开占位符；插件地址保持原样以免破坏签名。
type downloadSpec struct {
	URL                string
	Headers            map[string]string
	ExpandPlaceholders bool
}

type httpStatusError struct {
	Code int
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d", e.Code)
}

type listCacheEntry struct {
	plugin string
	items  []pluginapi.Item
	expire time.Time
}

type pluginSourceState struct {
	plugin     string
	index      int
	failStreak int
}

func (app *App) pluginLogPump() {
	for msg := range app.pluginLogCh {
		app.mu.Lock()
		app.addLog(msg)
		app.mu.Unlock()
	}
}

func (app *App) urlAllowed(rawURL string) (ok, transient bool) {
	if app.allowPrivateURL {
		return true, false
	}
	return isAllowedURL(rawURL)
}

func originIsLocal(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" || host == "[::1]" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && isPrivateIP(ip)
}

func checkRedirectSSRF(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	if originIsLocal(via[0].URL) {
		return nil
	}
	ok, transient := isAllowedURL(req.URL.String())
	if !ok {
		if transient {
			return fmt.Errorf("redirect DNS failed: %s", req.URL.Host)
		}
		return fmt.Errorf("redirect blocked: %s", req.URL.Redacted())
	}
	return nil
}

func (app *App) pluginNameFor(rawURL string) string {
	if app.plugins == nil {
		return ""
	}
	return app.plugins.Resolve(rawURL)
}

func (app *App) listPluginItems(plugin, rawURL string) ([]pluginapi.Item, error) {
	now := time.Now()
	app.mu.Lock()
	if app.listCache != nil {
		if c, ok := app.listCache[rawURL]; ok && c.plugin == plugin && now.Before(c.expire) && len(c.items) > 0 {
			items := append([]pluginapi.Item(nil), c.items...)
			app.mu.Unlock()
			return items, nil
		}
	}
	app.mu.Unlock()

	res, err := app.plugins.ListItems(plugin, rawURL)
	if err != nil {
		return nil, err
	}
	if len(res.Items) == 0 {
		return nil, fmt.Errorf("插件未返回可下载文件")
	}
	ttl := defaultListTTL
	if res.TTLSec > 0 {
		ttl = time.Duration(res.TTLSec) * time.Second
	}
	app.mu.Lock()
	if app.listCache == nil {
		app.listCache = make(map[string]listCacheEntry)
	}
	app.listCache[rawURL] = listCacheEntry{plugin: plugin, items: append([]pluginapi.Item(nil), res.Items...), expire: now.Add(ttl)}
	app.mu.Unlock()
	return res.Items, nil
}

func (app *App) pluginState(rawURL, plugin string) *pluginSourceState {
	if app.pluginSources == nil {
		app.pluginSources = make(map[string]*pluginSourceState)
	}
	st := app.pluginSources[rawURL]
	if st == nil || st.plugin != plugin {
		st = &pluginSourceState{plugin: plugin}
		app.pluginSources[rawURL] = st
	}
	return st
}

func prepareExpired(expiresAt int64) bool {
	if expiresAt <= 0 {
		return false
	}
	return time.Now().Add(pluginPrepareSkew).Unix() >= expiresAt
}

func (app *App) preparePluginItem(plugin, rawURL, itemID string) (pluginapi.PrepareResult, error) {
	prep, err := app.plugins.Prepare(plugin, rawURL, itemID)
	if err != nil {
		return prep, err
	}
	if prepareExpired(prep.ExpiresAt) {
		prep, err = app.plugins.Prepare(plugin, rawURL, itemID)
	}
	return prep, err
}

func specFromPrepare(prep pluginapi.PrepareResult) downloadSpec {
	return downloadSpec{URL: prep.URL, Headers: prep.Headers, ExpandPlaceholders: false}
}

// probePreparedURL 对实际下载地址做 Range 1 字节探测
func (app *App) probePreparedURL(spec downloadSpec) bool {
	target := spec.URL
	if spec.ExpandPlaceholders {
		target = resolveURL(target)
	}
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("User-Agent", userAgents[0])
	for k, v := range spec.Headers {
		req.Header.Set(k, v)
	}
	resp, err := testClient.Do(req)
	if err != nil {
		return false
	}
	var probeBuf [1]byte
	_, _ = resp.Body.Read(probeBuf[:])
	resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 400
}

func (app *App) testPluginURL(rawURL, plugin string) bool {
	items, err := app.listPluginItems(plugin, rawURL)
	if err != nil || len(items) == 0 {
		return false
	}
	if ok, implemented, err := app.plugins.Probe(plugin, rawURL, items[0].ID); implemented {
		return err == nil && ok
	}
	prep, err := app.preparePluginItem(plugin, rawURL, items[0].ID)
	if err != nil {
		return false
	}
	allowed, _ := app.urlAllowed(prep.URL)
	if !allowed {
		return false
	}
	return app.probePreparedURL(specFromPrepare(prep))
}

// downloadPluginSource 在同一用户源内连续下载插件列出的文件。
// 返回累计字节与错误；文件级失败会跳过，连续失败达到阈值才把错误交回选源逻辑。
func (app *App) downloadPluginSource(rawURL, plugin string) (uint64, error) {
	items, err := app.listPluginItems(plugin, rawURL)
	if err != nil {
		return 0, err
	}

	app.mu.Lock()
	st := app.pluginState(rawURL, plugin)
	if st.index < 0 || st.index >= len(items) {
		st.index = 0
	}
	app.mu.Unlock()

	var total uint64
	tried := 0
	for tried < len(items) {
		if !app.isRunning.Load() || app.shouldStop.Load() {
			return total, errUserStop
		}
		if app.shouldSwitch.Load() {
			return total, errSlowSwitch
		}

		app.mu.Lock()
		st = app.pluginState(rawURL, plugin)
		item := items[st.index]
		st.index = (st.index + 1) % len(items)
		app.mu.Unlock()
		tried++

		n, err := app.downloadPluginItem(plugin, rawURL, item.ID)
		total += n
		if err == nil {
			app.mu.Lock()
			app.pluginState(rawURL, plugin).failStreak = 0
			app.mu.Unlock()
			continue
		}
		if errors.Is(err, errUserStop) || errors.Is(err, errSlowSwitch) || errors.Is(err, errReadStall) {
			return total, err
		}
		var rlErr *rateLimitError
		if errors.As(err, &rlErr) {
			return total, err
		}

		app.mu.Lock()
		st = app.pluginState(rawURL, plugin)
		st.failStreak++
		streak := st.failStreak
		app.addLog(fmt.Sprintf("插件文件失败，跳过 %s: %v", itemLabel(item), err))
		app.mu.Unlock()
		if streak >= maxConsecutiveFileFails {
			return total, fmt.Errorf("连续 %d 个文件失败: %w", streak, err)
		}
	}
	if total == 0 {
		return 0, fmt.Errorf("插件源本轮无成功下载")
	}
	return total, nil
}

func itemLabel(item pluginapi.Item) string {
	if item.Name != "" {
		return item.Name
	}
	return item.ID
}

func (app *App) downloadPluginItem(plugin, rawURL, itemID string) (uint64, error) {
	prep, err := app.preparePluginItem(plugin, rawURL, itemID)
	if err != nil {
		return 0, err
	}
	allowed, transient := app.urlAllowed(prep.URL)
	if !allowed {
		if transient {
			return 0, fmt.Errorf("暂时无法解析域名: %s", prep.URL)
		}
		return 0, fmt.Errorf("插件返回的地址不安全: %s", prep.URL)
	}
	n, err := app.doDownloadSpec(specFromPrepare(prep))
	if err == nil {
		return n, nil
	}
	var hs *httpStatusError
	if errors.As(err, &hs) && (hs.Code == http.StatusUnauthorized || hs.Code == http.StatusForbidden) {
		prep, perr := app.plugins.Prepare(plugin, rawURL, itemID)
		if perr != nil {
			return n, err
		}
		allowed, _ = app.urlAllowed(prep.URL)
		if !allowed {
			return n, err
		}
		n2, err2 := app.doDownloadSpec(specFromPrepare(prep))
		return n + n2, err2
	}
	return n, err
}

func applyDownloadHeaders(req *http.Request, headers map[string]string) {
	req.Header.Set("User-Agent", userAgents[rand.Intn(len(userAgents))])
	req.Header.Set("Cache-Control", "no-cache")
	for k, v := range headers {
		if strings.TrimSpace(k) == "" {
			continue
		}
		req.Header.Set(k, v)
	}
}
