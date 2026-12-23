## fireworks-nexus-cpa v0.1.2

- 修复 `coding-only` 模式下未打 `coding` 标签的 `*-flex` / `*-fast` 路由被误过滤的问题
- 过滤无权限的 `flex-spot` 档位（与 `spot` 一致）
- 新增 `catalog.priority-suffix`（默认开启）：为支持 Priority 档的模型发布 `<model>:priority` 虚拟后缀，请求时自动注入 `"service_tier": "priority"` 并保持响应模型名一致
