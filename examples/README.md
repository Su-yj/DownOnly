# 插件示例

本目录提供一个最小可运行的 DownOnly 插件，用来演示协议里的 `hello` / `match` / `list` / `prepare`。

示例源码不会被 `build.sh` / `build.ps1` 自动编译。需要时自行构建，再把产物放入 `data/plugins/`。

## 编译

在仓库根目录执行：

```bash
# Linux / macOS
go build -ldflags="-s -w" -o data/plugins/demo ./examples/demo

# Windows
go build -ldflags="-s -w" -o data/plugins/demo.exe ./examples/demo
```

主程序约 2 秒内加载该文件。删除或替换文件即可卸载/更新。

## 试用

加载后，在 WebUI 添加：

```
https://plugin.example/pack
```

插件会展开为两个测速文件，并在每次下载前生成 Cloudflare 测速直链。可选在插件面板填写 `token`，请求时会带上 `X-Token` 头。

协议与宿主行为见 [docs/plugins.md](../docs/plugins.md)。
