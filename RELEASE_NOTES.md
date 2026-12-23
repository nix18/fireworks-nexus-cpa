## fireworks-nexus-cpa v0.1.4

- 当 Nexus 配额响应中 `rollingWindow` 为空（`null` 或缺少 `usedPercent`）但 `monthly` 有有效读数时，补齐 `rolling` 窗口（`RemainingFraction = 1.0`，`ResetTime = ""`）并排在 `monthly` 之前
- 保持 `rollingWindow` 与 `monthly` 同时缺失或为空响应时返回错误，避免伪造配额读数
