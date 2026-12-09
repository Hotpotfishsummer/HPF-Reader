package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/ai"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/booktext"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/storage"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// entityNormalizeOptions 是 entity_normalize 任务的 options 结构。
//
// 字段刻意比 book_translate 少：实体抽取只读原文，不涉及目标语言与术语表。
// Model 保留是因为抽取质量与模型强相关，换模型必须触发重跑（参与 input_hash）。
type entityNormalizeOptions struct {
	Model string `json:"model,omitempty"`
}

// entityPromptVersion 是实体抽取 prompt 的版本号。
//
// 与 translate 的 promptVersion 同一理由：prompt 措辞或输出 schema 变了，
// 旧的抽取结果就不能复用（schema 不同，解析逻辑也不同）。
// 改动 buildEntityExtractPrompt 或 mentionExtraction 的字段时必须递增。
const entityPromptVersion = "entity-extract-v2"

// entityWindowMaxTokens 是超长章在 extractChapterMentions 内部分窗的 token 上限。
// 当单章超过 entityLongChapterThresholdTokens 时，按段落窗口切分并保留全局 para_index，
// 避免单次请求超出模型上下文或输出预算。
const (
	entityLongChapterThresholdTokens = 4500
	entityWindowMaxTokens            = 3000
	entityWindowConcurrency          = 4
	entityEmptyChapterMinRunes       = 300
)

// maxExtractAttempts 是单章最大抽取尝试次数。
//
// 与翻译块的 maxChunkAttempts 同一语义：重试也花钱，
// 超过上限就判定整任务失败，而不是无限重试。
const maxExtractAttempts = 3

// mentionExtraction 是 LLM 单章抽取的输出 schema。
//
// 为什么只要求 surface + para_index 两个字段：
// 让 LLM 数「段落内的字符偏移」极不可靠（它会数错 rune、会把半角全角算混），
// 而段落号只需数「第几段」，准确率高一个量级。
// 坐标（char_start/char_end）由服务端用 surface 在段落文本里**确定性回填**——
// 字符串查找比 LLM 数数可靠得多，而且免费。
type mentionExtraction struct {
	Mentions []struct {
		Surface   string `json:"surface"`
		ParaIndex int    `json:"para_index"`
	} `json:"mentions"`
}

// chapterMentions 是一章解析后的结构化结果（落库前的内存形态）。
type chapterMentions struct {
	mentions []store.Mention
}

// runEntityNormalize 真正执行实体抽取：LLM 按章抽取 → 确定性聚类 → 重放用户修正 → mention 落库。
//
// 执行模型（与 runBookTranslate 同构，断点续跑的全部秘密都复用同一套结构）：
//  1. 从 EPUB 抽出章节 → **每章一个块**（不按 token 切块，理由见下）→ 幂等写入块表；
//  2. 循环取「第一个未完成的块」，对它调 LLM 抽取 mention（JSON 输出），落库；
//  3. 进程被杀 → 下次启动同样的循环跳过已 done 的块，从断点继续；
//  4. 每块前检查配额，超限就暂停（paused）并保留全部已完成块；
//  5. 全部块完成后，统一做确定性聚类 + 重放用户修正 + mention 整体落库。
//
// 为什么按章一块而不是按 6000 token 切块：
// 实体抽取需要「看到整章」才能判断「达西」和「达西先生」是不是同一人——
// 切断上下文会让 LLM 漏掉跨段的共指，抽取质量直接崩坏。
// 而一章通常远小于 6000 token（小说章节 2k~8k 字），按章切既保证语义完整，
// 块数又比翻译少一个量级，成本可控。超长章（罕见）由 maxExtractAttempts 兜底失败，
// 不会无限烧钱。
func (w *Worker) runEntityNormalize(ctx context.Context, job store.AIJob) (normalizeResult, error) {
	log := w.deps.Logger.With("job_id", job.ID, "kind", job.Kind)
	if job.BookID == nil {
		return normalizeResult{}, fmt.Errorf("entity_normalize requires bookId")
	}
	var opts entityNormalizeOptions
	if len(job.Options) > 0 {
		if err := json.Unmarshal(job.Options, &opts); err != nil {
			return normalizeResult{}, fmt.Errorf("bad options: %w", err)
		}
	}

	// ---- 准备块清单（幂等，与 book_translate 同一结构）----
	//
	// 复用 book_translation_chunks 表：它是「任务 × 块」的通用断点续跑结构，
	// 与 kind 无关。entity_normalize 的块语义是「一章」，output_text 存抽取的原始 JSON。
	// 不另建表的理由：断点续跑的状态机（pending/running/done/failed、attempt、
	// input_hash 幂等）是通用问题，再建一张表等于把同一套逻辑写两遍。
	existing, err := w.deps.Store.ListChunks(ctx, job.ID)
	if err != nil {
		return normalizeResult{}, fmt.Errorf("list chunks: %w", err)
	}
	if len(existing) == 0 {
		chunks, chapters, err := w.buildEntityChunks(ctx, job, opts)
		if err != nil {
			return normalizeResult{}, err
		}
		if err := w.deps.Store.EnsureChunks(ctx, chunks); err != nil {
			return normalizeResult{}, fmt.Errorf("ensure chunks: %w", err)
		}
		existing, err = w.deps.Store.ListChunks(ctx, job.ID)
		if err != nil {
			return normalizeResult{}, fmt.Errorf("reload chunks: %w", err)
		}
		log.Info("entity chunk plan created", "total_chunks", len(existing), "chapters", len(chapters))
	} else {
		done := 0
		for _, c := range existing {
			if c.Status == "done" || c.Status == "skipped" {
				done++
			}
		}
		log.Info("resuming entity job from checkpoint", "total_chunks", len(existing), "already_done", done)
	}

	// 崩溃恢复：把残留的 running 块重置（与翻译同一理由）。
	if n, err := w.deps.Store.ResetStaleRunningChunks(ctx, job.ID, 5*time.Minute); err != nil {
		log.Warn("reset stale chunks failed", "error", err)
	} else if n > 0 {
		log.Info("reset stale running chunks", "count", n)
	}

	res := normalizeResult{Status: "ok", TotalChunks: len(existing)}

	// ---- 逐块抽取 ----
	for {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		// 取消语义：每块前检查任务状态，取消后不再烧钱。
		cur, err := w.deps.Store.GetAIJob(ctx, job.UserID, job.ID)
		if err != nil {
			return res, fmt.Errorf("recheck job: %w", err)
		}
		if cur.Status == "canceled" {
			log.Info("job canceled by user; stopping before next chunk")
			return res, errJobCanceled
		}

		chunk, err := w.deps.Store.NextPendingChunk(ctx, job.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				break
			}
			return res, fmt.Errorf("next chunk: %w", err)
		}

		// ---- 配额闸门：每块前预扣（与 book_translate 同一结构）----
		if err := w.checkGlobalBudget(ctx); err != nil {
			var qe *store.ErrQuotaExceeded
			if errors.As(err, &qe) {
				log.Info("site-wide AI call budget exhausted; pausing job (resumable)",
					"used", qe.Used, "limit", qe.Limit, "chunk", chunk.ChunkIndex)
				res.Status = "partial"
				res.DoneChunks = w.countDone(ctx, job.ID)
				return res, errJobPaused
			}
			return res, fmt.Errorf("check global budget: %w", err)
		}
		// 预扣 = 输入估算 + 输出预留。输出是 JSON mention 列表，
		// 通常远小于输入（一章几十个人名 × 几十字节），按输入的 1/4 预留足够。
		reserve := int64(ai.EstimateTokens(chunk.SourceText)) +
			int64(ai.EstimateTokens(chunk.SourceText))/4
		if _, err := w.deps.Store.Reserve(ctx, job.UserID, reserve); err != nil {
			var qe *store.ErrQuotaExceeded
			if errors.As(err, &qe) {
				log.Info("quota exhausted; pausing job (resumable)",
					"dimension", qe.Dimension, "used", qe.Used, "limit", qe.Limit, "chunk", chunk.ChunkIndex)
				res.Status = "partial"
				res.DoneChunks = w.countDone(ctx, job.ID)
				return res, errJobPaused
			}
			return res, fmt.Errorf("reserve quota: %w", err)
		}

		if err := w.deps.Store.MarkChunkRunning(ctx, job.ID, chunk.ChunkIndex); err != nil {
			return res, fmt.Errorf("mark chunk running: %w", err)
		}

		started := time.Now()
		rawJSON, usage, exErr := w.extractChapterMentions(ctx, chunk, opts)
		elapsed := time.Since(started)

		// 无论成功失败都结算并记账（失败也是花钱的）。
		w.settleEntityChunk(ctx, job, chunk, reserve, usage, exErr)

		if exErr != nil {
			log.Warn("chunk entity extract failed", "chunk", chunk.ChunkIndex,
				"error", exErr, "elapsed", elapsed.String())
			chunk.Status = "failed"
			msg := exErr.Error()
			chunk.Error = &msg
			if err := w.deps.Store.FinishChunk(ctx, chunk); err != nil {
				log.Error("record chunk failure", "error", err)
			}
			if chunk.Attempt >= maxExtractAttempts {
				return res, fmt.Errorf("chunk %d failed after %d attempts: %w",
					chunk.ChunkIndex, chunk.Attempt, exErr)
			}
			continue
		}

		// 空章（无段落或纯空白）标 skipped 而不是 done：
		// 与翻译同一语义——skipped 表示「无需处理」，done 表示「已产出」。
		// 区分两者让进度统计与排错更准确（skipped 不产生 output）。
		text := rawJSON
		if strings.TrimSpace(chunk.SourceText) == "" {
			chunk.Status = "skipped"
			chunk.OutputText = nil
		} else {
			chunk.Status = "done"
			chunk.OutputText = &text
		}
		chunk.InputTokens = usage.InputTokens
		chunk.OutputTokens = usage.OutputTokens
		src := usage.Source
		chunk.UsageSource = &src
		chunk.Error = nil
		if err := w.deps.Store.FinishChunk(ctx, chunk); err != nil {
			return res, fmt.Errorf("finish chunk: %w", err)
		}

		// 进度回写：按真实块数算（与翻译同一理由：累加器在崩溃后会归零）。
		done, total := w.progress(ctx, job.ID)
		if total > 0 {
			frac := float64(done) / float64(total)
			if err := w.deps.Store.UpdateAIJobProgress(ctx, job.ID, frac); err != nil {
				log.Warn("update progress failed", "error", err)
			}
		}
		log.Info("entity chunk done", "chunk", chunk.ChunkIndex, "of", total,
			"elapsed", elapsed.String())
	}

	// ---- 全部块完成：聚类 + 重放 + mention 落库 ----
	//
	// 为什么这一步在循环外而不是逐块做：
	// 聚类是**全局**操作——同一人在第 1 章叫「达西」、第 30 章叫「菲茨威廉·达西」，
	// 只有看完全书才能把它们归到一组。逐块聚类会产生大量碎片实体，
	// 后面还要合并，等于把问题复杂化两次。
	res.DoneChunks = w.countDone(ctx, job.ID)
	if err := w.finalizeEntities(ctx, job, &res); err != nil {
		return res, fmt.Errorf("finalize entities: %w", err)
	}

	// ---- 共现计算（零 LLM）：mention 落库后立刻重建共现弱边 ----
	//
	// 为什么放在这里而不是独立任务：
	// 共现边的唯一输入是 book_mention，而 mention 刚在 finalizeEntities 里
	// 整体替换完——此刻算共现，数据一定是最新的；若拆成独立任务，
	// 「mention 变了但共现边没重算」的中间态会让图谱查询读到过期边。
	// 共现计算是纯内存计数（见 cooccur.go），千级 mention 下耗时可忽略，
	// 不值得为它单开一条任务队列。
	//
	// 失败只记日志、不让整个任务失败：实体与 mention 已经落库成功，
	// 因为共现边没算成就把整任务标 failed，会让用户以为「抽取白跑了」。
	// 图谱查询读到「有节点没边」是合法的降级状态（契约允许空 edges）。
	if edgeCount, err := w.runCooccur(ctx, *job.BookID); err != nil {
		log.Error("cooccur computation failed (entities/mentions are intact)", "error", err)
	} else {
		log.Info("cooccur edges rebuilt", "edges", edgeCount)
		res.CooccurEdges = edgeCount
	}

	// ---- LLM 语义关系抽取（二期）：在实体聚类与 mention 落库后抽取真实人物关系 ----
	if semCount, err := w.runRelationExtraction(ctx, job, opts); err != nil {
		log.Error("relation extraction failed (entities/mentions/cooccur are intact)", "error", err)
	} else if semCount > 0 {
		log.Info("semantic relations rebuilt", "edges", semCount)
		res.SemanticEdges = semCount
	}

	log.Info("entity normalize finished",
		"total", res.TotalChunks, "done", res.DoneChunks,
		"entities", res.EntityCount, "replayed_corrections", res.ReplayedCorrections,
		"cooccur_edges", res.CooccurEdges, "semantic_edges", res.SemanticEdges)
	return res, nil
}

// buildEntityChunks 读取书籍文件、抽取章节并生成「每章一个块」的清单。
//
// 返回 chapters 是为了日志展示（块数 == 章节数，但章节数更直观）。
func (w *Worker) buildEntityChunks(ctx context.Context, job store.AIJob,
	opts entityNormalizeOptions) ([]store.TranslationChunk, []booktext.Chapter, error) {
	book, err := w.deps.Store.GetBook(ctx, job.UserID, *job.BookID)
	if err != nil {
		return nil, nil, fmt.Errorf("get book: %w", err)
	}
	if book.StorageKey == nil || *book.StorageKey == "" {
		return nil, nil, fmt.Errorf("book has no uploaded file yet")
	}
	if book.Format != "epub" {
		return nil, nil, fmt.Errorf("%w: format %q (only epub is supported for now)",
			booktext.ErrUnsupportedFormat, book.Format)
	}

	f, _, err := w.deps.Storage.Open(ctx, *book.StorageKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, nil, fmt.Errorf("book file missing from storage: %s", *book.StorageKey)
		}
		return nil, nil, fmt.Errorf("open book file: %w", err)
	}
	defer func() { _ = f.Close() }()

	size, err := w.deps.Storage.Stat(ctx, *book.StorageKey)
	if err != nil {
		return nil, nil, fmt.Errorf("stat book file: %w", err)
	}
	chapters, err := booktext.ExtractEPUB(f, size)
	if err != nil {
		return nil, nil, fmt.Errorf("extract epub: %w", err)
	}
	if len(chapters) == 0 {
		return nil, nil, fmt.Errorf("book yielded no chapters")
	}

	out := make([]store.TranslationChunk, 0, len(chapters))
	for _, ch := range chapters {
		text := ch.Text()
		out = append(out, store.TranslationChunk{
			JobID:        job.ID,
			ChunkIndex:   ch.Index,
			ChapterIndex: ch.Index,
			InputHash:    entityChunkInputHash(ch, opts),
			SourceText:   text,
		})
	}
	return out, chapters, nil
}

// entityChunkInputHash 计算块级幂等键。
//
// 参与 hash 的每一项都会影响抽取结果：
//
//	prompt 版本 + 章节原文 + 模型。
//
// 与翻译的 chunkInputHash 同一理由：任何一项变化都必须产生不同 hash，
// 否则会复用错误的抽取结果；hash 相同就一定能安全复用——这是「不重复计费」的地基。
//
// 刻意**不含**术语表：实体抽取读的是原文，术语表（译名）不影响原文里有哪些人。
// 若将来抽取要利用术语表做 hint，再把它加进 hash。
func entityChunkInputHash(ch booktext.Chapter, opts entityNormalizeOptions) string {
	var b strings.Builder
	b.WriteString(entityPromptVersion)
	b.WriteString("\x00")
	b.WriteString(ch.Text())
	b.WriteString("\x00")
	b.WriteString(opts.Model)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// extractChapterMentions 对单章调 LLM 抽取 mention，返回原始 JSON 与用量。
//
// 优化策略：
//  1. 段落显式编号（[N] ...）：避免 LLM 在长章中数错空行导致坐标回填失败；
//  2. 超长章分窗：若整章超过 entityLongChapterThresholdTokens，按段落窗口切分调用，
//     每个窗口保留全章全局 para_index，最后合并为同一份 mentions JSON；
//  3. JSON 兜底：剥围栏 + 截取首尾 { ... }，容忍模型在 JSON 前后附带说明文字；
//  4. 空章容错：仅当正文字数 > entityEmptyChapterMinRunes 且返回 0 个 mention 时判可重试失败，
//     版权页/目录/题记等短章合法返回 {"mentions":[]}。
func (w *Worker) extractChapterMentions(ctx context.Context, chunk store.TranslationChunk,
	opts entityNormalizeOptions) (string, ai.Usage, error) {
	if w.deps.Translator == nil {
		return "", ai.Usage{}, fmt.Errorf("no translator configured")
	}
	paras := splitParagraphs(chunk.SourceText)
	if len(paras) == 0 {
		return `{"mentions":[]}`, ai.Usage{Source: ai.UsageSourceEstimated}, nil
	}

	windows := buildNumberedWindows(paras, entityLongChapterThresholdTokens, entityWindowMaxTokens)
	type winOut struct {
		mentions mentionExtraction
		usage    ai.Usage
		err      error
	}
	results := make([]winOut, len(windows))
	sem := make(chan struct{}, entityWindowConcurrency)
	var wg sync.WaitGroup
	for idx, winText := range windows {
		wg.Add(1)
		go func(i int, txt string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			raw, usage, err := w.callEntityExtractWindow(ctx, txt, opts)
			if err != nil {
				results[i] = winOut{usage: usage, err: err}
				return
			}
			var probe mentionExtraction
			cleaned := extractJSONObject(stripCodeFence(raw))
			if err := json.Unmarshal([]byte(cleaned), &probe); err != nil {
				results[i] = winOut{usage: usage, err: fmt.Errorf("extraction is not valid JSON (retryable): %w", err)}
				return
			}
			results[i] = winOut{mentions: probe, usage: usage}
		}(idx, winText)
	}
	wg.Wait()

	var totalUsage ai.Usage
	var merged mentionExtraction
	for _, r := range results {
		totalUsage = addUsage(totalUsage, r.usage)
		if r.err != nil {
			return "", totalUsage, r.err
		}
		merged.Mentions = append(merged.Mentions, r.mentions.Mentions...)
	}

	if len(merged.Mentions) == 0 && utf8.RuneCountInString(chunk.SourceText) > entityEmptyChapterMinRunes {
		return "", totalUsage, fmt.Errorf("extraction returned zero mentions for non-empty chapter (retryable)")
	}
	outBytes, err := json.Marshal(merged)
	if err != nil {
		return "", totalUsage, fmt.Errorf("marshal merged mentions: %w", err)
	}
	return string(outBytes), totalUsage, nil
}

func (w *Worker) callEntityExtractWindow(ctx context.Context, numberedText string,
	opts entityNormalizeOptions) (string, ai.Usage, error) {
	req := ai.TranslateRequest{
		Text:                 numberedText,
		Model:                opts.Model,
		SystemPromptOverride: buildEntityExtractPrompt(),
	}
	stream, errs, usageCh, err := w.deps.Translator.TranslateStreamWithUsage(ctx, req)
	if err != nil {
		return "", ai.Usage{Source: ai.UsageSourceEstimated}, err
	}
	var b strings.Builder
	for part := range stream {
		b.WriteString(part)
	}
	streamErr := <-errs
	usage := <-usageCh
	if streamErr != nil && !errors.Is(streamErr, context.Canceled) {
		return "", usage, streamErr
	}
	content := strings.TrimSpace(b.String())
	if content == "" {
		return "", usage, fmt.Errorf("empty extraction content (retryable)")
	}
	return content, usage, nil
}

// buildNumberedWindows 将段落格式化为 [N] 前缀文本；仅当整章超过阈值时拆成多窗，
// 每个窗口都保留全章全局段落号。
func buildNumberedWindows(paras []string, thresholdTokens, windowMaxTokens int) []string {
	var full strings.Builder
	for i, p := range paras {
		fmt.Fprintf(&full, "[%d] %s\n\n", i, p)
	}
	fullText := strings.TrimSpace(full.String())
	if ai.EstimateTokens(fullText) <= thresholdTokens {
		return []string{fullText}
	}
	var windows []string
	var cur strings.Builder
	curTokens := 0
	for i, p := range paras {
		line := fmt.Sprintf("[%d] %s\n\n", i, p)
		lt := ai.EstimateTokens(line)
		if cur.Len() > 0 && curTokens+lt > windowMaxTokens {
			windows = append(windows, strings.TrimSpace(cur.String()))
			cur.Reset()
			curTokens = 0
		}
		cur.WriteString(line)
		curTokens += lt
	}
	if cur.Len() > 0 {
		windows = append(windows, strings.TrimSpace(cur.String()))
	}
	return windows
}

func addUsage(a, b ai.Usage) ai.Usage {
	out := ai.Usage{
		InputTokens:  a.InputTokens + b.InputTokens,
		OutputTokens: a.OutputTokens + b.OutputTokens,
		Source:       b.Source,
	}
	if out.Source == "" {
		out.Source = a.Source
	}
	return out
}

// buildEntityExtractPrompt 构造实体抽取的 system prompt。
//
// 设计要点（为什么这样写而不是「抽所有人名」）：
//  1. **限定人名**：地点/组织/器物/泛称亲属/职业名词不抽。窄范围 = 高准确率。
//  2. **使用 [N] 段落编号**：段落号是服务端回填坐标与 mention 落库的锚点。
//  3. **要求只输出 JSON**：明确写出 schema，并允许无人物章节返回空数组。
//  4. **要求原文原样**：surface 必须是原文里逐字出现的写法，不得归一化/翻译/补全。
func buildEntityExtractPrompt() string {
	var sys strings.Builder
	sys.WriteString("You are an entity extraction engine for an e-book reader. ")
	sys.WriteString("Extract ALL person names (character names, nicknames, titled names) from the user's numbered paragraphs. ")
	sys.WriteString("Output ONLY a JSON object, with no explanations, no markdown fences, no quotes around the whole output.")
	sys.WriteString("\nSchema: {\"mentions\":[{\"surface\":\"<exact name as it appears>\",\"para_index\":<integer from [N] prefix>}]}")
	sys.WriteString("\nRules:")
	sys.WriteString("\n- surface must be the EXACT substring from the text (do not normalize, translate, or complete it).")
	sys.WriteString("\n- para_index is the integer N from the [N] prefix of the paragraph where the name appears.")
	sys.WriteString("\n- Include every mention of every person across different paragraphs.")
	sys.WriteString("\n- Do NOT include places, organizations, objects, pronouns, generic kinship terms alone (e.g. mom, dad, 妈妈, 老爸), or standalone honorifics/roles (e.g. 先生, 小姐, 女侍).")
	sys.WriteString("\n- Do NOT include real-world historical/literary references (e.g. Bach, Bluebeard) unless they are active characters in the story.")
	sys.WriteString("\n- If a name appears multiple times in the same paragraph, output it once per paragraph.")
	sys.WriteString("\n- If the text contains no character names, output {\"mentions\":[]}.")
	return sys.String()
}

// extractJSONObject 截取首尾大括号区间，容忍模型在 JSON 前后输出简短说明文字。
func extractJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// stripCodeFence 去掉 LLM 输出可能裹的 ```json ... ``` 围栏。
//
// 尽管 prompt 明确说「no markdown fences」，仍有模型会习惯性裹围栏。
// 剥掉它再解析，比「严格要求不带围栏」的 prompt 技巧更可靠——
// prompt 是请求，代码是断言。
func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	// 去掉首行围栏（```json 或 ```），与末行围栏。
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "```") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "```"))
	}
	return s
}

// parseChapterMentions 把一章的 LLM 输出解析成结构化 mention，并做语义校验。
//
// 语义校验（为什么必须做）：
// LLM 会幻觉——抽出一个原文里根本不存在的人名，或给错段落号。
// 若不过滤，这些假 mention 会落库并参与聚类，污染整个实体表。
// 校验规则：surface 必须能在对应段落里**逐字找到**（strings.Index）。
// 找不到的 mention 直接丢弃并记日志，不让它进入后续流程。
func parseChapterMentions(raw string, chunk store.TranslationChunk, log func(msg string, args ...any)) chapterMentions {
	var ext mentionExtraction
	if err := json.Unmarshal([]byte(extractJSONObject(stripCodeFence(raw))), &ext); err != nil {
		// 形状校验在 extractChapterMentions 已做过，走到这里说明 JSON 合法。
		// 仍失败属于异常，返回空结果而不是 panic——坏的一章不该拖垮整本书。
		log("parse extraction JSON failed at finalize stage", "error", err, "chunk", chunk.ChunkIndex)
		return chapterMentions{}
	}
	paras := splitParagraphs(chunk.SourceText)
	out := chapterMentions{}
	// 按段落分组处理：同一段内的 mention 之间存在「子串歧义」问题——
	// 「达西」是「达西先生」的子串，strings.Index 会先命中长写法的内部，
	// 导致短写法的坐标错标到长写法上。
	//
	// 解法：同段内按 surface 长度**降序**定位，长写法先占位；
	// 短写法查找时跳过已被占用的区间。这样「达西先生」先占了 [0,4)，
	// 后面的「达西」就会找到真正独立的那次出现，而不是长写法的内部。
	byPara := map[int][]struct {
		surface string
		idx     int
	}{}
	order := []int{}
	for _, m := range ext.Mentions {
		surface := strings.TrimSpace(m.Surface)
		if surface == "" || isNoiseSurface(surface) {
			continue
		}
		if m.ParaIndex < 0 || m.ParaIndex >= len(paras) {
			log("mention para_index out of range; dropped",
				"surface", surface, "para_index", m.ParaIndex, "chunk", chunk.ChunkIndex)
			continue
		}
		if _, ok := byPara[m.ParaIndex]; !ok {
			order = append(order, m.ParaIndex)
		}
		byPara[m.ParaIndex] = append(byPara[m.ParaIndex], struct {
			surface string
			idx     int
		}{surface, m.ParaIndex})
	}
	occupiedByPara := map[int][][2]int{}
	for _, pi := range order {
		ms := byPara[pi]
		// 长度降序：长写法先占位，短写法跳过已占用区间。
		sortBySurfaceLenDesc(ms)
		for _, m := range ms {
			targetPara, start, end, found := findWithAdjacentFallback(paras, pi, m.surface, occupiedByPara)
			if !found {
				// 幻觉 mention：原文里找不到（或只剩被占用的位置）。丢弃是刻意选择——
				// 假数据落库比漏数据危害大得多（假 mention 会聚类出假实体）。
				log("mention surface not found in paragraph (hallucination?); dropped",
					"surface", m.surface, "para_index", pi, "chunk", chunk.ChunkIndex)
				continue
			}
			occupiedByPara[targetPara] = append(occupiedByPara[targetPara], [2]int{start, end})
			out.mentions = append(out.mentions, store.Mention{
				ChapterIndex: chunk.ChapterIndex,
				ParaIndex:    targetPara,
				CharStart:    start,
				CharEnd:      end,
				Surface:      m.surface,
				Confidence:   0.8, // LLM 抽取的固定置信度：高但不满分，留给确定性回填的空间
			})
		}
	}
	return out
}

// findWithAdjacentFallback 优先在 para_index 段落查找，未命中时尝试前后相邻段落（±1），
// 缓解模型偶发 off-by-one 段落偏移造成的误丢弃。
func findWithAdjacentFallback(paras []string, pi int, surface string,
	occupiedByPara map[int][][2]int) (targetPara, start, end int, found bool) {
	candidates := []int{pi}
	if pi-1 >= 0 {
		candidates = append(candidates, pi-1)
	}
	if pi+1 < len(paras) {
		candidates = append(candidates, pi+1)
	}
	for _, c := range candidates {
		s, e, ok := findUnoccupied(paras[c], surface, occupiedByPara[c])
		if ok {
			return c, s, e, true
		}
	}
	return 0, 0, 0, false
}

// isNoiseSurface 过滤明显不是专有名词人物的泛称/亲属称谓/职业角色词。
var noiseSurfaces = map[string]struct{}{
	"妈": {}, "妈妈": {}, "我妈": {}, "老妈": {}, "母亲": {},
	"爸": {}, "爸爸": {}, "我爸": {}, "老爸": {}, "父亲": {},
	"先生": {}, "女士": {}, "小姐": {}, "太太": {}, "夫人": {}, "阁下": {}, "殿下": {},
	"宝贝": {}, "亲爱的": {}, "女侍": {}, "服务员": {}, "侍者": {}, "司机": {}, "警察": {},
	"医生": {}, "护士": {}, "老板": {}, "老师": {}, "教授": {},
	"mom": {}, "mum": {}, "mother": {}, "dad": {}, "father": {},
	"mr": {}, "mrs": {}, "ms": {}, "miss": {}, "sir": {}, "madam": {},
	"baby": {}, "darling": {}, "waitress": {}, "waiter": {}, "driver": {},
}

func isNoiseSurface(surface string) bool {
	_, bad := noiseSurfaces[strings.ToLower(strings.TrimSpace(surface))]
	return bad
}

// sortBySurfaceLenDesc 按 surface 的 rune 长度降序排序（同长度按字典序，保证确定性）。
func sortBySurfaceLenDesc(ms []struct {
	surface string
	idx     int
}) {
	for i := 1; i < len(ms); i++ {
		for j := i; j > 0; j-- {
			a, b := ms[j-1], ms[j]
			la, lb := len([]rune(a.surface)), len([]rune(b.surface))
			if lb > la || (lb == la && b.surface < a.surface) {
				ms[j-1], ms[j] = b, a
			} else {
				break
			}
		}
	}
}

// findUnoccupied 在段落里查找 surface 的**未被占用**出现位置（按 rune 计）。
//
// 为什么必须跳过已占用区间：见 parseChapterMentions 的分组说明——
// 「达西」是「达西先生」的子串，若不跳过，短写法会错标到长写法内部。
// 返回 found=false 表示找不到未被占用的出现（幻觉或重复计数超出原文次数）。
func findUnoccupied(para, surface string, occupied [][2]int) (start, end int, found bool) {
	surfaceRunes := len([]rune(surface))
	byteIdx := 0
	for {
		pos := strings.Index(para[byteIdx:], surface)
		if pos < 0 {
			return 0, 0, false
		}
		absByte := byteIdx + pos
		runeStart := len([]rune(para[:absByte]))
		runeEnd := runeStart + surfaceRunes
		if !overlaps(occupied, runeStart, runeEnd) {
			return runeStart, runeEnd, true
		}
		// 该位置已被长写法占用：从其后继续找。
		byteIdx = absByte + len(surface)
	}
}

// overlaps 判断 [s,e) 是否与任一已占用区间重叠。
func overlaps(occupied [][2]int, s, e int) bool {
	for _, o := range occupied {
		if s < o[1] && e > o[0] {
			return true
		}
	}
	return false
}

// splitParagraphs 把块原文按「两个换行」切回段落（与 booktext.joinParagraphs 互逆）。
//
// 为什么在这里重新切而不是用 booktext.Chapter.Paragraphs：
// 块落库时只存了拼接后的 SourceText（断点续跑要求原文可恢复），
// 段落边界信息没有落库。用与 joinParagraphs 相同的分隔符切回来，
// 保证 para_index 与 LLM 看到的段落划分一致——LLM 收到的就是这段拼接文本。
func splitParagraphs(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parts := strings.Split(text, "\n\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// finalizeEntities 在全部块完成后做：聚类 → 重放用户修正 → mention 落库。
//
// 顺序（不可调换）：
//  1. 汇总全部块的 mention（含幻觉过滤后的幸存 mention）
//  2. 按 surface 计数聚类（normalize.Cluster 是确定性算法，证据可解释）
//  3. RebuildEntities 重放用户修正日志（merge/split/rename/alias/lock）
//  4. ListEntities 拿回实体 ID（RebuildEntities 内部已整体替换实体表）
//  5. 把 mention 挂到实体（surface → NormKey → 实体），整体替换 mention 表
//
// 为什么 mention 落库在 RebuildEntities 之后：
// book_mention.entity_id 有 ON DELETE CASCADE 外键，而 RebuildEntities
// 会 DELETE 全部旧实体再插入新实体——mention 若先落库，会被级联删掉。
// 必须先建实体、再挂 mention，顺序反了数据就丢。
func (w *Worker) finalizeEntities(ctx context.Context, job store.AIJob, res *normalizeResult) error {
	log := w.deps.Logger.With("job_id", job.ID)
	chunks, err := w.deps.Store.ListChunks(ctx, job.ID)
	if err != nil {
		return fmt.Errorf("list chunks: %w", err)
	}

	// ---- 1. 汇总全部 mention ----
	var all []store.Mention
	for _, c := range chunks {
		if c.Status != "done" || c.OutputText == nil {
			continue // skipped / failed 的块不参与（failed 已在循环里判失败）
		}
		cm := parseChapterMentions(*c.OutputText, c, func(msg string, args ...any) {
			log.Warn(msg, args...)
		})
		all = append(all, cm.mentions...)
	}
	if len(all) == 0 {
		// 整本书一个 mention 都没有：可能是全 skipped（空书）或全部幻觉被过滤。
		// 这不是错误——空书是合法输入，实体表清空即可。
		log.Info("no mentions extracted; clearing entity table")
	}

	// ---- 2. 确定性聚类 ----
	//
	// Form.Count 是出现次数：聚类的 canonical 选取（pickCanonical）依赖它，
	// 出现最多的写法做展示名（「达西」出现 80 次 vs 「达西先生」3 次 → 选「达西」）。
	forms := make([]normalize.Form, 0, len(all))
	counts := map[string]int{}
	for _, m := range all {
		counts[m.Surface]++
	}
	for surface, n := range counts {
		forms = append(forms, normalize.Form{Surface: surface, Count: n})
	}
	groups := normalize.Cluster(forms)

	// 转成 RebuildEntities 需要的 [][]string（每组是 norm_key 列表）。
	autoGroups := make([][]string, 0, len(groups))
	for _, g := range groups {
		keys := make([]string, 0, len(g.Members))
		for _, member := range g.Members {
			keys = append(keys, normalize.Normalize(member.Surface).NormKey)
		}
		autoGroups = append(autoGroups, keys)
	}

	// ---- 3. 重放用户修正 ----
	replay, err := w.deps.Store.RebuildEntities(ctx, job.UserID, *job.BookID, autoGroups)
	if err != nil {
		return fmt.Errorf("rebuild entities: %w", err)
	}
	res.ReplayedCorrections = replay.Applied
	res.EntityCount = len(replay.Entities)
	res.MergedCount = countMergedGroups(autoGroups)

	// ---- 4. 拿回实体 ID（RebuildEntities 已整体替换实体表）----
	ents, err := w.deps.Store.ListEntities(ctx, *job.BookID)
	if err != nil {
		return fmt.Errorf("list entities after rebuild: %w", err)
	}
	// norm_key → entity_id 映射：mention 的 surface 归一后查这个表挂实体。
	keyToEntity := map[string]string{}
	for _, e := range ents {
		for _, m := range e.Members {
			keyToEntity[m.NormKey] = e.ID
		}
	}

	// ---- 5. mention 挂实体并整体落库 ----
	for i := range all {
		key := normalize.Normalize(all[i].Surface).NormKey
		if eid, ok := keyToEntity[key]; ok {
			id := eid
			all[i].EntityID = &id
		}
		// 查不到实体（疑似但未确认的写法）：EntityID 保持 nil，
		// mention 仍落库——章节级出场统计不依赖实体归属，缺了它数据就缺角。
	}
	if err := w.deps.Store.ReplaceMentions(ctx, *job.BookID, all); err != nil {
		return fmt.Errorf("replace mentions: %w", err)
	}
	return nil
}

// countMergedGroups 统计「自动聚类把多个写法合成一组」的组数。
//
// 定义：一组里成员数 >= 2 即算一次合并。这个数字给前端展示
// 「本次自动合并了 N 组写法」，让用户知道哪些合并是机器做的、可以拆开。
func countMergedGroups(autoGroups [][]string) int {
	merged := 0
	for _, g := range autoGroups {
		if len(g) >= 2 {
			merged++
		}
	}
	return merged
}

// settleEntityChunk 结算预扣并写 ai_usage（feature = entity_normalize）。
//
// 与 settleChunk 同一结构，只是 feature 不同：配额按功能分别统计，
// 混在一起会让「翻译花了多少、抽取花了多少」无法回答。
func (w *Worker) settleEntityChunk(ctx context.Context, job store.AIJob, chunk store.TranslationChunk,
	reserved int64, usage ai.Usage, exErr error) {
	u := store.AIUsage{
		Feature:      "entity_normalize",
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		UsageSource:  usage.Source,
		Outcome:      "ok",
	}
	if u.UsageSource == "" {
		u.UsageSource = ai.UsageSourceEstimated
	}
	if model := w.providerName(); model != "" {
		u.Model = &model
	}
	if exErr != nil {
		u.Outcome = "failed"
		msg := exErr.Error()
		u.Error = &msg
	}
	// 用 WithoutCancel：任务 ctx 可能已取消，但已经花掉的钱必须记进账本。
	if _, err := w.deps.Store.Settle(context.WithoutCancel(ctx), job.UserID, reserved, u); err != nil {
		w.deps.Logger.Error("settle entity chunk usage failed", "error", err,
			"job_id", job.ID, "chunk", chunk.ChunkIndex)
	}
}
