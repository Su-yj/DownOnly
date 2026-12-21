# DownOnly 插件开发

DownOnly 通过独立可执行文件扩展资源下载适配。主程序负责限速、流量统计、SSRF 校验和实际 HTTP 下载；插件负责把用户填写的页面地址解析成可下载请求。

## 目录

| 路径 | 用途 |
|------|------|
| `plugins/<name>/` | 插件源码，源码构建时自动编译 |
| `data/plugins/` | 运行时投放目录，支持热加载/卸载 |
| `data/plugin-config/<name>.json` | 插件配置，例如 token |
| `plugins/modelscope/` | 内置 ModelScope 模型/数据集插件 |

把可执行文件放入 `data/plugins/` 后，主程序约 2 秒内加载。删除或替换文件即可卸载/更新。Windows 下请投放 `.exe`。

Docker 部署通常会把宿主机目录挂载到 `/app/data`，这会盖住镜像层里的同路径文件。因此内置插件先放在 `/app/bundled-plugins`，启动时再同步到挂载后的 `data/plugins/`。目标位置已有同名文件时不会覆盖。

## 协议

插件启动后必须先向 **stdout** 写一行 hello JSON，之后按行处理请求。日志只能写 **stderr**。

```json
{"type":"hello","name":"modelscope","version":"1.0.0","protocol":1,"match":["modelscope.cn"]}
```

宿主请求：

```json
{"id":1,"method":"match","params":{"url":"https://modelscope.cn/models/org/name"}}
{"id":2,"method":"list","params":{"url":"...","config":{"token":"..."}}}
{"id":3,"method":"prepare","params":{"url":"...","item_id":"path/to/file","config":{}}}
```

成功响应：`{"id":1,"result":{...}}`  
失败响应：`{"id":1,"error":{"message":"..."}}`

### 方法

- `match` → `{"matched":true}`
- `list` → `{"items":[{"id":"...","name":"...","size":123}],"ttl_sec":600}`  
  只返回稳定文件 id，不要在这一步签发大量短时 URL。
- `prepare` → `{"url":"https://...","headers":{"Authorization":"Bearer ..."},"expires_at":0}`  
  每次下载前调用。`expires_at` 为 Unix 秒，`0` 表示未知。
- `probe`（可选）→ `{"ok":true}`  
  未实现时宿主对 `prepare` 结果做 Range 探测。

`hello.match` 用于快速过滤：主机名、URL 前缀或子串。真正是否处理仍以 `match` 为准。

## Go SDK

```go
package main

import "downonly/pluginapi"

type myPlugin struct{}

func (myPlugin) Hello() pluginapi.Hello {
    return pluginapi.Hello{Name: "demo", Version: "1.0.0", Match: []string{"example.com"}}
}
func (myPlugin) Match(url string) (bool, error) { return true, nil }
func (myPlugin) List(url string, config map[string]any) (pluginapi.ListResult, error) {
    return pluginapi.ListResult{Items: []pluginapi.Item{{ID: "a.bin"}}}, nil
}
func (myPlugin) Prepare(url, itemID string, config map[string]any) (pluginapi.PrepareResult, error) {
    return pluginapi.PrepareResult{URL: "https://cdn.example.com/" + itemID}, nil
}

func main() { pluginapi.Main(myPlugin{}) }
```

其他语言只要遵守同一 JSON 行协议即可。

## 宿主行为

- 未命中任何插件时，地址按原直链下载。
- 用户源的状态、慢切换、限流冷却仍按填写的地址跟踪，不会展开成文件列表。
- 多文件源会在同一源内连续下载，每个文件 GET 前重新 `prepare`。
- 下载返回 401/403 时，宿主会对该文件再 `prepare` 一次并重试。
- 插件返回的 URL 及其重定向目标必须是公网 HTTP(S)。

## ModelScope 插件

源码构建、Docker 镜像和官方发布包都会带上该插件。在 WebUI 添加：

- `https://modelscope.cn/models/deepseek-ai/DeepSeek-V4.1-Flash-1214`
- `https://modelscope.cn/datasets/DAGroup-PKU/HumanNet`

公开仓库可不配 token；私有仓库在插件面板填写 token，保存到 `data/plugin-config/modelscope.json`。大文件下载地址会 302 到带时效签名的 CDN，主程序每次请求都会重新走仓库下载入口。
