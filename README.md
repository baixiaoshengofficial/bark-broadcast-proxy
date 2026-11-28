# bark-broadcast-proxy

[Bark](https://github.com/Finb/Bark) server 的广播代理：收到任意一台设备的推送请求后，自动转发给 bark-server 中注册的全部设备。

## 原理

- 反向代理在 bark-server 前面，API 完全兼容（`/ping`、`/register`、`POST /push`、`GET /:key/...`）
- `/ping`、`/register` 等接口原样透传给 bark-server
- 推送接口（`POST /push`、`GET /:key/标题/内容`）会读取 `bark.db` 中所有 device token，并行广播
- 设备注册、token 管理仍由原版 bark-server 负责，本程序不修改其数据（只读复制 bark.db 到临时文件后查询，避免与 bark-server 的文件锁冲突）

## 部署

```bash
go build -o bark-proxy main.go
```

修改 `main.go` 顶部常量后编译：

```go
const (
	backend = "http://127.0.0.1:28080" // bark-server 地址
	dbPath  = "/vol1/@appshare/bark/bark.db" // bark.db 路径
	listen  = ":28081"                   // 代理监听端口
)
```

## systemd

```ini
[Unit]
Description=Bark broadcast proxy
After=network.target

[Service]
Type=simple
ExecStart=/path/to/bark-proxy
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
```

## 使用

客户端（Bark App / 脚本）把服务器地址改为代理地址即可，URL 用法与原版完全一致：

```
GET  http://proxy:28081/任意key/标题/内容?sound=bell
POST http://proxy:28081/push  {"title":"...","body":"..."}
```

推送中的 `device_key` 会被忽略，所有注册设备都会收到。
