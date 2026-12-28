# ThingsPanel gotify notification provider
独立通知 SDK frozen HTTP v1 插件，不是设备接入 Connector Kit。使用 ThingsPanel notification-plugin-sdk 官方 snapshot，Apache-2.0，除 import module path 外 SDK 内容保留；无外部 Go 依赖。Telegram/Gotify API 采用独立实现，不复制 WebThings 代码。
- 仅单次纯文本发送，支持标题，无模板、平台控制、群发、回执或自动重试。accepted 仅供应商接受，不代表手机送达；不确定结果 unknown 非重试。
- 启动必须配置 NOTIFICATION_PLUGIN_TOKEN（平台专用独立高熵 token）；默认监听 127.0.0.1:5080，容器需指定 NOTIFICATION_PLUGIN_LISTEN=:5080 并由部署方限制仅可信平台网络，禁止公网或任意租户直连。
- GET /v1/manifest、GET /healthz、POST /v1/validate、POST /v1/send 均使用平台 bearer token。健康和校验不访问外部服务；仅 Send 发一个授权通知。
- 通过平台正式通知插件注册流程导入 authenticated manifest，核对原始响应摘要、提供实例配置并验证 Core/UI schema，平台已存在通知核心与插件发现机制，当前仓未验证实际版本安装和操作。
- No real provider sends. No production credentials in source. Tests use local fixtures, no provider API call, no commercial delivery claim. Release binary and candidate Dockerfile; registry digest and official install path separate.

## Gotify
运营方设置 GOTIFY_APPROVED_ORIGIN 为固定 HTTPS origin（无 path、token、query），若是自建私网 Gotify，须另设置 GOTIFY_APPROVED_CIDRS 精确目标范围；拒绝 loopback/link-local/multicast，无代理、重定向。解析并固定校验后的 IP 连接，正常 TLS 证书验证。从 Gotify 所有者申请 application token，存平台实例 app_token；recipient.kind=webhook，address=default；每次 POST /message with X-Gotify-Key, JSON title/message/priority=5。legacy webhook 的签名与 JSON 定式无法直接适配此 token 和消息体。见 https://gotify.net/docs/pushmsg。

## 1.0.1 管理网关兼容候选
官方通知管理器 v1.4.9 启动插件时提供 HTTPS_PROXY，不提供 GOTIFY_APPROVED_ORIGIN。1.0.1 支持两种互斥运行方式：
- 托管模式：未设置 GOTIFY_APPROVED_ORIGIN，启动必须有管理器提供的认证 HTTP CONNECT 代理 HTTPS_PROXY；配置中填写 app_token 和 origin，例如 https://gotify.example.com（仅示例）。origin 必须是 HTTPS DNS 主机的 443 端口，无路径、凭据、查询或片段。请求始终由 CONNECT 代理转发，禁止重定向和直连回退。签名目录必须列出该真实授权域名为 egressHosts；管理器负责目标域名及公网 IP 的强制校验。默认签名目录不能用于任意自建域名；私有 IP 在官方管理网关中禁止。配置验证仅检查结构，实际是否获准由网关决定。
- 独立运维模式：环境变量 GOTIFY_APPROVED_ORIGIN 固定目标，保留 GOTIFY_APPROVED_CIDRS 私网授权控制及直连限制；旧 app_token 配置无需修改。若配置 origin，必须精确匹配固定值。此方式不使用管理器的代理；不声称受官方托管网关支持。

资源中心 OCI 摘要审核与官方签名目录不同。生产签名目录需要真实授权域名、目录维护方签名、管理器内隔离安装，以及告警触发/恢复和真实服务验收。未进行真实通知、签名目录发布或生产部署。
