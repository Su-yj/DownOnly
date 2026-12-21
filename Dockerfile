# 第一阶段：编译
FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY . .
RUN go mod init downonly || true
RUN go mod tidy
RUN go build -ldflags="-s -w" -o downonly
# 插件编译到独立目录，避免和运行时挂载的 /app/data 混在一起
RUN mkdir -p /out/plugins \
    && for dir in plugins/*/; do \
         [ -d "$dir" ] || continue; \
         name=$(basename "$dir"); \
         if [ -f "${dir}go.mod" ] || find "$dir" -maxdepth 1 -name '*.go' | grep -q .; then \
           go build -ldflags="-s -w" -o "/out/plugins/${name}" "./${dir}"; \
         fi; \
       done

# 第二阶段：运行
FROM alpine:latest
WORKDIR /app

# 设置中国时区
RUN apk add --no-cache tzdata \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo "Asia/Shanghai" > /etc/timezone
ENV TZ=Asia/Shanghai

# 复制编译好的二进制文件
COPY --from=builder /app/downonly .
# 复制前端文件
COPY --from=builder /app/index.html .
# 复制图标资源
COPY --from=builder /app/icons ./icons
# 内置插件放在 /app/bundled-plugins；启动时再同步到 data/plugins
# 这样即使挂载了宿主机 data 目录，也不会把镜像内插件盖掉后无法恢复
COPY --from=builder /out/plugins /app/bundled-plugins

# 创建数据目录
RUN mkdir -p /app/data /app/data/plugins /app/data/plugin-config /app/bundled-plugins

# 开放 8080 端口
EXPOSE 8080

# 运行命令
ENTRYPOINT ["./downonly"]
