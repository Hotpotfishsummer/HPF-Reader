# 技术设计方案：防剧透 AI 2.0、互动图谱、FSRS 复习与 MCP 生态

> **适用版本**：v0.9 – v1.5
> **上位路线图**：[ROADMAP-V08-V20.md](ROADMAP-V08-V20.md)
> **现状地基**：
> - `00003_pgvector.sql`（已预留 `vector` 扩展探测）
> - `00008_character_graph.sql` / `00009_character_graph_progress.sql`（实体 / 提及 / 关系表）
> - `00010_book_passage.sql` + `apps/server/internal/rag/rag.go`（`Gate(maxProgress)` + 零依赖 BM25）
> - `apps/server/internal/corrections/`（可重放修正日志）

---

## 一、防剧透 Hybrid RAG（BM25 + pgvector RRF 混合检索）

### 1.1 为什么现有纯 BM25 需要升级？
现有 `internal/rag/rag.go` 使用“CJK 二元组 + 拉丁词”的内存 BM25，优点是零依赖、在普通 `postgres:16` 即可运行；但面对以下两类真实阅读提问时召回率会下降：
- **跨语境同义描述**：例如书里写“他把信投进了壁炉”，读者问“主角是怎么销毁证据的？”（字面无重叠）。
- **外文原著中文提问**：读英文原著时用中文问“主角为什么拒绝那份工作？”，BM25 跨语言召回接近 0。

### 1.2 核心不变量：零剧透闸门（Zero-Spoiler Invariant）
无论底层是否启用向量检索，必须满足一条数学级约束：

$$\forall p \in \text{ContextSentToLLM},\quad p.\text{progress\_start} \le \text{maxProgress}$$

且对跨过 `maxProgress` 的边界片段，必须继续经过 `rag.Gate()` 按 rune 比例截断。**绝不允许**将未读片段送入重排模型（Reranker）或 LLM，更不允许在 SQL 过滤前泄漏给前端引用卡片。

### 1.3 数据库增量迁移（`00011_passage_embeddings.sql`）
沿用 `00003_pgvector.sql` 的“有扩展则建表，无扩展则静默跳过”防御策略，确保普通 Postgres 部署零破坏：

```sql
-- 00011_passage_embeddings.sql (概念设计)
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
        CREATE TABLE IF NOT EXISTS book_passage_embedding (
            book_id      UUID NOT NULL REFERENCES books(id) ON DELETE CASCADE,
            passage_idx  INTEGER NOT NULL,
            model        TEXT NOT NULL,
            dims         INTEGER NOT NULL,
            embedding    vector(1536) NOT NULL,
            created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
            PRIMARY KEY (book_id, passage_idx, model),
            FOREIGN KEY (book_id, passage_idx)
                REFERENCES book_passage(book_id, passage_idx) ON DELETE CASCADE
        );
        -- 使用 HNSW 索引加速余弦相似度检索；book_id 过滤配合 iterative scan 或局部召回
        CREATE INDEX IF NOT EXISTS book_passage_embedding_hnsw_idx
            ON book_passage_embedding USING hnsw (embedding vector_cosine_ops);
    END IF;
END $$;
```

> **工程细节**：不同 Embedding 模型维度不同（如 `text-embedding-3-small` 1536 维、`bge-m3` 1024 维、`nomic-embed-text` 768 维）。服务端配置 `EMBEDDING_DIMS` 与 `EMBEDDING_MODEL`，当维度不足 1536 时可在应用层做标准维度匹配或采用 `halfvec`/动态维度建表策略；换模型时利用主键 `(book_id, passage_idx, model)` 实现平滑重建不丢旧索引。

### 1.4 混合召回与 RRF 融合算法
```mermaid
flowchart LR
    Q["用户提问 + maxProgress"] --> G["防剧透 SQL 闸门<br/>WHERE book_id=$1 AND progress_start <= $2"]
    G --> B["路 1：内存 BM25<br/>(Top 20)"]
    Q --> E["Query Embedding<br/>(超时 2.5s 自动降级纯 BM25)"]
    E --> V["路 2：pgvector 余弦检索<br/>JOIN book_passage WHERE progress_start <= $2<br/>(Top 20)"]
    B --> RRF["RRF 倒数排名融合<br/>score = 1/(60+r_bm25) + 1/(60+r_vec)"]
    V --> RRF
    RRF --> Gate["rag.Gate() 边界截断<br/>+ 相邻段落上下文扩展 (±1 passage)"]
    Gate --> LLM["流式 SSE 回答 + 可点击原文引用"]
```

- **降级铁律**：Embedding API 超时（>2.5s）、未配置 Key、或 Postgres 未装 `pgvector` 时，无缝退化为现有纯 BM25，用户无感知且永不报错。
- **异步建索引**：复用 `internal/worker/bookindex.go`，在 `book_passage` 写入完成后，批量（每批 64 条）调 Embedding API 异步填充 `book_passage_embedding`，不阻塞问书首用（BM25 立即可用，向量索引就绪后自动升级为 Hybrid）。

---

## 二、互动人物关系图谱 v2 & 跨书「系列宇宙」

### 2.1 四项交互升级设计

| 能力 | 前端交互 | 后端支撑与数据流 |
|---|---|---|
| **1. 章节进度时间轴滑块** | 图谱底部新增进度滑块（范围 `0% ~ 当前已读进度`，上限硬锁防剧透），支持「播放演化」按钮按 5% 步进播放阵营与关系生长动画 | 复用现有 `GET /v1/books/{id}/character-graph?maxProgress=X`；前端预取 10 个关键帧或按 150ms 防抖拉取，力导向布局保留节点坐标锚定（避免每拖一下整张图乱飞） |
| **2. 点击节点/边回跳原文** | 点击人物节点弹出侧卡，展示「首次登场」与「关键提及（最多 5 条）」；点击关系边展示「关系确立原文句」；点击任意条直接跳回阅读器对应进度 | 服务端 `book_mention` 与 `book_relation` 已有 `book_progress` 与 `evidence_quote`；前端通过 `jumpTo({ fraction })` 或跨窗口 `BroadcastChannel` / Wails Event 通知主阅读窗口跳转 |
| **3. 人工纠偏闭环** | 在节点菜单提供「合并重复人物」「重命名规范名」「修改/隐藏错误关系边」 | 复用已有 `internal/corrections/`！新增 `POST /v1/books/{id}/character-graph/corrections` 写入 `merge_entity` / `rename_entity` / `hide_relation` / `upsert_relation` 日志，查询图谱时确定性重放（重跑 AI 抽取也不会丢失用户手工修正！） |
| **4. 防剧透人物小传卡** | 节点侧卡点击「生成截至目前的档案」，3 秒流式输出：身份背景、性格特征、关键经历、与其他角色关系（100% 限于 `maxProgress` 之前） | 新增 `POST /v1/books/{id}/entities/{entityId}/dossier`：只检索该人物在 `progress <= maxProgress` 的 `book_mention` 周边片段，交给 LLM 生成结构化档案并按 `(book_id, entity_id, floor(maxProgress*20))` 缓存 |

### 2.2 跨书「系列宇宙（Series Universe）」防剧透联查
长篇系列（如《三体 I/II/III》《冰与火之歌》《魔戒》）最大痛点：读第 2 部时忘了第 1 部的人物和伏笔，单书图谱与单书问书都“记不得前作”。

- **数据模型**：
  - `book_series(id, user_id, name, created_at)`
  - `book_series_items(series_id, book_id, volume_order)`
- **系列防剧透边界计算**：
  - 用户正在读系列第 $k$ 卷，进度为 $p_k$：
    - 第 $1 \dots k-1$ 卷：允许的 `maxProgress = 1.0`（或取该卷用户实际历史最远进度 `furthest_progression`）；
    - 第 $k$ 卷：允许的 `maxProgress = p_k`；
    - 第 $k+1 \dots N$ 卷：**完全禁止检索（`maxProgress = 0`）**。
- **跨卷实体对齐**：用现有 `internal/normalize`（繁简 + 拼音 + 编辑距离）自动将同系列各卷的同名人物做联邦视图合并，图谱上用微弱的卷号徽章标注登场卷次。

---

## 三、划词语境深度剖析 & 学术精读助手

在现有 [TranslateBubble.vue](file:///c:/Users/HOTPOTFISH/Desktop/AllCode/HPF-Reader/apps/client/frontend/src/features/ai/components/TranslateBubble.vue) 中，把“单按钮翻译”升级为轻量 4 模式 Tab（不增加弹窗体积）：

1. **翻译（Translate）**：现有能力，保留流式输出与术语表注入。
2. **语境释义（Context）**：携带选区前后各 200 字上下文，解释该词/句在当前语境下的**典故、反讽、隐喻或学科术语含义**。
3. **句法拆解（Syntax）**：面向外语精读（英/日/德/法），输出主谓宾主干、从句层级、固定搭配与核心生词表，生词旁带一键「加入复习卡」按钮。
4. **白话解释（Explain / Formula）**：面向技术书与论文，将晦涩段落或 LaTeX/公式用通俗类比讲清。

> **接口复用**：只需在 `POST /v1/ai/translate` 增加可选字段 `mode: "translate" | "context" | "syntax" | "explain"`（默认 `"translate"` 保持 100% 向后兼容），后端按 `mode` 路由不同 System Prompt 即可。

---

## 四、内置 FSRS 间隔重复复习（Spaced Repetition）

### 4.1 为什么内置复习卡而不只导出 Anki？
导出 Anki CSV 适合重度 Anki 用户，但大多数读者嫌切换工具麻烦，导致划过的生词和金句永远沉睡。在「笔记中心」内增加一个轻量的**每日复习（Review）**标签页，形成“划词 → 收藏 → 每日 3 分钟复习 → 一键跳回原书语境”的闭环。

### 4.2 FSRS 数据模型（`00012_vocab_and_stats.sql`）
```sql
CREATE TABLE IF NOT EXISTS review_cards (
    id              UUID PRIMARY KEY,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    book_id         UUID REFERENCES books(id) ON DELETE SET NULL,
    annotation_id   UUID REFERENCES annotations(id) ON DELETE SET NULL,
    front           TEXT NOT NULL,          -- 生词 / 核心概念 / 挖空句子
    back            TEXT NOT NULL,          -- 释义 / 语境解释 / 个人笔记
    context_quote   TEXT NOT NULL DEFAULT '',-- 原书上下文句子
    cfi             TEXT NOT NULL DEFAULT '',
    -- FSRS-4.5 核心调度状态
    state           SMALLINT NOT NULL DEFAULT 0, -- 0:New 1:Learning 2:Review 3:Relearning
    stability       REAL NOT NULL DEFAULT 0,
    difficulty      REAL NOT NULL DEFAULT 5.0,
    reps            INTEGER NOT NULL DEFAULT 0,
    lapses          INTEGER NOT NULL DEFAULT 0,
    due_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_review_at  TIMESTAMPTZ,
    hlc             TEXT NOT NULL DEFAULT '',
    deleted_at      TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS review_cards_due_idx ON review_cards(user_id, due_at) WHERE deleted_at IS NULL;
```

- **算法实现**：FSRS 核心调度函数纯 TypeScript / Go 仅 ~120 行无外部依赖，客户端离线即可完成「Again / Hard / Good / Easy」四档评分与下次到期日计算，再经 HLC outbox 同步到服务端。

---

## 五、HPF-Reader MCP Server（面向 AI Agent 的个人阅读记忆）

随着 Claude Desktop、Cursor、Antigravity 等 Agent 工具普及，用户越来越希望在写代码、写文章、做研究时，让 AI **直接引用自己读过的书和亲手划过的笔记**。

### 5.1 架构与安全边界
- **形态**：在 Go 仓库内新增轻量命令 `cmd/hpf-mcp`（或复用 `api.exe mcp` 子命令），支持：
  - **本地 `stdio` 模式**：直连本地桌面书库 SQLite + 可选远端 API；
  - **远程 Streamable HTTP 模式**：部署在自托管服务端 `/mcp`，使用**受限作用域个人访问令牌（Scoped PAT）**鉴权（例如仅授予 `read:library`、`read:notes`、`write:clip`，绝不暴露账号密码或删除权限）。
- **暴露的核心 MCP Tools**：

| Tool 名称 | 入参 | 能力与安全约束 |
|---|---|---|
| `search_library` | `query`, `limit` | 检索用户书库（书名、作者、阅读进度、标签合集） |
| `search_notes` | `query`, `bookId?`, `type?` | 跨书全文检索用户所有划线、批注与书签 |
| `ask_book_spoiler_free` | `bookId`, `question`, `respectProgress=true` | 复用防剧透 RAG 检索已读片段（默认强制遵守用户当前阅读进度，绝不剧透！） |
| `get_character_graph` | `bookId`, `maxProgress?` | 获取指定书籍截至当前进度的人物关系子图 |
| `clip_url_to_library` | `url`, `title?` | 让外部 Agent 在帮用户调研资料时，一键把长文剪藏为 EPUB 推送到用户的 HPF-Reader 书库 |

### 5.2 典型杀手级场景
- 用户在写技术方案时问 AI：“我之前在《Designing Data-Intensive Applications》里划过关于分布式时钟的笔记，帮我找出来并对照我当前的设计。” → Agent 调用 `search_notes` 秒出精准原文与个人批注。
- 用户在调研论文/长博客时对 Agent 说：“把这三篇最值得精读的综述推到我的阅读器里，晚上在平板上看。” → Agent 调用 `clip_url_to_library` 自动打包 EPUB 入库并同步到所有设备。
