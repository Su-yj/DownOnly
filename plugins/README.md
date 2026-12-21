# 插件源码目录

本目录中的插件会在 `build.sh` / `build.ps1` 编译到 `data/plugins/`。Docker 构建会把插件放到镜像内的 `/app/bundled-plugins`，容器启动后再同步到 `data/plugins/`。

当前内置：

- `modelscope/`：ModelScope 模型与数据集下载适配

运行中的主程序会轮询 `data/plugins/`，放入或删除可执行文件即可热加载/卸载。
