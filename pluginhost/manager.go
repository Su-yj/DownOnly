// Package pluginhost 负责发现、启动、热替换插件进程，并按行 JSON 协议转发调用。
package pluginhost

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"downonly/pluginapi"
)

const defaultScanInterval = 2 * time.Second

// Info 对外展示的插件状态
type Info struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	File    string   `json:"file"`
	Match   []string `json:"match"`
	Running bool     `json:"running"`
	Enabled bool     `json:"enabled"`
}

// Options 创建 Manager 的参数
type Options struct {
	Dir          string
	ConfigDir    string
	Log          func(string)
	ScanInterval time.Duration
}

// Manager 发现、加载、卸载插件进程
type Manager struct {
	dir      string
	store    *ConfigStore
	logf     func(string)
	interval time.Duration

	mu      sync.Mutex
	plugins map[string]*pluginProc // keyed by hello.Name
	byPath  map[string]string      // path -> name
	stopCh  chan struct{}
	started bool
}

// New 创建插件管理器。Dir 为投放目录，ConfigDir 存放各插件配置。
func New(opts Options) *Manager {
	interval := opts.ScanInterval
	if interval <= 0 {
		interval = defaultScanInterval
	}
	logf := opts.Log
	if logf == nil {
		logf = func(string) {}
	}
	return &Manager{
		dir:      opts.Dir,
		store:    NewConfigStore(opts.ConfigDir),
		logf:     logf,
		interval: interval,
		plugins:  make(map[string]*pluginProc),
		byPath:   make(map[string]string),
		stopCh:   make(chan struct{}),
	}
}

func (m *Manager) log(msg string) {
	if m.logf != nil {
		m.logf(msg)
	}
}

// Start 创建目录、首次扫描并启动热发现轮询
func (m *Manager) Start() error {
	if err := os.MkdirAll(m.dir, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(m.store.dir, 0755); err != nil {
		return err
	}
	m.Scan()
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return nil
	}
	m.started = true
	m.mu.Unlock()
	go m.loop()
	return nil
}

// loop 按扫描间隔轮询投放目录，实现热加载与卸载
func (m *Manager) loop() {
	t := time.NewTicker(m.interval)
	defer t.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-t.C:
			m.Scan()
		}
	}
}

// Stop 停止轮询并结束全部插件进程
func (m *Manager) Stop() {
	m.mu.Lock()
	if m.started {
		select {
		case <-m.stopCh:
		default:
			close(m.stopCh)
		}
		m.started = false
	}
	procs := make([]*pluginProc, 0, len(m.plugins))
	for _, p := range m.plugins {
		procs = append(procs, p)
	}
	m.plugins = make(map[string]*pluginProc)
	m.byPath = make(map[string]string)
	m.mu.Unlock()
	for _, p := range procs {
		p.kill()
	}
}

// fileSnap 待加载插件的路径与文件信息，用于发现替换
type fileSnap struct {
	path string
	info os.FileInfo
}

// Scan 立即重扫插件目录：新增则加载，删除/替换则卸载后重载，崩溃则重启
func (m *Manager) Scan() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		if !os.IsNotExist(err) {
			m.log("扫描插件目录失败: " + err.Error())
		}
		return
	}
	seen := make(map[string]os.FileInfo)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(m.dir, e.Name())
		if !isPluginFile(path, info) {
			continue
		}
		seen[path] = info
	}

	var toLoad []fileSnap
	var toKill []*pluginProc
	var logs []string

	m.mu.Lock()
	for path, name := range m.byPath {
		info, ok := seen[path]
		p := m.plugins[name]
		if !ok {
			if p != nil {
				toKill = append(toKill, p)
				logs = append(logs, "插件已移除: "+name)
			}
			delete(m.plugins, name)
			delete(m.byPath, path)
			continue
		}
		if p == nil || p.modTime != info.ModTime() || p.size != info.Size() {
			if p != nil {
				toKill = append(toKill, p)
				logs = append(logs, "插件已更新: "+name)
			}
			delete(m.plugins, name)
			delete(m.byPath, path)
			toLoad = append(toLoad, fileSnap{path, info})
			continue
		}
		if !p.alive() {
			toKill = append(toKill, p)
			delete(m.plugins, name)
			delete(m.byPath, path)
			toLoad = append(toLoad, fileSnap{path, info})
			logs = append(logs, "插件已退出，准备重启: "+name)
		}
	}
	for path, info := range seen {
		if _, loaded := m.byPath[path]; loaded {
			continue
		}
		already := false
		for _, s := range toLoad {
			if s.path == path {
				already = true
				break
			}
		}
		if !already {
			toLoad = append(toLoad, fileSnap{path, info})
		}
	}
	m.mu.Unlock()

	for _, p := range toKill {
		p.kill()
	}
	for _, msg := range logs {
		m.log(msg)
	}
	for _, s := range toLoad {
		if err := m.load(s.path, s.info); err != nil {
			m.log("加载插件失败 " + filepath.Base(s.path) + ": " + err.Error())
		}
	}
}

// runDir 返回插件实际执行副本目录。Windows 会锁住正在运行的 exe，不能直接跑投放文件。
func (m *Manager) runDir() string {
	return filepath.Join(m.dir, ".run")
}

// stageBinary 复制到 .run 再执行，避免 Windows 锁住投放目录中的原文件导致无法热替换/删除
func (m *Manager) stageBinary(src string, info os.FileInfo) (string, error) {
	if err := os.MkdirAll(m.runDir(), 0755); err != nil {
		return "", err
	}
	dst := filepath.Join(m.runDir(), fmt.Sprintf("%s.%d.%d%s", strings.TrimSuffix(filepath.Base(src), filepath.Ext(src)), os.Getpid(), time.Now().UnixNano(), filepath.Ext(src)))
	in, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dst, in, 0755); err != nil {
		return "", err
	}
	return dst, nil
}

// load 复制并启动插件。hello.Name 冲突时拒绝后加载者，避免同名覆盖。
func (m *Manager) load(path string, info os.FileInfo) error {
	staged, err := m.stageBinary(path, info)
	if err != nil {
		return err
	}
	p, err := startPlugin(staged, info.ModTime(), info.Size(), m.log)
	if err != nil {
		_ = os.Remove(staged)
		return err
	}
	p.path = path // 对外仍记录投放路径，便于按目录项比对
	p.staged = staged
	m.mu.Lock()
	if old, exists := m.plugins[p.hello.Name]; exists {
		m.mu.Unlock()
		p.kill()
		return fmt.Errorf("duplicate plugin name %s (already loaded from %s)", p.hello.Name, old.path)
	}
	if _, exists := m.byPath[path]; exists {
		m.mu.Unlock()
		p.kill()
		return nil
	}
	m.plugins[p.hello.Name] = p
	m.byPath[path] = p.hello.Name
	m.mu.Unlock()
	m.log("已加载插件: " + p.hello.Name + " " + p.hello.Version)
	return nil
}

// isPluginFile 判断目录项是否为可加载插件。Windows 只认 .exe，其他系统要求可执行位。
func isPluginFile(path string, info os.FileInfo) bool {
	if info.IsDir() {
		return false
	}
	name := info.Name()
	if strings.HasPrefix(name, ".") {
		return false
	}
	if name == ".run" {
		return false
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".json", ".md", ".txt", ".tmp", ".so", ".dll", ".dylib":
		return false
	}
	if runtime.GOOS == "windows" {
		return ext == ".exe"
	}
	return info.Mode()&0o111 != 0
}

// enabledOf 读取插件配置中的 enabled；缺省视为启用
func (m *Manager) enabledOf(name string) bool {
	cfg, err := m.store.Load(name)
	if err != nil {
		return true
	}
	if v, ok := cfg["enabled"]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return true
}

// List 返回当前插件快照
func (m *Manager) List() []Info {
	m.mu.Lock()
	procs := make([]*pluginProc, 0, len(m.plugins))
	for _, p := range m.plugins {
		procs = append(procs, p)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(procs))
	for _, p := range procs {
		out = append(out, Info{
			Name:    p.hello.Name,
			Version: p.hello.Version,
			File:    filepath.Base(p.path),
			Match:   append([]string(nil), p.hello.Match...),
			Running: p.alive(),
			Enabled: m.enabledOf(p.hello.Name),
		})
	}
	return out
}

// hintMatch 用 hello.match 做快速过滤：主机名、URL 前缀或子串。空 hints 视为全部放行。
func hintMatch(hints []string, rawURL string) bool {
	if len(hints) == 0 {
		return true
	}
	u, err := url.Parse(rawURL)
	host := ""
	if err == nil {
		host = strings.ToLower(u.Hostname())
	}
	lower := strings.ToLower(rawURL)
	for _, h := range hints {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		if host != "" && (host == h || strings.HasSuffix(host, "."+h)) {
			return true
		}
		if strings.HasPrefix(lower, h) || strings.Contains(lower, h) {
			return true
		}
	}
	return false
}

// Resolve 返回能处理该地址的插件名；无命中返回空串
func (m *Manager) Resolve(rawURL string) string {
	m.mu.Lock()
	candidates := make([]*pluginProc, 0, len(m.plugins))
	for _, p := range m.plugins {
		if p.alive() && hintMatch(p.hello.Match, rawURL) {
			candidates = append(candidates, p)
		}
	}
	m.mu.Unlock()
	for _, p := range candidates {
		if !m.enabledOf(p.hello.Name) {
			continue
		}
		ok, err := p.Match(rawURL)
		if err != nil {
			m.log("插件 match 失败 " + p.hello.Name + ": " + err.Error())
			continue
		}
		if ok {
			return p.hello.Name
		}
	}
	return ""
}

// proc 按插件名取进程句柄
func (m *Manager) proc(name string) *pluginProc {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.plugins[name]
}

// configOf 读取插件配置；失败时返回空 map，避免一次配置错误打断下载
func (m *Manager) configOf(name string) map[string]any {
	cfg, err := m.store.Load(name)
	if err != nil {
		return map[string]any{}
	}
	return cfg
}

// ListItems 调用插件 list
func (m *Manager) ListItems(plugin, rawURL string) (pluginapi.ListResult, error) {
	p := m.proc(plugin)
	if p == nil {
		return pluginapi.ListResult{}, fmt.Errorf("plugin %s not loaded", plugin)
	}
	return p.List(rawURL, m.configOf(plugin))
}

// Prepare 调用插件 prepare
func (m *Manager) Prepare(plugin, rawURL, itemID string) (pluginapi.PrepareResult, error) {
	p := m.proc(plugin)
	if p == nil {
		return pluginapi.PrepareResult{}, fmt.Errorf("plugin %s not loaded", plugin)
	}
	return p.Prepare(rawURL, itemID, m.configOf(plugin))
}

// Probe 调用可选 probe；implemented=false 表示插件未实现
func (m *Manager) Probe(plugin, rawURL, itemID string) (ok bool, implemented bool, err error) {
	p := m.proc(plugin)
	if p == nil {
		return false, false, fmt.Errorf("plugin %s not loaded", plugin)
	}
	return p.Probe(rawURL, itemID, m.configOf(plugin))
}

// LoadConfig / SaveConfig / PublicConfig 供 HTTP API 使用
func (m *Manager) LoadConfig(name string) (map[string]any, error) {
	return m.store.Load(name)
}
func (m *Manager) SaveConfig(name string, cfg map[string]any) error {
	return m.store.Save(name, cfg)
}
func (m *Manager) PublicConfig(name string) (map[string]any, error) {
	return m.store.PublicView(name)
}

// Has 判断指定名称的插件是否已加载
func (m *Manager) Has(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.plugins[name]
	return ok
}
