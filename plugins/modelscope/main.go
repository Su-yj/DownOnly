package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"downonly/pluginapi"
)

const (
	apiBase     = "https://www.modelscope.cn"
	maxPages    = 400
	pageSize    = 3000
	httpTimeout = 45 * time.Second
	listTTLSec  = 600
)

type modelscopePlugin struct {
	client *http.Client
}

type repoRef struct {
	Kind     string
	Owner    string
	Name     string
	Revision string
}

func (p *modelscopePlugin) Hello() pluginapi.Hello {
	return pluginapi.Hello{
		Name:    "modelscope",
		Version: "1.0.0",
		Match:   []string{"modelscope.cn", "www.modelscope.cn"},
	}
}

func (p *modelscopePlugin) Match(rawURL string) (bool, error) {
	_, ok := parseRepoURL(rawURL)
	return ok, nil
}

func (p *modelscopePlugin) List(rawURL string, config map[string]any) (pluginapi.ListResult, error) {
	repo, ok := parseRepoURL(rawURL)
	if !ok {
		return pluginapi.ListResult{}, fmt.Errorf("不是 ModelScope 模型或数据集地址")
	}
	token := configString(config, "token")
	var (
		items []pluginapi.Item
		err   error
	)
	if repo.Kind == "models" {
		items, err = p.listModelFiles(repo, token)
	} else {
		items, err = p.listDatasetFiles(repo, token)
	}
	if err != nil {
		return pluginapi.ListResult{}, err
	}
	if len(items) == 0 {
		return pluginapi.ListResult{}, fmt.Errorf("仓库中没有可下载文件")
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Size == items[j].Size {
			return items[i].ID < items[j].ID
		}
		return items[i].Size > items[j].Size
	})
	return pluginapi.ListResult{Items: items, TTLSec: listTTLSec}, nil
}

func (p *modelscopePlugin) Prepare(rawURL, itemID string, config map[string]any) (pluginapi.PrepareResult, error) {
	repo, ok := parseRepoURL(rawURL)
	if !ok {
		return pluginapi.PrepareResult{}, fmt.Errorf("不是 ModelScope 模型或数据集地址")
	}
	if strings.TrimSpace(itemID) == "" {
		return pluginapi.PrepareResult{}, fmt.Errorf("缺少文件路径")
	}
	q := url.Values{}
	q.Set("Revision", repo.Revision)
	q.Set("FilePath", itemID)
	dl := fmt.Sprintf("%s/api/v1/%s/%s/%s/repo?%s",
		apiBase, repo.Kind, url.PathEscape(repo.Owner), url.PathEscape(repo.Name), q.Encode())
	return pluginapi.PrepareResult{URL: dl, Headers: authHeaders(configString(config, "token"))}, nil
}

func parseRepoURL(rawURL string) (repoRef, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return repoRef{}, false
	}
	host := strings.ToLower(u.Hostname())
	if host != "modelscope.cn" && host != "www.modelscope.cn" {
		return repoRef{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 {
		return repoRef{}, false
	}
	kind := parts[0]
	if kind != "models" && kind != "datasets" {
		return repoRef{}, false
	}
	owner, name := parts[1], parts[2]
	if owner == "" || name == "" {
		return repoRef{}, false
	}
	rev := firstNonEmpty(u.Query().Get("Revision"), u.Query().Get("revision"), "master")
	return repoRef{Kind: kind, Owner: owner, Name: name, Revision: rev}, true
}

func (p *modelscopePlugin) listModelFiles(repo repoRef, token string) ([]pluginapi.Item, error) {
	q := url.Values{}
	q.Set("Revision", repo.Revision)
	q.Set("Recursive", "true")
	endpoint := fmt.Sprintf("%s/api/v1/models/%s/%s/repo/files?%s",
		apiBase, url.PathEscape(repo.Owner), url.PathEscape(repo.Name), q.Encode())
	body, err := p.getJSON(endpoint, token)
	if err != nil {
		return nil, err
	}
	return blobsFromFiles(extractFiles(body)), nil
}

func (p *modelscopePlugin) listDatasetFiles(repo repoRef, token string) ([]pluginapi.Item, error) {
	var items []pluginapi.Item
	seen := map[string]struct{}{}
	for page := 1; page <= maxPages; page++ {
		q := url.Values{}
		q.Set("Revision", repo.Revision)
		q.Set("Root", "/")
		q.Set("Recursive", "True")
		q.Set("PageNumber", fmt.Sprintf("%d", page))
		q.Set("PageSize", fmt.Sprintf("%d", pageSize))
		endpoint := fmt.Sprintf("%s/api/v1/datasets/%s/%s/repo/tree?%s",
			apiBase, url.PathEscape(repo.Owner), url.PathEscape(repo.Name), q.Encode())
		body, err := p.getJSON(endpoint, token)
		if err != nil {
			return nil, err
		}
		files := extractFiles(body)
		if len(files) == 0 {
			break
		}
		for _, item := range blobsFromFiles(files) {
			if _, ok := seen[item.ID]; ok {
				continue
			}
			seen[item.ID] = struct{}{}
			items = append(items, item)
		}
		total := jsonInt64(body["TotalCount"])
		if data, ok := body["Data"].(map[string]any); ok && total == 0 {
			total = jsonInt64(data["TotalCount"])
		}
		if total > 0 && int64(page*pageSize) >= total {
			break
		}
		if len(files) < pageSize {
			break
		}
		if page == maxPages {
			return nil, fmt.Errorf("数据集文件过多，已超过分页上限")
		}
	}
	return items, nil
}

func (p *modelscopePlugin) getJSON(endpoint, token string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "DownOnly-ModelScope-Plugin/1.0")
	for k, v := range authHeaders(token) {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ModelScope API HTTP %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	if code := jsonInt(body["Code"]); code != 0 && code != 200 {
		msg, _ := body["Message"].(string)
		if msg == "" {
			msg = fmt.Sprintf("code %d", code)
		}
		return nil, fmt.Errorf("ModelScope API: %s", msg)
	}
	return body, nil
}

func authHeaders(token string) map[string]string {
	headers := map[string]string{}
	if token == "" {
		return headers
	}
	headers["Authorization"] = "Bearer " + token
	headers["Cookie"] = "m_session_id=" + token
	return headers
}

func extractFiles(body map[string]any) []map[string]any {
	data, _ := body["Data"].(map[string]any)
	var raw any
	if data != nil {
		if v, ok := data["Files"]; ok {
			raw = v
		} else {
			raw = data
		}
	} else {
		raw = body["Data"]
	}
	arr, _ := raw.([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func blobsFromFiles(files []map[string]any) []pluginapi.Item {
	items := make([]pluginapi.Item, 0, len(files))
	for _, f := range files {
		if isTree(f) || !isBlob(f) {
			continue
		}
		fp := filePath(f)
		if fp == "" {
			continue
		}
		items = append(items, pluginapi.Item{ID: fp, Name: path.Base(fp), Size: fileSize(f)})
	}
	return items
}

func jsonInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case int:
		return int64(n)
	case int64:
		return n
	}
	return 0
}

func filePath(f map[string]any) string {
	if s, ok := f["Path"].(string); ok && s != "" {
		return s
	}
	if s, ok := f["Name"].(string); ok {
		return s
	}
	return ""
}

func fileSize(f map[string]any) int64 {
	return jsonInt64(f["Size"])
}

func jsonInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

func isBlob(f map[string]any) bool {
	t, _ := f["Type"].(string)
	return t == "" || strings.EqualFold(t, "blob")
}

func isTree(f map[string]any) bool {
	t, _ := f["Type"].(string)
	return strings.EqualFold(t, "tree")
}

func configString(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	s, _ := cfg[key].(string)
	return strings.TrimSpace(s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func main() {
	p := &modelscopePlugin{client: &http.Client{Timeout: httpTimeout}}
	pluginapi.Main(p)
}
