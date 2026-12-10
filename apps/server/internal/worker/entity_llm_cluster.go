package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/ai"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

type llmEntityClusterResponse struct {
	Entities []struct {
		Canonical string   `json:"canonical"`
		GroupIDs  []string `json:"group_ids,omitempty"`
		Aliases   []string `json:"aliases,omitempty"`
		Reason    string   `json:"reason,omitempty"`
	} `json:"entities"`
	DropIDs []string `json:"drop_ids,omitempty"`
	Drop    []string `json:"drop,omitempty"`
}

type candidateEvidenceCard struct {
	ID        string
	GroupIdx  int
	Canonical string
	Count     int
	Forms     []string
	Neighbors []string
	Snippets  []string
}

type sameAsVote struct {
	A, B  string
	Count int
}

var identityCueTokens = []string{
	"叫", "是", "小姐", "先生", "女士", "太太", "夫人", "博士", "医生", "醫生",
	"总裁", "總裁", "老板", "老闆", "哥哥", "弟弟", "姐姐", "妹妹", "父亲", "父親",
	"母亲", "母親", "继父", "繼父", "室友", "好友", "死党", "死黨", "司机", "司機",
	"Mr", "Mrs", "Miss", "Ms", "Dr",
}

const (
	// entityClusterThinkTimeout 限制全局思考模式的最大等待时间，防止模型陷入超长思维链拖满 5 分钟 HTTP 超时。
	entityClusterThinkTimeout = 90 * time.Second
	// entityClusterFastTimeout 思考模式超时或失败后，自动降级为带完整证据卡的非思考模式的超时上限。
	entityClusterFastTimeout = 60 * time.Second
)

// mergeGroupsWithLLM 在确定性预聚类后，结合「章内 same_as 共指票数 + 原文上下文证据卡 + 共现邻居」，
// 用带思考预算的全局 LLM 调用按分组 ID（G1..GN）完成实体对齐与去噪。
//
// 两级容错策略：
//  1. 优先用中等思考强度（ReasoningEffort: "medium"）在 90s 内完成精细证据推理；
//  2. 若思考模式超时、上游报错或 JSON 异常，自动降级重试 1 次带完整证据卡的快速非思考模式（DisableThinking: true, 60s），
//     避免静默回退为完全未合并的原始规则分组；
//  3. 仅当两级调用均失败时才回退为原始确定性聚类结果。
func (w *Worker) mergeGroupsWithLLM(
	ctx context.Context,
	job store.AIJob,
	opts entityNormalizeOptions,
	groups []normalize.Group,
	chunks []store.TranslationChunk,
	mentions []store.Mention,
	allSameAs [][]string,
) ([][]string, map[string]string) {
	if len(groups) < 2 || w.deps.Translator == nil || w.deps.Translator.Name() == "fake" {
		return groupsToNormKeys(groups), defaultPreferredCanonicals(groups)
	}

	log := w.deps.Logger.With("job_id", job.ID, "book_id", *job.BookID)
	cards, votes := buildCandidateEvidenceCards(groups, chunks, mentions, allSameAs)
	prompt := buildEntityClusterPrompt()
	input := formatEvidenceCardsForLLM(cards, votes)

	type clusterAttempt struct {
		mode            string
		disableThinking bool
		reasoningEffort string
		timeout         time.Duration
	}
	attempts := []clusterAttempt{
		{mode: "thinking-medium", disableThinking: false, reasoningEffort: "medium", timeout: entityClusterThinkTimeout},
		{mode: "fast-fallback", disableThinking: true, reasoningEffort: "", timeout: entityClusterFastTimeout},
	}

	for _, att := range attempts {
		if ctx.Err() != nil {
			break
		}
		if err := w.checkGlobalBudget(ctx); err != nil {
			log.Warn("skipping LLM entity cluster due to global budget", "mode", att.mode, "error", err)
			break
		}
		reserve := int64(ai.EstimateTokens(prompt)+ai.EstimateTokens(input)) + 1536
		if _, err := w.deps.Store.Reserve(ctx, job.UserID, reserve); err != nil {
			log.Warn("skipping LLM entity cluster due to quota", "mode", att.mode, "error", err)
			break
		}

		req := ai.TranslateRequest{
			Text:                 input,
			Model:                opts.Model,
			SystemPromptOverride: prompt,
			DisableThinking:      att.disableThinking,
			ReasoningEffort:      att.reasoningEffort,
			JSONMode:             true,
		}

		started := time.Now()
		attemptCtx, cancel := context.WithTimeout(ctx, att.timeout)
		raw, usage, err := w.callStreamWith429Retry(attemptCtx, req)
		cancel()
		w.settleEntityChunk(ctx, job, store.TranslationChunk{ChunkIndex: -1}, reserve, usage, err)
		if err != nil {
			log.Warn("LLM entity cluster attempt failed",
				"mode", att.mode, "error", err, "elapsed", time.Since(started).String())
			continue
		}

		merged, preferred, parseErr := applyLLMEntityCluster(raw, groups, cards)
		if parseErr != nil {
			log.Warn("LLM entity cluster JSON invalid",
				"mode", att.mode, "error", parseErr, "elapsed", time.Since(started).String())
			continue
		}

		log.Info("LLM entity cluster finished",
			"mode", att.mode, "before_groups", len(groups), "after_groups", len(merged),
			"same_as_votes", len(votes), "elapsed", time.Since(started).String())
		return merged, preferred
	}

	log.Warn("all LLM entity cluster attempts failed; falling back to deterministic groups",
		"groups", len(groups))
	return groupsToNormKeys(groups), defaultPreferredCanonicals(groups)
}

func defaultPreferredCanonicals(groups []normalize.Group) map[string]string {
	pref := make(map[string]string, len(groups)*2)
	for _, g := range groups {
		canon := strings.TrimSpace(g.Canonical)
		if canon == "" {
			continue
		}
		for _, m := range g.Members {
			if nk := normalize.Normalize(m.Surface).NormKey; nk != "" {
				pref[nk] = canon
			}
		}
	}
	return pref
}

func groupsToNormKeys(groups []normalize.Group) [][]string {
	out := make([][]string, 0, len(groups))
	for _, g := range groups {
		keys := make([]string, 0, len(g.Members))
		seen := map[string]struct{}{}
		for _, m := range g.Members {
			nk := normalize.Normalize(m.Surface).NormKey
			if nk == "" {
				continue
			}
			if _, ok := seen[nk]; !ok {
				seen[nk] = struct{}{}
				keys = append(keys, nk)
			}
		}
		if len(keys) > 0 {
			out = append(out, keys)
		}
	}
	return out
}

// buildCandidateEvidenceCards 为每个预聚类候选组构建零 LLM 成本的上下文证据卡（G1..GN）与章内 same_as 票数。
func buildCandidateEvidenceCards(
	groups []normalize.Group,
	chunks []store.TranslationChunk,
	mentions []store.Mention,
	allSameAs [][]string,
) ([]candidateEvidenceCard, []sameAsVote) {
	// 1. 按出现次数降序排列组索引，让主角稳定排在 G1..G10。
	type indexedGroup struct {
		idx   int
		count int
	}
	order := make([]indexedGroup, len(groups))
	for i, g := range groups {
		total := 0
		for _, m := range g.Members {
			total += m.Count
		}
		order[i] = indexedGroup{idx: i, count: total}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].count != order[j].count {
			return order[i].count > order[j].count
		}
		return groups[order[i].idx].Canonical < groups[order[j].idx].Canonical
	})

	// 映射：groupIdx -> cardIdx (0..N-1), normKey -> cardIdx
	groupToCard := make(map[int]int, len(groups))
	keyToCard := make(map[string]int, len(groups)*2)
	cards := make([]candidateEvidenceCard, len(order))
	for ci, og := range order {
		g := groups[og.idx]
		groupToCard[og.idx] = ci
		forms := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			forms = append(forms, m.Surface)
			if nk := normalize.Normalize(m.Surface).NormKey; nk != "" {
				keyToCard[nk] = ci
			}
		}
		cards[ci] = candidateEvidenceCard{
			ID:        "G" + strconv.Itoa(ci+1),
			GroupIdx:  og.idx,
			Canonical: g.Canonical,
			Count:     og.count,
			Forms:     forms,
		}
	}

	// 2. 拆出每章段落文本，用于截取高信息量短句。
	chapterParas := make(map[int][]string, len(chunks))
	for _, c := range chunks {
		if c.Status == "done" && strings.TrimSpace(c.SourceText) != "" {
			chapterParas[c.ChapterIndex] = splitParagraphs(c.SourceText)
		}
	}

	// 3. 按章/段落索引 mention，统计共现邻居与候选例句。
	type paraKey struct {
		ch, para int
	}
	paraCards := map[paraKey]map[int]struct{}{}
	cardMentions := make([][]store.Mention, len(cards))
	for _, m := range mentions {
		nk := normalize.Normalize(m.Surface).NormKey
		ci, ok := keyToCard[nk]
		if !ok {
			continue
		}
		cardMentions[ci] = append(cardMentions[ci], m)
		pk := paraKey{ch: m.ChapterIndex, para: m.ParaIndex}
		set, ok := paraCards[pk]
		if !ok {
			set = map[int]struct{}{}
			paraCards[pk] = set
		}
		set[ci] = struct{}{}
	}

	// 统计同段共现邻居
	neighborCounts := make([]map[int]int, len(cards))
	for i := range cards {
		neighborCounts[i] = map[int]int{}
	}
	for _, set := range paraCards {
		if len(set) < 2 {
			continue
		}
		ids := make([]int, 0, len(set))
		for id := range set {
			ids = append(ids, id)
		}
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				neighborCounts[ids[i]][ids[j]]++
				neighborCounts[ids[j]][ids[i]]++
			}
		}
	}

	for ci := range cards {
		// Top-3 共现邻居
		type nc struct {
			id, cnt int
		}
		var ncs []nc
		for nid, cnt := range neighborCounts[ci] {
			ncs = append(ncs, nc{id: nid, cnt: cnt})
		}
		sort.Slice(ncs, func(i, j int) bool {
			if ncs[i].cnt != ncs[j].cnt {
				return ncs[i].cnt > ncs[j].cnt
			}
			return ncs[i].id < ncs[j].id
		})
		for k := 0; k < len(ncs) && k < 3; k++ {
			cards[ci].Neighbors = append(cards[ci].Neighbors, cards[ncs[k].id].Canonical)
		}

		// 挑选最多 2 条高信息量原文短句
		type scoredSnippet struct {
			text  string
			score int
			ch    int
			para  int
		}
		var cands []scoredSnippet
		seenPara := map[paraKey]struct{}{}
		for _, m := range cardMentions[ci] {
			pk := paraKey{ch: m.ChapterIndex, para: m.ParaIndex}
			if _, dup := seenPara[pk]; dup {
				continue
			}
			paras := chapterParas[m.ChapterIndex]
			if m.ParaIndex < 0 || m.ParaIndex >= len(paras) {
				continue
			}
			seenPara[pk] = struct{}{}
			para := paras[m.ParaIndex]
			score := 0
			for _, cue := range identityCueTokens {
				if strings.Contains(para, cue) {
					score += 4
					break
				}
			}
			if len(paraCards[pk]) >= 2 {
				score += 2
			}
			if m.ChapterIndex <= 2 {
				score += 1
			}
			snippet := extractContextWindow(para, m.CharStart, m.CharEnd, 36)
			if snippet != "" {
				cands = append(cands, scoredSnippet{text: snippet, score: score, ch: m.ChapterIndex, para: m.ParaIndex})
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].score != cands[j].score {
				return cands[i].score > cands[j].score
			}
			if cands[i].ch != cands[j].ch {
				return cands[i].ch < cands[j].ch
			}
			return cands[i].para < cands[j].para
		})
		for k := 0; k < len(cands) && k < 2; k++ {
			cards[ci].Snippets = append(cards[ci].Snippets, cands[k].text)
		}
	}

	// 4. 汇总阶段 1 收集到的章内 same_as 共指票数（映射到 G1..GN）
	type pairKey struct {
		a, b int
	}
	voteMap := map[pairKey]int{}
	for _, grp := range allSameAs {
		seen := map[int]struct{}{}
		var cids []int
		for _, name := range grp {
			nk := normalize.Normalize(name).NormKey
			if ci, ok := keyToCard[nk]; ok {
				if _, dup := seen[ci]; !dup {
					seen[ci] = struct{}{}
					cids = append(cids, ci)
				}
			}
		}
		sort.Ints(cids)
		for i := 0; i < len(cids); i++ {
			for j := i + 1; j < len(cids); j++ {
				voteMap[pairKey{a: cids[i], b: cids[j]}]++
			}
		}
	}

	votes := make([]sameAsVote, 0, len(voteMap))
	for pk, cnt := range voteMap {
		votes = append(votes, sameAsVote{
			A:     cards[pk.a].ID,
			B:     cards[pk.b].ID,
			Count: cnt,
		})
	}
	sort.Slice(votes, func(i, j int) bool {
		if votes[i].Count != votes[j].Count {
			return votes[i].Count > votes[j].Count
		}
		if votes[i].A != votes[j].A {
			return votes[i].A < votes[j].A
		}
		return votes[i].B < votes[j].B
	})

	return cards, votes
}

func extractContextWindow(para string, charStart, charEnd, radius int) string {
	runes := []rune(strings.TrimSpace(para))
	if len(runes) == 0 {
		return ""
	}
	if len(runes) <= radius*2+10 {
		return string(runes)
	}
	if charStart < 0 || charStart >= len(runes) {
		return string(runes[:radius*2]) + "…"
	}
	if charEnd < charStart || charEnd > len(runes) {
		charEnd = charStart
	}
	start := charStart - radius
	if start < 0 {
		start = 0
	}
	end := charEnd + radius
	if end > len(runes) {
		end = len(runes)
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return strings.ReplaceAll(b.String(), "\n", " ")
}

func formatEvidenceCardsForLLM(cards []candidateEvidenceCard, votes []sameAsVote) string {
	var b strings.Builder
	b.WriteString("Candidate character groups with context evidence:\n")
	for _, c := range cards {
		fmt.Fprintf(&b, "[%s] %s (count=%d", c.ID, c.Canonical, c.Count)
		if len(c.Forms) > 1 {
			fmt.Fprintf(&b, ", forms=%s", strings.Join(c.Forms, ", "))
		}
		b.WriteString(")")
		if len(c.Neighbors) > 0 {
			fmt.Fprintf(&b, " | neighbors: %s", strings.Join(c.Neighbors, ", "))
		}
		if len(c.Snippets) > 0 {
			fmt.Fprintf(&b, " | snippets: \"%s\"", strings.Join(c.Snippets, "\" ; \""))
		}
		b.WriteString("\n")
	}
	if len(votes) > 0 {
		b.WriteString("\nIntra-chapter coreference votes (pairs observed as same person within chapters):\n")
		for _, v := range votes {
			fmt.Fprintf(&b, "- (%s, %s) x%d\n", v.A, v.B, v.Count)
		}
	}
	return b.String()
}

func buildEntityClusterPrompt() string {
	var b strings.Builder
	b.WriteString("You are a literary character entity-resolution engine.\n")
	b.WriteString("You will receive candidate character groups labeled [G1], [G2], ... along with their mention counts, co-occurring neighbors, original-text context snippets, and intra-chapter coreference votes.\n")
	b.WriteString("Your job is to use the CONTEXT EVIDENCE (do not guess blindly) to:\n")
	b.WriteString("1. MERGE group IDs that refer to the SAME character (e.g. first name, surname/titled form, full name, Chinese transliteration vs English original name, nicknames, or boundary typos).\n")
	b.WriteString("   - Use the snippets and coreference votes to confirm identity (e.g. if snippets show \"史迪尔小姐\" refers to 安娜 and \"安娜塔希娅·史迪尔\" is her full name, merge all of their group IDs together).\n")
	b.WriteString("   - Use snippets to KEEP DISTINCT family members separate when they share a surname (e.g. if snippets show 伊森·卡凡纳 is 凯特's brother, do NOT merge 伊森 into 凯特).\n")
	b.WriteString("2. Choose the most natural, recognizable primary name in the book's main language as \"canonical\" (prefer Chinese name if the book is in Chinese, e.g. \"安娜\", \"克里斯钦\", \"凯特\").\n")
	b.WriteString("3. Put group IDs of obvious non-character nouns (e.g. \"童子军\") or real-world literary/historical references that are not active story characters (e.g. \"黛丝姑娘\") into \"drop_ids\".\n")
	b.WriteString("Output ONLY a JSON object, no markdown fences or explanations.\n")
	b.WriteString("Schema: {\"entities\":[{\"canonical\":\"<primary name>\",\"group_ids\":[\"G1\",\"G4\"],\"reason\":\"<brief evidence>\"}],\"drop_ids\":[\"G50\"]}\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Use exact group IDs (like \"G1\", \"G2\") in \"group_ids\" and \"drop_ids\".\n")
	b.WriteString("- Only list groups that are merged (2+ group_ids) or renamed; unmentioned valid groups will be preserved automatically.\n")
	b.WriteString("- Never put the same group ID in multiple entities.\n")
	return b.String()
}

// applyLLMEntityCluster 把 LLM 返回的 group_ids / drop_ids（兼容旧版 aliases / drop）应用到候选组，
// 生成给 RebuildEntities 的 [][]string。
func applyLLMEntityCluster(
	raw string,
	groups []normalize.Group,
	cards []candidateEvidenceCard,
) ([][]string, map[string]string, error) {
	cleaned := extractJSONObject(stripCodeFence(raw))
	var parsed llmEntityClusterResponse
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, nil, err
	}
	if len(parsed.Entities) == 0 && len(parsed.DropIDs) == 0 && len(parsed.Drop) == 0 {
		return nil, nil, fmt.Errorf("empty entity cluster response")
	}

	preferred := defaultPreferredCanonicals(groups)

	// 建立 G-ID -> groupIdx、normKey -> groupIdx 映射
	idToGroupIdx := make(map[string]int, len(cards))
	for _, c := range cards {
		idToGroupIdx[strings.ToUpper(c.ID)] = c.GroupIdx
	}
	keyToGroupIdx := make(map[string]int, len(groups)*2)
	groupNormKeys := make([][]string, len(groups))
	for gi, g := range groups {
		seen := map[string]struct{}{}
		for _, m := range g.Members {
			nk := normalize.Normalize(m.Surface).NormKey
			if nk == "" {
				continue
			}
			if _, ok := seen[nk]; !ok {
				seen[nk] = struct{}{}
				groupNormKeys[gi] = append(groupNormKeys[gi], nk)
				keyToGroupIdx[nk] = gi
			}
		}
	}

	droppedGroup := map[int]bool{}
	for _, did := range parsed.DropIDs {
		if gi, ok := idToGroupIdx[strings.ToUpper(strings.TrimSpace(did))]; ok {
			droppedGroup[gi] = true
		}
	}
	for _, d := range parsed.Drop {
		nk := normalize.Normalize(d).NormKey
		if gi, ok := keyToGroupIdx[nk]; ok {
			droppedGroup[gi] = true
		}
	}

	usedGroup := map[int]bool{}
	var out [][]string

	for _, ent := range parsed.Entities {
		var memberGroupIdxs []int
		seenGi := map[int]bool{}
		addGi := func(gi int) {
			if gi < 0 || gi >= len(groups) || droppedGroup[gi] || usedGroup[gi] || seenGi[gi] {
				return
			}
			seenGi[gi] = true
			memberGroupIdxs = append(memberGroupIdxs, gi)
		}

		for _, gid := range ent.GroupIDs {
			if gi, ok := idToGroupIdx[strings.ToUpper(strings.TrimSpace(gid))]; ok {
				addGi(gi)
			}
		}
		for _, alias := range ent.Aliases {
			nk := normalize.Normalize(alias).NormKey
			if gi, ok := keyToGroupIdx[nk]; ok {
				addGi(gi)
			}
		}
		canonKey := normalize.Normalize(ent.Canonical).NormKey
		if gi, ok := keyToGroupIdx[canonKey]; ok {
			addGi(gi)
		}

		if len(memberGroupIdxs) == 0 {
			continue
		}

		var keys []string
		seenKey := map[string]struct{}{}
		pushKey := func(k string) {
			if k == "" {
				return
			}
			if _, dup := seenKey[k]; dup {
				return
			}
			seenKey[k] = struct{}{}
			keys = append(keys, k)
		}

		// 若 LLM 指定的 canonical 恰好是本组某个候选 key，置为首位让 RebuildEntities 选作展示名。
		for _, gi := range memberGroupIdxs {
			for _, k := range groupNormKeys[gi] {
				if k == canonKey {
					pushKey(k)
				}
			}
		}
		for _, gi := range memberGroupIdxs {
			usedGroup[gi] = true
			for _, k := range groupNormKeys[gi] {
				pushKey(k)
			}
		}
		if len(keys) > 0 {
			chosenCanon := strings.TrimSpace(ent.Canonical)
			if chosenCanon == "" {
				chosenCanon = groups[memberGroupIdxs[0]].Canonical
			}
			for _, k := range keys {
				preferred[k] = chosenCanon
			}
			out = append(out, keys)
		}
	}

	// 兜底保留：未被提及也未被 drop 的原始组原样保留。
	for gi := range groups {
		if droppedGroup[gi] || usedGroup[gi] {
			continue
		}
		if len(groupNormKeys[gi]) > 0 {
			out = append(out, groupNormKeys[gi])
		}
	}

	if len(out) == 0 {
		return groupsToNormKeys(groups), defaultPreferredCanonicals(groups), nil
	}

	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out, preferred, nil
}
