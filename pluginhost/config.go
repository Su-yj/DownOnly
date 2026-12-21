package pluginhost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const redactedSecret = "********"

// ConfigStore 读写 data/plugin-config/<name>.json
type ConfigStore struct {
	dir string
	mu  sync.Mutex
}

// NewConfigStore 创建插件配置存储
func NewConfigStore(dir string) *ConfigStore {
	return &ConfigStore{dir: dir}
}

// path 返回插件配置文件路径
func (s *ConfigStore) path(name string) string {
	return filepath.Join(s.dir, sanitizePluginName(name)+".json")
}

// sanitizePluginName 去掉路径分隔符，防止配置文件名穿越目录
func sanitizePluginName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "..", "")
	name = strings.ReplaceAll(name, "/", "")
	name = strings.ReplaceAll(name, "\\", "")
	return name
}

// Load 读取插件配置。文件不存在时返回空 map。
func (s *ConfigStore) Load(name string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(name)
}

func (s *ConfigStore) loadLocked(name string) (map[string]any, error) {
	data, err := os.ReadFile(s.path(name))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cfg, nil
}

// Save 写入插件配置。前端回传的脱敏占位符会保留磁盘上的原密钥。
func (s *ConfigStore) Save(name string, cfg map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return err
	}
	old, _ := s.loadLocked(name)
	merged := mergeSecrets(old, cfg)
	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path(name) + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(name))
}

// PublicView 返回给前端的配置，密钥字段脱敏
func (s *ConfigStore) PublicView(name string) (map[string]any, error) {
	cfg, err := s.Load(name)
	if err != nil {
		return nil, err
	}
	return redactSecrets(cfg), nil
}

// isSecretKey 按字段名判断是否为密钥，供脱敏与合并使用
func isSecretKey(k string) bool {
	k = strings.ToLower(k)
	return strings.Contains(k, "token") || strings.Contains(k, "secret") ||
		strings.Contains(k, "password") || strings.Contains(k, "passwd") ||
		strings.HasSuffix(k, "key") || strings.Contains(k, "auth")
}

// redactSecrets 把非空密钥替换为占位符，避免随 API 回传明文
func redactSecrets(cfg map[string]any) map[string]any {
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		if isSecretKey(k) {
			if s, ok := v.(string); ok && s != "" {
				out[k] = redactedSecret
				continue
			}
		}
		out[k] = v
	}
	return out
}

// mergeSecrets 若前端提交空值或脱敏占位符，则保留原密钥
func mergeSecrets(old, incoming map[string]any) map[string]any {
	if incoming == nil {
		incoming = map[string]any{}
	}
	out := make(map[string]any, len(incoming))
	for k, v := range incoming {
		if isSecretKey(k) {
			s, _ := v.(string)
			if s == "" || s == redactedSecret {
				if old != nil {
					if prev, ok := old[k]; ok {
						out[k] = prev
						continue
					}
				}
			}
		}
		out[k] = v
	}
	return out
}
