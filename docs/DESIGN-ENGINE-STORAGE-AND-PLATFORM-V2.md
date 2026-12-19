# 技术设计方案：本地 SQLite、同步扩展、神经语音 TTS、PDF/漫画与跨端安全演进

> **适用版本**：v0.8 – v2.0
> **上位路线图**：[ROADMAP-V08-V20.md](ROADMAP-V08-V20.md)
> **现状地基**：
> - `apps/client/libraryservice.go`（目前为 `library.json` + `progress.json`）
> - `apps/server/internal/sync/`（HLC 混合逻辑时钟 + 单调游标同步）
> - `apps/server/internal/storage/`（本地 CAS 存储）
> - `apps/client/main.go`（Wails v3 + Go API 中继 + 内部浏览器代理）

---

## 一、桌面端本地存储升级：`library.json` → `modernc.org/sqlite`

### 1.1 为什么现在必须规划迁移？
当前 [libraryservice.go](file:///c:/Users/HOTPOTFISH/Desktop/AllCode/HPF-Reader/apps/client/libraryservice.go#L55) 每次导入/删除都要整份重写 `library.json`，`SaveProgress` 每次都要整份读写 `progress.json`：
- 藏书达到 1,000–10,000 本时，JSON 全量序列化会有明显卡顿，且进程异常退出有文件截断风险；
- 无法支持本地毫秒级多条件筛选（合集 + 标签 + 进度 + 全文检索）与跨书笔记/统计持久化。

### 1.2 选型与零停机自动迁移设计
- **驱动选型**：`modernc.org/sqlite`（纯 Go，**零 CGO**，完全兼容现有 Windows / macOS / Linux / Android 交叉编译链路）。
- **连接配置**：开启 `PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000;`。
- **核心本地表结构（`<dataDir>/library.db`）**：
  - `books(id PRIMARY KEY, title, author, format, content_hash UNIQUE, size_bytes, cover_path, added_at, last_opened_at, metadata_json)`
  - `books_fts`（FTS5 虚表，索引 `title` / `author` / `tags` / `collections`，支持前缀与中文分词检索）
  - `reading_progress(book_id PRIMARY KEY, locator_json, progression REAL, updated_at)`
  - `reading_stats_daily(day TEXT, book_id TEXT, seconds INTEGER, PRIMARY KEY(day, book_id))`
  - `local_annotations(id PRIMARY KEY, book_id, type, text, note, cfi, chapter_title, progression, created_at, updated_at, deleted_at)`
  - `sync_outbox(op_id PRIMARY KEY, entity, entity_id, payload_json, hlc, created_at)`
- **无痛迁移路径**：
  1. 启动检测到 `library.db` 不存在且存在旧 `library.json` / `progress.json` 时，在事务内一次性导入；
  2. 迁移成功后将旧文件重命名为 `library.json.migrated.bak`（保留备份，绝不直接删除），确保随时可回滚。

---

## 二、HLC 同步引擎扩展：让统计、合集、生词与 RSS 跨端漫游

当前 HLC 同步引擎（`internal/sync`）已稳定同步 `progress` 与 `annotation`。后续新增同步实体时，需遵守两条架构铁律：

1. **前向兼容（Unknown Entity Safe-Ignore）**：旧版客户端收到未知 `entity` 类型时，必须跳过而非中断 `pull` 游标推进。
2. **按业务语义选合并策略（不是所有实体都用 LWW！）**：

| 新增同步实体 | 合并策略 | 原因与细节 |
|---|---|---|
| `book_meta`（自定义书名/作者/评分/合集/标签） | 字段级 LWW（按 HLC） | 与现有 `annotation` 一致 |
| `reading_stats_daily`（每日每书阅读时长） | **G-Counter CRDT（按 `(device_id, day, book_id)` 分桶取 `MAX` 后跨设备求和）** | ⚠️ **关键防坑**：如果用户白天在手机读 20 分钟、晚上在电脑读 30 分钟，用 LWW 会互相覆盖变成 30 分钟；按 `device_id` 分桶取 `MAX` 后汇总，离线同步永远精确得到 50 分钟且幂等！ |
| `review_card`（FSRS 复习卡） | 按 `reps` 最大者优先，同 `reps` 按 HLC LWW | 防止离线复习记录被旧设备回滚 |
| `rss_subscription`（RSS 订阅列表） | 集合级 tombstone + HLC LWW | 保证在电脑加的源、手机立刻能看到 |

---

## 三、神经语音 TTS 与防剧透「章节播客对谈」

### 3.1 服务端 `TTSProvider` 抽象与章节缓存
当前前端使用浏览器 `Web Speech API`，音色机械且跨平台不一致。升级架构如下：

```mermaid
flowchart LR
    UI["前端 TtsPlayer.vue<br/>(倍速 / 睡眠定时 / MediaSession 锁屏播控)"] --> API["POST /v1/tts/synthesize<br/>{ bookId, chapterIdx, text, voice, rate }"]
    API --> Cache{"storage.Store 音频缓存<br/>key = sha256(provider+voice+rate+text)"}
    Cache -- "命中" --> Stream["200 audio/mpeg + 句级时间轴 JSON"]
    Cache -- "未命中" --> Prov["TTSProvider 适配器"]
    Prov --> P1["Edge TTS（免费神经语音，默认）"]
    Prov --> P2["OpenAI / Azure TTS"]
    Prov --> P3["自托管 Kokoro / CosyVoice / Fish Speech"]
    P1 & P2 & P3 --> Save["写入缓存 + 返回音频流"]
```

- **句子同步高亮与自动翻页**：按段落/句子切分请求，前端预取下一段音频（1 段缓冲，零停顿衔接），播放到哪一句就在 `foliate-js` 渲染层高亮哪一句，并支持睡眠定时（15/30/60 分钟或“本章结束停止”）。
- **离线预缓存**：桌面/移动端支持一键“缓存接下来 5 章音频”，坐飞机/地铁无网也能听高质量有声书。

### 3.2 防剧透「章节播客对谈（Audio Recap）」
- 复用已有 `internal/rag` 的 `Gate(maxProgress)` 取出最近 3~5 章摘要；
- 由 LLM 生成一段 3~5 分钟的**双人对话脚本**（Host A 提问引导 + Host B 拆解人物动机与伏笔，严禁提及 `maxProgress` 之后内容）；
- 交由 `TTSProvider` 用两种不同声线交替合成为单条 MP3（`POST /v1/books/{id}/audio-recap`），通勤/散步时即可听书复盘。

---

## 四、PDF 学术精读与漫画（CBZ）专项引擎

### 4.1 数字 PDF 文本层接入 AI 全家桶
当前 `format.ts` 将 PDF 排除在后台 AI 之外。针对**带文字层的数字 PDF**（论文、技术手册、教材）：
1. 在服务端 `apps/server/internal/booktext/pdf.go` 接入纯 Go PDF 文本层抽取（如 `ledongthuc/pdf` 或轻量内容流解析器），按页抽取文本并计算 `progress_start / progress_end`；
2. 若整本抽取有效字符数 < 200（判定为纯扫描图片型 PDF），诚实标记 `scanned_pdf` 并提示用户（未来可对接可选 OCR Worker）；
3. 通过后自动进入 `book_passage` 与 `book_entity` 管线，**论文立刻拥有防剧透问书、术语表、整书翻译与前情提要**！

### 4.2 PDF 智能裁白边（Auto-Crop Whitespace）
学术 PDF 往往有 30% 以上宽白边，在平板/笔记本分屏下字极小：
- 在 `vendor/foliate-js/pdf.js` 渲染层增加可选 `autoCrop` 模式：
  1. 首次渲染离屏缩略图（如 0.25x 比例的 Canvas，耗时 < 3ms）；
  2. 扫描四边像素亮度分布，找到非空白内容包围盒 `(minX, minY, maxX, maxY)`，保留 3% 安全呼吸边距；
  3. 对主 Canvas 视口应用裁剪缩放，并同步偏移 `TextLayer` 的 CSS transform，保证**裁白边后划词选区依然 100% 精准对齐**！

### 4.3 漫画（CBZ/CBR）深度适配
- **日漫 RTL 模式**：右向左翻页 + 方向键自动镜像；
- **封面单页偏移校正（Cover Offset）**：双页模式下开关“首页单页”，避免跨页大图被劈成两半；
- **条漫/韩漫模式（Webtoon Strip）**：连续纵向 0 间距无缝拼接渲染，配滚轮平滑滚动。

---

## 五、稍后阅读 2.0：浏览器扩展 + 每日早报 + Scoped PAT

### 5.1 浏览器剪藏扩展（Chrome / Edge / Firefox）
服务端 `POST /v1/clip/url` 无法抓取需要登录态的页面（付费 Substack、知乎专栏、微信公众号、内网文档）。
- **解法**：新增 `POST /v1/clip/html`（接收 `{ url, title, author, html }`），由轻量浏览器扩展直接从当前标签页提取已渲染 DOM（含内联图片 base64 或外链），携带 **Scoped PAT（个人访问令牌）** 一键推送到用户的自托管服务器，服务端清洗打包 EPUB 入库。

### 5.2 服务端 RSS 定时巡检与「每日早报 EPUB」
- 新增 `rss_feeds` 表持久化订阅源与上次抓取水位线（`last_seen_link` / `last_fetched_at`）；
- `internal/worker` 新增定时调度器（支持用户自定义时间，如每天 `07:00`）：
  - 拉取所有启用了「加入早报」的订阅源过去 24 小时新文章；
  - 复用 `internal/clipper` 抓取正文与配图，合并为一本多章节《每日早报 · YYYY-MM-DD》EPUB 自动入库；
  - 客户端同步后，每天早晨打开书库就能像读报纸一样离线精读昨日订阅精选。

---

## 六、基础设施、跨端体验与安全加固路线图

### 6.1 服务端对象存储（S3 / MinIO / R2）与自动封面缩略图
- `internal/storage` 保持现有 `Store` 接口不变，新增 `s3.go` 驱动（支持 AWS S3 / Cloudflare R2 / 自建 MinIO），通过 `STORAGE_BACKEND=local|s3` 切换。
- **异步封面管线**：上传书籍时后台抽取 EPUB/CBZ/PDF 首页封面，缩放为 320px 宽 WebP 缩略图存至 `covers/<hash>.webp`，提供 `GET /v1/books/{id}/cover`（带强 ETag 缓存），书库加载流量下降 90%。

### 6.2 Web 端真离线 PWA（OPFS + Service Worker）
- 面向 iOS 用户（无需 Mac/Apple 开发者签名也能获得近似原生体验）与 Chromebook：
  - 使用 Vite PWA 生成离线 App Shell；
  - 使用浏览器 **OPFS（Origin Private File System）** 持久化已下载的书籍二进制，突破 `localStorage` 5MB 限制，支持数百 MB 藏书真离线阅读。

### 6.3 安全加固收尾（对照既有安全审计与 ADR-003）
1. **消除 `--disable-web-security` 残留风险**：当前 [main.go](file:///c:/Users/HOTPOTFISH/Desktop/AllCode/HPF-Reader/apps/client/main.go#L191) 仅因内置书源浏览器依赖跨域 iframe 注入而保留该标志。后续将内置书源浏览器改为独立 WebView 窗口或纯 Go 反向代理改写同源路径后，即可**彻底移除 `--disable-web-security`**，把渲染层安全基线拉满。
2. **Scoped PAT（个人访问令牌）体系**：为浏览器剪藏扩展、`hpf-cli` 与 MCP Server 颁发细粒度令牌（支持权限范围如 `clip:write` / `notes:read`、过期时间与单条吊销），避免在第三方插件中存放主会话 Refresh Token。
3. **可选端到端加密（E2EE）笔记保险库**：面向极度重视隐私的自托管/半托管用户，提供由用户口令派生的本地密钥加密 `annotation.note` 字段，服务端仅存密文。

### 6.4 多平台 CI/CD 与质量门禁规划
- **GitHub Actions 矩阵发版**：
  - `windows-latest`：构建 `hpfreader.exe` + NSIS/WiX 安装包
  - `macos-latest`：构建 Universal `.dmg`（Apple Silicon + Intel）
  - `ubuntu-latest`：构建 `.AppImage` + `.deb`
  - `android`：遵循 [MOBILE-PLATFORM-NOTES.md](MOBILE-PLATFORM-NOTES.md) 执行 `gradlew clean assembleRelease` 输出签名 APK，并接入真机/模拟器 WebView 91 冒烟
  - `docker`：构建多架构镜像（`linux/amd64` + `linux/arm64`，直接支持树莓派与 ARM NAS）
- **性能回归门禁**：保留并扩展前端分页性能基准（100 章大书首开 < 400ms、分屏拖拽重排零卡顿、万本书 SQLite 筛选 < 30ms）。
