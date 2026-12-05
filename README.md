# PT-Forward

PT 刷流/转发/辅种工具

纯AI开发，有建议/bug可以提Issues反馈，自己是账号安全的第一责任人，账号风险需自行承担。

## 部署暴露面须知

- **`/metrics`、`/healthz`**：不经认证与统一安全链直接挂载（供 Prometheus/sidecar 抓取）——请确保仅内网可达；公网部署需加网络限制或反代层基础认证。
- **`/cookiecloud/`**（内置 CookieCloud server）：按协议兼容要求为匿名端点（CookieCloud 客户端不携带系统认证）——`get` 按 UUID 返回端到端加密密文（需密码才能解密）、`update` 有配置 UUID 绑定校验。UUID 即能力凭证，请勿外泄；公网部署建议对该前缀做来源限制。
- **反向代理部署**：必须配置可信代理（`security.trusted_proxies`），否则登录锁定与 IP 审计将取到代理 IP（启动日志会提示该语义）。
- **URL 校验边界**：站点 BaseURL 校验（私网拒绝+官方域名族）中的 DNS 检查在解析失败时放行——非 DNS rebinding 完整防护（纵深防御的一层而非唯一防线）。
