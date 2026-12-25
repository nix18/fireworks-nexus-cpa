## fireworks-nexus-cpa v0.1.6

- 修复关闭模型前缀（`model-prefix.enabled: false`）时，响应中的上游长路径（如 `accounts/fireworks/routers/deepseek-v4p1-flash-1214-flex`）未被还原回请求的短模型名，导致监控统计出现模型不一致的问题
- 设置页中 `model-prefix.apply-to-response` 开关在关闭前缀时保持可编辑状态
