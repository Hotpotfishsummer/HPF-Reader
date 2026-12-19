# 工程落地拆解与风险登记册（v0.8 → v1.0 执行手册）

> **目的**：将 [ROADMAP-V08-V20.md](ROADMAP-V08-V20.md) 与三份技术蓝图拆解为可直接开工的 **Sprint 级任务包、文件落位清单、验收门禁与风险预案**（纯规划文档，不含生产代码改动）。

---

## 一、v0.8 执行拆解：体验深水区与同步地基（预计 3–4 周）

### Sprint 8.1：桌面端 SQLite 迁移 + OpenAPI 契约补齐
| 任务 ID | 任务内容 | 预计改动范围 | 验收标准（DoD） |
|---|---|---|---|
| **S8-01** | 补齐 `/v1/clip/url`、`/v1/clip/rss/preview`、`/v1/clip/rss/digest` 至 `api/openapi.yaml` 并重新生成 `schema.d.ts` | `api/openapi.yaml`、`apps/client/frontend/src/api/schema.d.ts` | `TestOpenAPIHasNoDuplicateMappingKeys` 与 `vue-tsc` 全绿 |
| **S8-02** | 桌面端引入 `modernc.org/sqlite`（WAL + FTS5），实现 `library.json` / `progress.json` 自动无损迁移并保留 `.migrated.bak` | `apps/client/librarydb.go`、`apps/client/libraryservice.go` | 10,000 条模拟书目查询 < 30ms；旧 JSON 迁移单测通过；重启零丢失 |
| **S8-03** | 服务端异步封面提取与 `GET /v1/books/{bookId}/cover`（WebP 320px + 强 ETag） | `apps/server/internal/booktext/cover.go`、`internal/httpapi/books.go`、`00012_covers_and_series.sql` | 书库页首次加载封面流量下降 ≥ 85%，304 命中正常 |

### Sprint 8.2：HLC 同步 v2 扩展（统计 + 书架合集）
| 任务 ID | 任务内容 | 预计改动范围 | 验收标准（DoD） |
|---|---|---|---|
| **S8-04** | 服务端 `internal/sync` 支持 `reading_stats_daily`（G-Counter 按设备分桶取 MAX）与 `book_meta`（LWW） | `internal/sync/engine.go`、`internal/store/sync_store.go`、`00013_sync_v2_entities.sql` | 三端离线各读 15 分钟上线同步后精确汇总 45 分钟，幂等不翻倍 |
| **S8-05** | 客户端接入 `reading_stats_daily` 与 `book_meta` 双向同步，并锁定旧客户端忽略未知 `entity` 的回归测试 | `src/features/sync/`、`src/features/stats/`、`src/features/library/stores/bookMetaStore.ts` | 跨端集成测试 + 混跑兼容单测全绿 |

### Sprint 8.3：PDF 深研与漫画专项
| 任务 ID | 任务内容 | 预计改动范围 | 验收标准（DoD） |
|---|---|---|---|
| **S8-06** | 服务端 `booktext/pdf.go` 数字 PDF 文本层提取（含纯扫描 PDF 探测降级），打通 AI 问书与翻译 | `apps/server/internal/booktext/pdf.go`、`apps/client/frontend/src/reader/format.ts` | 数字论文 PDF 可正常建索引并完成防剧透问书；扫描版诚实提示 |
| **S8-07** | 前端 PDF 智能裁白边（离屏缩略 Canvas 扫描 + TextLayer 同步偏移） | `apps/client/frontend/src/vendor/foliate-js/pdf.js`、`ReaderSettingsPopover.vue` | 裁白边后文字放大且划词选区偏移 < 2px |
| **S8-08** | 漫画（CBZ）RTL 镜像翻页 + 双页封面单页偏移 + 条漫无缝纵滚 | `apps/client/frontend/src/reader/`、`stores/settings.ts` | 日漫双页跨页对齐正确，条漫无白缝 |

---

## 二、v0.9 执行拆解：防剧透 AI 2.0 与互动图谱（预计 4–5 周）

### Sprint 9.1：Hybrid RAG（BM25 + pgvector RRF）
| 任务 ID | 任务内容 | 预计改动范围 | 验收标准（DoD） |
|---|---|---|---|
| **S9-01** | 迁移 `00011_passage_embeddings.sql` + `internal/ai/embedder.go`（支持 OpenAI / Ollama / 兼容端点） | `internal/db/migrations/`、`internal/ai/`、`internal/worker/bookindex.go` | 普通无 pgvector 的 Postgres 迁移零报错；有 pgvector 自动建表索引 |
| **S9-02** | `internal/rag/hybrid.go` 实现 RRF 融合 + 2.5s 超时自动降级纯 BM25 + 零剧透边界单测 | `internal/rag/`、`internal/httpapi/ask.go` | 语义同义提问 Top-5 召回率显著提升；任何路径不泄漏 `> maxProgress` 文本 |

### Sprint 9.2：互动人物关系图谱 v2 & 系列宇宙
| 任务 ID | 任务内容 | 预计改动范围 | 验收标准（DoD） |
|---|---|---|---|
| **S9-03** | 图谱时间轴滑块 + 热启动坐标防乱飞 + 点击节点/边跳回阅读器原文进度 | `src/features/graph/CharacterGraphPanel.vue`、`ReaderPane.vue` | 拖动进度滑块流畅无剧透；独立窗口点击可驱动主窗口跳转 |
| **S9-04** | 人工纠偏闭环（合并别名/改名/隐藏误边）接入 `internal/corrections` 重放 + 防剧透人物小传卡 | `internal/httpapi/charactergraph.go`、`CharacterGraphPanel.vue` | 修正后重跑 AI 抽取仍保留人工结论；人物小传严格限于已读章节 |
| **S9-05** | 划词语境释义 / 句法拆解 / 白话公式 4 模式 + 跨书「系列宇宙」联查 | `internal/httpapi/ai.go`、`TranslateBubble.vue`、`internal/httpapi/series.go` | 系列第 2 部问书自动拥有第 1 部 100% + 第 2 部已读进度边界 |

---

## 三、v1.0 执行拆解：听读、剪藏生态与全平台正式发版（预计 4–6 周）

| 任务 ID | 任务内容 | 验收标准（DoD） |
|---|---|---|
| **S10-01** | 服务端 `TTSProvider`（Edge TTS 默认 + OpenAI + 自托管 Kokoro/CosyVoice）与 `storage.Store` 章节音频缓存 | 重复播放同章缓存命中率 100%；支持倍速、睡眠定时与句级高亮翻页 |
| **S10-02** | `POST /v1/clip/html` + Scoped PAT（`00015_scoped_tokens.sql`）+ Chrome/Edge 浏览器剪藏扩展（MV3） | 登录态付费文章/知乎/微信公众号 1 键剪藏为离线 EPUB |
| **S10-03** | 服务端 RSS 订阅表（`00014_rss_and_digest.sql`）+ 每日早报定时 Worker | 每天定时自动合成昨日新文合集 EPUB 并同步到各端 |
| **S10-04** | Web 离线 PWA（OPFS 存书）+ GitHub Actions 多平台发布（Win/Mac/Linux/Android/Docker ARM64） | iOS Safari PWA 断网可读已下载 EPUB；全平台发版产物自动带 SHA-256 校验 |

---

## 四、关键技术风险与缓解预案（Risk Register）

| 风险项 | 概率 / 影响 | 提前缓解措施 |
|---|---|---|
| **pgvector HNSW 在带 `WHERE book_id` 过滤时召回不足** | 中 / 中 | Postgres 16 + pgvector 0.8+ 开启 `hnsw.iterative_scan = relaxed_order`；低版本回退为先取单书 `passage` 精确余弦（单书通常仅 300–1500 片，内存精确计算 < 2ms！） |
| **Edge TTS 非官方协议限流或变动** | 高 / 中 | `TTSProvider` 设计为多后端可切换，服务端配置自动回退到 OpenAI / 自托管 Kokoro / 客户端本地 Web Speech |
| **PDF 裁白边导致 `TextLayer` 选区错位** | 中 / 高 | 裁剪变换严格统一作用在包裹 `canvas` + `textLayer` 的同一个外层容器坐标系上，不分别算两套偏移 |
| **桌面端移除 `--disable-web-security` 影响内置书源浏览器** | 中 / 高 | 先将内置书源浏览器改为独立同源本地代理路径重写，确认 z-lib / annas-archive 回归通过后再移除该标志 |
| **Android arm64 真机与墨水屏兼容性回归** | 中 / 高 | 遵循 [MOBILE-PLATFORM-NOTES.md](MOBILE-PLATFORM-NOTES.md) 每次发版强制 `gradlew clean assembleRelease`，并保留 WebView 91 模拟器冒烟门禁 |
