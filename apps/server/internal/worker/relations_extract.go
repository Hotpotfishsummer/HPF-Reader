package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/ai"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

const (
	relationMaxLabelRunes      = 32
	relationMaxEvidenceRunes   = 140
	relationMultiBoostStep     = 0.03
	relationMaxConfidence      = 0.98
	relationChapterConcurrency = 6
)

var validSemanticRelTypes = map[string]struct{}{
	"kinship":  {},
	"romantic": {},
	"ally":     {},
	"rival":    {},
	"superior": {},
	"other":    {},
}

var symmetricRelTypes = map[string]struct{}{
	"ally":     {},
	"rival":    {},
	"romantic": {},
}

type relationExtraction struct {
	Relations []extractedRelation `json:"relations"`
}

type extractedRelation struct {
	From       string  `json:"from"`
	To         string  `json:"to"`
	RelType    string  `json:"rel_type"`
	RelLabel   string  `json:"rel_label"`
	Confidence float64 `json:"confidence"`
	Evidence   string  `json:"evidence"`
}

type chapterEntityRoster struct {
	ID        string
	Canonical string
	Aliases   []string
}

// runRelationExtraction 在实体聚类与 mention 落库后，按章调用 LLM 抽取语义人物关系并落库。
//
// 设计要点：
//   - 复用已识别的 book_entity 列表作为白名单约束，彻底避免幻觉人物；
//   - 只对至少包含 2 个已归属实体的章节（及含 2+ 实体的段落窗口）发起调用，节省 token；
//   - 配额耗尽或单章失败时不让整个 entity_normalize 任务失败（实体/mention/共现边已完整落库），
//     保留已抽出的章节关系并记录日志。
func (w *Worker) runRelationExtraction(
	ctx context.Context,
	job store.AIJob,
	opts entityNormalizeOptions,
) (int, error) {
	if w.deps.Translator == nil || w.deps.Translator.Name() == "fake" {
		return 0, nil
	}
	bookID := *job.BookID

	chunks, err := w.deps.Store.ListChunks(ctx, job.ID)
	if err != nil {
		return 0, fmt.Errorf("list chunks for relations: %w", err)
	}
	ents, err := w.deps.Store.ListEntities(ctx, bookID)
	if err != nil {
		return 0, fmt.Errorf("list entities for relations: %w", err)
	}
	if len(ents) < 2 {
		return 0, nil
	}
	mentions, err := w.deps.Store.ListMentions(ctx, bookID)
	if err != nil {
		return 0, fmt.Errorf("list mentions for relations: %w", err)
	}

	entByID := make(map[string]store.Entity, len(ents))
	for _, e := range ents {
		entByID[e.ID] = e
	}

	// 统计每章出场实体集合（去重）、每个段落出现的实体，以及每章每个实体的最早全书进度。
	progressIndex := buildBookProgressIndex(chunks)
	chapterEntities := map[int]map[string]struct{}{}
	chapterParaEntities := map[int]map[int]map[string]struct{}{}
	chapterEntityMinProg := map[int]map[string]float64{}
	for _, m := range mentions {
		if m.EntityID == nil {
			continue
		}
		if _, ok := entByID[*m.EntityID]; !ok {
			continue
		}
		set, ok := chapterEntities[m.ChapterIndex]
		if !ok {
			set = map[string]struct{}{}
			chapterEntities[m.ChapterIndex] = set
		}
		set[*m.EntityID] = struct{}{}

		progMap, ok := chapterEntityMinProg[m.ChapterIndex]
		if !ok {
			progMap = map[string]float64{}
			chapterEntityMinProg[m.ChapterIndex] = progMap
		}
		if prev, exists := progMap[*m.EntityID]; !exists || m.BookProgress < prev {
			progMap[*m.EntityID] = m.BookProgress
		}

		pMap, ok := chapterParaEntities[m.ChapterIndex]
		if !ok {
			pMap = map[int]map[string]struct{}{}
			chapterParaEntities[m.ChapterIndex] = pMap
		}
		pSet, ok := pMap[m.ParaIndex]
		if !ok {
			pSet = map[string]struct{}{}
			pMap[m.ParaIndex] = pSet
		}
		pSet[*m.EntityID] = struct{}{}
	}

	var relChunks []store.TranslationChunk
	for _, chunk := range chunks {
		if chunk.Status != "done" || strings.TrimSpace(chunk.SourceText) == "" {
			continue
		}
		if len(chapterEntities[chunk.ChapterIndex]) < 2 {
			continue
		}
		relChunks = append(relChunks, chunk)
	}
	if len(relChunks) == 0 {
		return 0, nil
	}

	log := w.deps.Logger.With("job_id", job.ID, "book_id", bookID)
	var (
		mu             sync.Mutex
		allChapterRels []store.Relation
		hitQuota       bool
		doneChapters   int
	)
	// 全局共享信号量：限制整本书关系抽取的并发请求总数，避免章×窗嵌套并发触发 429 限流。
	reqSem := make(chan struct{}, relationChapterConcurrency)
	var wg sync.WaitGroup

	for _, chunk := range relChunks {
		mu.Lock()
		stop := hitQuota
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func(ch store.TranslationChunk) {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			mu.Lock()
			if hitQuota {
				mu.Unlock()
				return
			}
			mu.Unlock()

			cur, err := w.deps.Store.GetAIJob(ctx, job.UserID, job.ID)
			if err == nil && cur.Status == "canceled" {
				log.Info("job canceled; stopping relation extraction")
				return
			}

			roster := buildChapterRoster(chapterEntities[ch.ChapterIndex], entByID)
			rels, quota, chErr := w.extractChapterRelations(ctx, job, ch, roster, chapterParaEntities[ch.ChapterIndex], reqSem, opts)
			if chErr != nil {
				log.Warn("chapter relation extraction failed (continuing)",
					"chapter", ch.ChapterIndex, "error", chErr)
			}

			mu.Lock()
			if len(rels) > 0 {
				chProg := progressIndex.chapterProgress(ch.ChapterIndex)
				entProgs := chapterEntityMinProg[ch.ChapterIndex]
				for i := range rels {
					p := chProg
					if entProgs != nil {
						pFrom, okF := entProgs[rels[i].FromEntity]
						pTo, okT := entProgs[rels[i].ToEntity]
						if okF && okT {
							if pFrom > pTo {
								p = pFrom
							} else {
								p = pTo
							}
						} else if okF {
							p = pFrom
						} else if okT {
							p = pTo
						}
					}
					rels[i].FirstProgress = p
				}
				allChapterRels = append(allChapterRels, rels...)
			}
			if quota {
				hitQuota = true
			}
			doneChapters++
			frac := 0.60 + 0.38*float64(doneChapters)/float64(len(relChunks))
			mu.Unlock()

			if err := w.deps.Store.UpdateAIJobProgress(ctx, job.ID, frac); err != nil {
				log.Warn("update relation progress failed", "error", err)
			}
		}(chunk)
	}
	wg.Wait()

	if hitQuota {
		log.Info("quota exhausted during relation extraction; saving partial results",
			"relations_so_far", len(allChapterRels))
	}

	aggregated := aggregateChapterRelations(allChapterRels)
	if err := w.deps.Store.ReplaceLLMRelations(ctx, bookID, aggregated); err != nil {
		return 0, fmt.Errorf("replace llm relations: %w", err)
	}
	return len(aggregated), nil
}

func buildChapterRoster(entSet map[string]struct{}, entByID map[string]store.Entity) []chapterEntityRoster {
	roster := make([]chapterEntityRoster, 0, len(entSet))
	for id := range entSet {
		e := entByID[id]
		aliasSet := map[string]struct{}{}
		for _, m := range e.Members {
			for _, s := range m.Surfaces {
				s = strings.TrimSpace(s)
				if s != "" && s != e.Canonical {
					aliasSet[s] = struct{}{}
				}
			}
		}
		aliases := make([]string, 0, len(aliasSet))
		for a := range aliasSet {
			aliases = append(aliases, a)
		}
		sort.Strings(aliases)
		roster = append(roster, chapterEntityRoster{
			ID:        e.ID,
			Canonical: e.Canonical,
			Aliases:   aliases,
		})
	}
	sort.Slice(roster, func(i, j int) bool {
		return roster[i].Canonical < roster[j].Canonical
	})
	return roster
}

func (w *Worker) extractChapterRelations(
	ctx context.Context,
	job store.AIJob,
	chunk store.TranslationChunk,
	roster []chapterEntityRoster,
	paraEntities map[int]map[string]struct{},
	sem chan struct{},
	opts entityNormalizeOptions,
) ([]store.Relation, bool, error) {
	paras := splitParagraphs(chunk.SourceText)
	if len(paras) == 0 {
		return nil, false, nil
	}

	windows := buildRelationWindows(paras, paraEntities, entityLongChapterThresholdTokens, entityWindowMaxTokens)
	if len(windows) == 0 {
		return nil, false, nil
	}
	prompt := buildRelationExtractPrompt(roster)

	type winOut struct {
		rels     []store.Relation
		hitQuota bool
		err      error
	}
	results := make([]winOut, len(windows))
	var wg sync.WaitGroup

	for idx, winText := range windows {
		wg.Add(1)
		go func(i int, txt string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			if err := w.checkGlobalBudget(ctx); err != nil {
				var qe *store.ErrQuotaExceeded
				if errors.As(err, &qe) {
					results[i] = winOut{hitQuota: true}
					return
				}
				results[i] = winOut{err: err}
				return
			}

			reserve := int64(ai.EstimateTokens(prompt)+ai.EstimateTokens(txt)) +
				int64(ai.EstimateTokens(txt))/5
			if _, err := w.deps.Store.Reserve(ctx, job.UserID, reserve); err != nil {
				var qe *store.ErrQuotaExceeded
				if errors.As(err, &qe) {
					results[i] = winOut{hitQuota: true}
					return
				}
				results[i] = winOut{err: fmt.Errorf("reserve quota: %w", err)}
				return
			}

			started := time.Now()
			raw, usage, callErr := w.callRelationExtractWindow(ctx, prompt, txt, opts)
			w.settleEntityChunk(ctx, job, chunk, reserve, usage, callErr)
			if callErr != nil {
				results[i] = winOut{err: fmt.Errorf("window %d (%s): %w", i, time.Since(started), callErr)}
				return
			}

			parsed, parseErr := parseChapterRelations(raw, chunk.ChapterIndex, roster)
			if parseErr != nil {
				results[i] = winOut{err: fmt.Errorf("parse window %d: %w", i, parseErr)}
				return
			}
			results[i] = winOut{rels: parsed}
		}(idx, winText)
	}
	wg.Wait()

	var merged []store.Relation
	var firstErr error
	hitQuota := false
	for _, r := range results {
		if r.hitQuota {
			hitQuota = true
		}
		if r.err != nil && firstErr == nil {
			firstErr = r.err
		}
		merged = append(merged, r.rels...)
	}
	return merged, hitQuota, firstErr
}

func (w *Worker) callRelationExtractWindow(
	ctx context.Context,
	sysPrompt string,
	numberedText string,
	opts entityNormalizeOptions,
) (string, ai.Usage, error) {
	req := ai.TranslateRequest{
		Text:                 numberedText,
		Model:                opts.Model,
		SystemPromptOverride: sysPrompt,
		DisableThinking:      true,
		JSONMode:             true,
	}
	return w.callStreamWith429Retry(ctx, req)
}

// buildRelationWindows 按 token 上限切分段落窗口，并跳过不足 2 个不同实体的无交互窗口。
func buildRelationWindows(
	paras []string,
	paraEntities map[int]map[string]struct{},
	thresholdTokens, windowMaxTokens int,
) []string {
	rawWindows := buildNumberedWindows(paras, thresholdTokens, windowMaxTokens)
	if len(rawWindows) <= 1 || len(paraEntities) == 0 {
		return rawWindows
	}

	// 计算每个窗口覆盖的段落区间并统计其中出现的去重实体数。
	var filtered []string
	paraIdx := 0
	for _, win := range rawWindows {
		lines := strings.Split(win, "\n\n")
		winEnts := map[string]struct{}{}
		for range lines {
			if paraIdx < len(paras) {
				for eid := range paraEntities[paraIdx] {
					winEnts[eid] = struct{}{}
				}
				paraIdx++
			}
		}
		if len(winEnts) >= 2 {
			filtered = append(filtered, win)
		}
	}
	return filtered
}

// buildRelationExtractPrompt 构造章节人物关系抽取的 system prompt。
func buildRelationExtractPrompt(roster []chapterEntityRoster) string {
	var b strings.Builder
	b.WriteString("You are a literary character-relationship extraction engine for an e-book reader.\n")
	b.WriteString("Given a list of known characters appearing in this chapter and the chapter text, ")
	b.WriteString("extract ONLY explicit or strongly implied interpersonal relationships shown in THIS chapter.\n")
	b.WriteString("Output ONLY a JSON object, with no explanations and no markdown fences.\n")
	b.WriteString("Schema: {\"relations\":[{\"from\":\"<canonical>\",\"to\":\"<canonical>\",\"rel_type\":\"<type>\",\"rel_label\":\"<short label>\",\"confidence\":<0.5..1.0>,\"evidence\":\"<short quote or factual snippet>\"}]}\n")
	b.WriteString("Allowed rel_type values:\n")
	b.WriteString("- kinship: blood/marriage/adoption family ties (e.g. 父子, 母女, 兄弟, 夫妻, 叔侄)\n")
	b.WriteString("- romantic: lovers, crushes, fiancés, ex-lovers (e.g. 恋人, 暗恋, 未婚夫妻, 前任)\n")
	b.WriteString("- ally: friends, companions, comrades, trusted partners (e.g. 挚友, 朋友, 盟友, 同伴)\n")
	b.WriteString("- rival: enemies, antagonists, competitors (e.g. 宿敌, 仇人, 竞争对手, 情敌)\n")
	b.WriteString("- superior: master-servant, teacher-student, boss-subordinate, ruler-subject (from=superior, to=subordinate; e.g. 主仆, 师徒, 上下级)\n")
	b.WriteString("- other: other clear social ties not covered above (e.g. 医患, 邻居, 债主)\n")
	b.WriteString("Rules:\n")
	b.WriteString("- BOTH \"from\" and \"to\" MUST exactly match one of the canonical names in the character list below (from != to).\n")
	b.WriteString("- Do NOT extract mere co-occurrence (being in the same scene without a clear relationship).\n")
	b.WriteString("- rel_label should be concise (2-6 characters, in the language of the book/Chinese if Chinese text, e.g. 父子, 恋人, 主仆, 挚友, 师徒, 宿敌).\n")
	b.WriteString("- For directed relationships (kinship like 父子/师父, superior like 主仆/师徒), \"from\" is the elder/master/superior and \"to\" is the younger/servant/subordinate.\n")
	b.WriteString("- confidence: >= 0.85 if explicitly stated, 0.5-0.84 if strongly implied.\n")
	b.WriteString("- evidence: short quote or factual snippet from THIS chapter (<= 60 characters).\n")
	b.WriteString("- If no clear relationships are shown in this chapter, output {\"relations\":[]}.\n\n")
	b.WriteString("Known characters in this chapter:\n")
	for _, r := range roster {
		if len(r.Aliases) > 0 {
			maxAlias := len(r.Aliases)
			if maxAlias > 5 {
				maxAlias = 5
			}
			fmt.Fprintf(&b, "- %s (aliases: %s)\n", r.Canonical, strings.Join(r.Aliases[:maxAlias], ", "))
		} else {
			fmt.Fprintf(&b, "- %s\n", r.Canonical)
		}
	}
	return b.String()
}

// parseChapterRelations 解析单章/单窗关系抽取 JSON，并做实体白名单校验与字段归一化。
func parseChapterRelations(
	raw string,
	chapterIndex int,
	roster []chapterEntityRoster,
) ([]store.Relation, error) {
	cleaned := extractJSONObject(stripCodeFence(raw))
	var parsed relationExtraction
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, err
	}

	nameToID := make(map[string]string, len(roster)*2)
	normToID := make(map[string]string, len(roster)*2)
	for _, r := range roster {
		nameToID[strings.TrimSpace(r.Canonical)] = r.ID
		if nk := normalize.Normalize(r.Canonical).NormKey; nk != "" {
			normToID[nk] = r.ID
		}
		for _, a := range r.Aliases {
			a = strings.TrimSpace(a)
			if a != "" {
				if _, exists := nameToID[a]; !exists {
					nameToID[a] = r.ID
				}
				if nk := normalize.Normalize(a).NormKey; nk != "" {
					if _, exists := normToID[nk]; !exists {
						normToID[nk] = r.ID
					}
				}
			}
		}
	}

	resolveID := func(name string) (string, bool) {
		name = strings.TrimSpace(name)
		if name == "" {
			return "", false
		}
		if id, ok := nameToID[name]; ok {
			return id, true
		}
		if nk := normalize.Normalize(name).NormKey; nk != "" {
			if id, ok := normToID[nk]; ok {
				return id, true
			}
		}
		return "", false
	}

	out := make([]store.Relation, 0, len(parsed.Relations))
	for _, item := range parsed.Relations {
		fromID, ok1 := resolveID(item.From)
		toID, ok2 := resolveID(item.To)
		if !ok1 || !ok2 || fromID == toID {
			continue
		}
		relType := strings.ToLower(strings.TrimSpace(item.RelType))
		if _, ok := validSemanticRelTypes[relType]; !ok {
			if relType == "family" {
				relType = "kinship"
			} else {
				relType = "other"
			}
		}
		if _, sym := symmetricRelTypes[relType]; sym && fromID > toID {
			fromID, toID = toID, fromID
		}

		conf := item.Confidence
		if conf <= 0 {
			conf = 0.7
		} else if conf < 0.5 {
			conf = 0.5
		} else if conf > 1.0 {
			conf = 1.0
		}

		label := truncateRunes(strings.TrimSpace(item.RelLabel), relationMaxLabelRunes)
		evidence := truncateRunes(strings.TrimSpace(item.Evidence), relationMaxEvidenceRunes)

		out = append(out, store.Relation{
			FromEntity:   fromID,
			ToEntity:     toID,
			RelType:      relType,
			RelLabel:     label,
			Confidence:   conf,
			FirstChapter: chapterIndex,
			Evidence:     evidence,
			Source:       "llm",
		})
	}
	return out, nil
}

// aggregateChapterRelations 把跨章抽到的关系按 (from, to, rel_type) 聚合去重：
//   - first_chapter 取最早出现章（防剧透核心）；
//   - confidence 取最高置信度并随多章印证小幅提升（封顶 0.98）；
//   - evidence 优先保留首次确立章的证据（避免剧透后续章节内容）。
func aggregateChapterRelations(rels []store.Relation) []store.Relation {
	if len(rels) == 0 {
		return nil
	}
	type relKey struct {
		from, to, relType string
	}
	type acc struct {
		best         store.Relation
		bestLabel    string
		bestLabelCfg float64
		count        int
	}

	grouped := map[relKey]*acc{}
	for _, r := range rels {
		k := relKey{from: r.FromEntity, to: r.ToEntity, relType: r.RelType}
		cur, ok := grouped[k]
		if !ok {
			grouped[k] = &acc{
				best:         r,
				bestLabel:    r.RelLabel,
				bestLabelCfg: r.Confidence,
				count:        1,
			}
			continue
		}
		cur.count++
		if r.FirstChapter < cur.best.FirstChapter {
			cur.best.FirstChapter = r.FirstChapter
			if r.Evidence != "" {
				cur.best.Evidence = r.Evidence
			}
		} else if cur.best.Evidence == "" && r.Evidence != "" {
			cur.best.Evidence = r.Evidence
		}
		if r.FirstProgress < cur.best.FirstProgress {
			cur.best.FirstProgress = r.FirstProgress
		}
		if r.Confidence > cur.best.Confidence {
			cur.best.Confidence = r.Confidence
		}
		if r.RelLabel != "" && (cur.bestLabel == "" || r.Confidence > cur.bestLabelCfg) {
			cur.bestLabel = r.RelLabel
			cur.bestLabelCfg = r.Confidence
		}
	}

	out := make([]store.Relation, 0, len(grouped))
	for _, a := range grouped {
		r := a.best
		r.RelLabel = a.bestLabel
		if a.count > 1 {
			boosted := r.Confidence + float64(a.count-1)*relationMultiBoostStep
			if boosted > relationMaxConfidence {
				boosted = relationMaxConfidence
			}
			r.Confidence = boosted
		}
		r.Source = "llm"
		out = append(out, r)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].FirstChapter != out[j].FirstChapter {
			return out[i].FirstChapter < out[j].FirstChapter
		}
		if out[i].RelType != out[j].RelType {
			return out[i].RelType < out[j].RelType
		}
		if out[i].FromEntity != out[j].FromEntity {
			return out[i].FromEntity < out[j].FromEntity
		}
		return out[i].ToEntity < out[j].ToEntity
	})
	return out
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
