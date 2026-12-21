// 最小 DownOnly 插件示例：把 plugin.example 页面展开为两个测速文件。
package main

import (
	"fmt"
	"net/url"
	"strings"

	"downonly/pluginapi"
)

const matchHost = "plugin.example"

type demoPlugin struct{}

// Hello 启动后首先写出握手。Match 提示宿主可先按主机名过滤。
func (demoPlugin) Hello() pluginapi.Hello {
	return pluginapi.Hello{
		Name:    "demo",
		Version: "1.0.0",
		Match:   []string{matchHost},
	}
}

// Match 确认是否处理该地址。真正是否接管仍以本方法为准。
func (demoPlugin) Match(rawURL string) (bool, error) {
	return isDemoURL(rawURL), nil
}

// List 只返回稳定文件 id 和大小，不要在这一步签发短时下载地址。
func (demoPlugin) List(rawURL string, config map[string]any) (pluginapi.ListResult, error) {
	if !isDemoURL(rawURL) {
		return pluginapi.ListResult{}, fmt.Errorf("不是 demo 插件地址")
	}
	return pluginapi.ListResult{
		Items: []pluginapi.Item{
			{ID: "64k.bin", Name: "64k.bin", Size: 64 * 1024},
			{ID: "1m.bin", Name: "1m.bin", Size: 1024 * 1024},
		},
		TTLSec: 60,
	}, nil
}

// Prepare 在每次下载前生成公网直链。返回地址必须能通过宿主的 SSRF 校验。
func (demoPlugin) Prepare(rawURL, itemID string, config map[string]any) (pluginapi.PrepareResult, error) {
	if !isDemoURL(rawURL) {
		return pluginapi.PrepareResult{}, fmt.Errorf("不是 demo 插件地址")
	}
	bytes, ok := fileBytes(itemID)
	if !ok {
		return pluginapi.PrepareResult{}, fmt.Errorf("未知文件: %s", itemID)
	}
	headers := map[string]string{}
	if token := configString(config, "token"); token != "" {
		headers["X-Token"] = token
	}
	return pluginapi.PrepareResult{
		URL:     fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", bytes),
		Headers: headers,
	}, nil
}

func isDemoURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == matchHost || strings.HasSuffix(host, "."+matchHost)
}

func fileBytes(itemID string) (int64, bool) {
	switch itemID {
	case "64k.bin":
		return 64 * 1024, true
	case "1m.bin":
		return 1024 * 1024, true
	default:
		return 0, false
	}
}

func configString(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	s, _ := cfg[key].(string)
	return strings.TrimSpace(s)
}

// main 进入插件协议循环。业务日志请写 stderr，不要污染 stdout。
func main() {
	pluginapi.Main(demoPlugin{})
}
