## fireworks-nexus-cpa v0.1.0

- 接入 Fireworks Nexus 多账号 Key 池与双向凭证同步（支持 CPA / CPAMP）
- 支持 OpenAI Chat Completions、Anthropic Messages、OpenAI Responses 三协议原生转发
- 支持 `/v1/serverless/models` 分页目录发现（含 `auto`、标准模型、fast/ultrafast/us 路由与 `-latest` 别名）
- 接入 CPA 原生 `QuotaProvider`，支持 5 小时滚动窗口与月度额度查询及套餐识别
- 内置独立插件设置页与实时模型白名单选择器
