# 插件源码目录

本目录用于存放可选的本地插件源码。`build.sh` / `build.ps1` 会把其中的插件编译到 `data/plugins/`。Docker 构建会把插件放到镜像内的 `/app/bundled-plugins`，容器启动后再同步到 `data/plugins/`。

主程序不内置资源适配插件。入门示例见 [`examples/demo`](../examples/demo)。

运行中的主程序会轮询 `data/plugins/`，放入或删除可执行文件即可热加载/卸载。Windows 下请投放 `.exe`。
