# 跨端契约演进蓝图：OpenAPI v2、数据库迁移序列与 HLC 同步协议扩展

> **适用版本**：v0.8 – v1.5
> **权威基线**：`api/openapi.yaml`（现有 27 条路径）与 `apps/server/internal/sync/engine.go`（现有 4 类实体：`progress` / `annotation` / `book` / `book_config`）
> **上位文档**：[ROADMAP-V08-V20.md](ROADMAP-V08-V20.md)

---

## 一、OpenAPI 3.1 新增路由与契约规划

> **契约同步纪律**：任何新增路由上线前必须先补齐 `api/openapi.yaml` 并执行 `corepack pnpm run api:types` 生成 `schema.d.ts`，同时确保 `TestOpenAPIHasNoDuplicateMappingKeys` 与 `TestOpenAPINoDanglingRefs` 门禁通过。

### 1.1 v0.7.x 契约补齐（高优）
当前服务端 `internal/httpapi/clip.go` 已实现但尚未写入 `openapi.yaml` 的 3 条路由，应在 v0.8 首个 PR 补齐契约并纳入 `schema.d.ts`：
- `POST /v1/clip/url`：单篇网页文章剪藏为 EPUB
- `POST /v1/clip/rss/preview`：RSS 2.0 / Atom 订阅源预览
- `POST /v1/clip/rss/digest`：多篇文章 / 订阅源合集打包 EPUB

### 1.2 v0.8 – v1.5 规划路由总表

| 版本 | Method & Path | 鉴权 | 核心请求 / 响应契约 | 用途 |
|---|---|---|---|---|
| **v0.8** | `GET /v1/books/{bookId}/cover` | Bearer | Query `w=320`；响应 `image/webp` + `ETag` + `Cache-Control: private, max-age=86400` | 书库缩略图，避免下载整本 EPUB |
| **v0.8** | `GET /v1/export/archive` | Bearer | 响应 `application/zip` 流（`metadata.json` + `notes/*.md` + `stats.json`） | 一键数据可移植导出（零锁定） |
| **v0.9** | `POST /v1/books/{bookId}/character-graph/corrections` | Bearer | `{ op: "merge_entity" \| "rename_entity" \| "hide_relation" \| "upsert_relation", payload }` | 人物图谱人工纠偏日志落盘 |
| **v0.9** | `POST /v1/books/{bookId}/entities/{entityId}/dossier` | Bearer | `{ maxProgress: number, lang?: string }` → SSE 流式防剧透人物小传 | 节点侧卡防剧透角色档案 |
| **v0.9** | `GET/POST /v1/series` & `PUT /v1/series/{seriesId}/books` | Bearer | `{ name, bookIds: string[] }` | 跨书「系列宇宙」编排 |
| **v0.9** | `POST /v1/series/{seriesId}/ask` | Bearer | `{ question, activeBookId, activeProgress }` → SSE 流式跨卷防剧透问书 | 三部曲/长篇系列防剧透联查 |
| **v1.0** | `POST /v1/clip/html` | Bearer / PAT(`clip:write`) | `{ url, title?, author?, html }` → `ClipBookResponse` | 浏览器扩展直传登录态渲染 DOM |
| **v1.0** | `GET/POST/DELETE /v1/rss/feeds` | Bearer | `{ id, url, title, includeInDigest, lastFetchedAt }` | 服务端持久化 RSS 与每日早报 |
| **v1.0** | `POST /v1/tts/synthesize` | Bearer | `{ bookId, chapterIdx, text, voice?, rate? }` → `audio/mpeg` + `X-TTS-Cached: 1\|0` | 神经语音章节/段落合成与缓存 |
| **v1.0** | `POST /v1/books/{bookId}/audio-recap` | Bearer | `{ maxProgress, voiceA?, voiceB? }` → 异步 JobID / `audio/mpeg` | 防剧透双人播客对谈 |
| **v1.5** | `GET/POST/DELETE /v1/tokens` | Bearer | `{ name, scopes: ("read:library"\|"read:notes"\|"write:clip")[], expiresAt? }` | Scoped PAT 管理（扩展 / CLI / MCP） |
| **v1.5** | `POST /mcp` | PAT | Model Context Protocol Streamable HTTP 端点 | 外部 AI Agent 接入个人阅读知识库 |

---

## 二、PostgreSQL 数据库迁移规划序列（`00011` → `00016`）

严格延续现有 `apps/server/internal/db/migrations/` 编号与 RLS（行级多租户隔离）规范：

| 迁移文件 | 核心表与索引 | 回滚与兼容策略 |
|---|---|---|
| `00011_passage_embeddings.sql` | `book_passage_embedding(book_id, passage_idx, model, dims, embedding vector(1536))` + HNSW 索引 | 探测 `pg_extension WHERE extname='vector'`，无扩展静默跳过，零破坏 |
| `00012_covers_and_series.sql` | `books` 增加 `cover_key TEXT`；新增 `book_series` 与 `book_series_items` | 纯增列 + 增表，向后兼容 |
| `00013_sync_v2_entities.sql` | `reading_stats_daily(user_id, device_id, day, book_id, seconds, hlc)`、`review_cards(...)`、`book_collections(...)` | 与现有 `change_log` 表完全兼容（复用 `entity` 文本列） |
| `00014_rss_and_digest.sql` | `rss_feeds(id, user_id, url, title, include_in_digest, digest_hour, last_seen_link)`、`rss_digest_runs(...)` | 独立业务表 |
| `00015_scoped_tokens.sql` | `personal_access_tokens(id, user_id, name, token_hash UNIQUE, scopes TEXT[], last_used_at, expires_at, revoked_at)` | 数据库只存 SHA-256 哈希，明文仅创建时展示一次 |
| `00016_shared_shelves.sql`（v2.0） | `shared_shelves`、`shared_shelf_members`、`shared_shelf_books`、`shared_annotations` | 严格遵循 `progress_gate <= reader_progress` 视图隔离 |

---

## 三、HLC 同步协议 v2 扩展与双向兼容矩阵

### 3.1 新增同步实体 Payload 规范

#### A. `entity: "reading_stats_daily"`（防覆盖 G-Counter CRDT）
- **`entityId` 格式**：确定性复合键 `${deviceId}:${YYYY-MM-DD}:${bookId}`（或 UUIDv5）。
- **Payload**：
  ```json
  {
    "day": "2026-12-14",
    "bookId": "550e8400-e29b-41d4-a716-446655440000",
    "deviceId": "dev-win-01",
    "seconds": 1860
  }
  ```
- **服务端合并规则**：同一 `(user_id, device_id, day, book_id)` 永远取 `seconds = MAX(old.seconds, new.seconds)`；客户端渲染今日/本周热力图时，对同一天所有 `deviceId` 的桶求和。
- **不变量**：离线 3 天在手机、电纸书、电脑三端交替阅读后同时上线同步，最终阅读时长 **100% 精确相加、零丢秒、零重复计数**。

#### B. `entity: "review_card"`（FSRS 复习卡）
- **Payload**：
  ```json
  {
    "bookId": "uuid-or-null",
    "front": "serendipity",
    "back": "机缘巧合；意外发现珍奇事物的天赋",
    "contextQuote": "It was pure serendipity that we found the manuscript.",
    "cfi": "epubcfi(/6/14!/4/2/1:0)",
    "state": 2,
    "stability": 4.82,
    "difficulty": 5.1,
    "reps": 3,
    "lapses": 0,
    "dueAt": "2026-12-19T00:00:00Z"
  }
  ```
- **服务端合并规则**：`new.reps > old.reps` 直接胜出；`new.reps == old.reps` 时按标准 HLC LWW 裁决。

#### C. `entity: "book_meta"`（书架合集 / 标签 / 评分 / 书名覆盖）
- **Payload**：与现有前端 [bookMetaStore.ts](file:///c:/Users/HOTPOTFISH/Desktop/AllCode/HPF-Reader/apps/client/frontend/src/features/library/stores/bookMetaStore.ts) 的 `BookOrgMeta` 结构 1:1 对齐，按字段级 HLC LWW 合并。

### 3.2 版本混跑兼容矩阵（零强制升级停机）

| 组合场景 | 行为约定 | 验证方式 |
|---|---|---|
| **旧客户端 + 新服务端** | 新服务端 `pull` 可能下发 `reading_stats_daily` / `review_card`；旧客户端 `applySnapshot` 对未知 `entity` 静默跳过并正常推进 `cursor` | 单元测试锁定 `unknown entity -> ignore & advance cursor` |
| **新客户端 + 旧服务端** | 新客户端 `push` 新实体时，旧服务端若返回 `400 invalid_entity`，客户端将该实体降级为本地持久化，**绝不阻塞** `progress` / `annotation` 的正常同步队列 | 独立队列隔离或按单条 `outcome` 降级 |
| **多端时钟漂移** | 延续现有 HLC 物理时钟 + 逻辑计数器 + 最大漂移钳制，确保即使某台电纸书系统时间慢 5 分钟也不丢更新 | 复用 `internal/sync/hlc_test.go` |
