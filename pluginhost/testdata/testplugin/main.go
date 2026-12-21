package main

import (
	"os"
	"strings"

	"downonly/pluginapi"
)

type testPlugin struct{}

func (testPlugin) Hello() pluginapi.Hello {
	return pluginapi.Hello{Name: "testplugin", Version: "1.0.0", Match: []string{"plugin.test"}}
}

func (testPlugin) Match(rawURL string) (bool, error) {
	return strings.Contains(rawURL, "plugin.test"), nil
}

func (testPlugin) List(rawURL string, config map[string]any) (pluginapi.ListResult, error) {
	return pluginapi.ListResult{
		Items: []pluginapi.Item{
			{ID: "one.bin", Name: "one.bin", Size: 4},
			{ID: "two.bin", Name: "two.bin", Size: 4},
		},
		TTLSec: 60,
	}, nil
}

func (testPlugin) Prepare(rawURL, itemID string, config map[string]any) (pluginapi.PrepareResult, error) {
	base := os.Getenv("DOWNONLY_TEST_DOWNLOAD_BASE")
	if base == "" {
		base = "https://cdn.plugin.test"
	}
	token, _ := config["token"].(string)
	headers := map[string]string{}
	if token != "" {
		headers["X-Token"] = token
	}
	return pluginapi.PrepareResult{
		URL:       strings.TrimRight(base, "/") + "/" + itemID + "?sig=1",
		Headers:   headers,
		ExpiresAt: 0,
	}, nil
}

func main() {
	pluginapi.Main(testPlugin{})
}
