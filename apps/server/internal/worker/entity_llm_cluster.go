package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/ai"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

type llmEntityClusterResponse struct {
	Entities []struct {
		Canonical string   `json:"canonical"`
		Aliases   []string `json:"aliases"`
	} `json:"entities"`
	Drop []string `json:"drop"`
}

// mergeGroupsWithLLM 在确定性预聚类后，用一次带思考模式的全局 LLM 调用完成：
//  1. 跨语言/姓与名/昵称/粘连错字的语义合并（如「安娜」「安娜塔希娅」「史迪尔」「anastasia steele」→「安娜」）；
//  2. 明显非人物噪音/文学典故的剔除（如「童子军」「黛丝姑娘」）。
//
// 全书仅调用 1 次（输入仅几十~百余个人名，约 300~800 tokens），耗时仅数秒；
// 若上游不可用或解析失败，自动回退为原始确定性聚类结果，保证主流程稳健。
func (w *Worker) mergeGroupsWithLLM(
	ctx context.Context,
	job store.AIJob,
	opts entityNormalizeOptions,
	groups []normalize.Group,
) [][]string {
	if len(groups) < 2 || w.deps.Translator == nil || w.deps.Translator.Name() == "fake" {
		return groupsToNormKeys(groups)
	}

	log := w.deps.Logger.With("job_id", job.ID, "book_id", *job.BookID)
	prompt := buildEntityClusterPrompt()
	input := formatCandidateGroupsForLLM(groups)

	if err := w.checkGlobalBudget(ctx); err != nil {
		log.Warn("skipping LLM entity cluster due to global budget", "error", err)
		return groupsToNormKeys(groups)
	}
	reserve := int64(ai.EstimateTokens(prompt)+ai.EstimateTokens(input)) + 1024
	if _, err := w.deps.Store.Reserve(ctx, job.UserID, reserve); err != nil {
		log.Warn("skipping LLM entity cluster due to quota", "error", err)
		return groupsToNormKeys(groups)
	}

	req := ai.TranslateRequest{
		Text:                 input,
		Model:                opts.Model,
		SystemPromptOverride: prompt,
		// 全局人名归一化全书仅调 1 次，刻意开启思考模式（DisableThinking: false）以保证合并准确率。
		DisableThinking: false,
		JSONMode:        true,
	}

	started := time.Now()
	raw, usage, err := w.callStreamWith429Retry(ctx, req)
	w.settleEntityChunk(ctx, job, store.TranslationChunk{ChunkIndex: -1}, reserve, usage, err)
	if err != nil {
		log.Warn("LLM entity cluster failed; falling back to deterministic groups",
			"error", err, "elapsed", time.Since(started).String())
		return groupsToNormKeys(groups)
	}

	merged, parseErr := applyLLMEntityCluster(raw, groups)
	if parseErr != nil {
		log.Warn("LLM entity cluster JSON invalid; falling back to deterministic groups",
			"error", parseErr)
		return groupsToNormKeys(groups)
	}

	log.Info("LLM entity cluster finished",
		"before_groups", len(groups), "after_groups", len(merged),
		"elapsed", time.Since(started).String())
	return merged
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

func formatCandidateGroupsForLLM(groups []normalize.Group) string {
	var b strings.Builder
	b.WriteString("Candidate character groups (surface forms & mention counts):\n")
	for _, g := range groups {
		total := 0
		forms := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			total += m.Count
			forms = append(forms, m.Surface)
		}
		fmt.Fprintf(&b, "- %s (count=%d, forms=%s)\n", g.Canonical, total, strings.Join(forms, ", "))
	}
	return b.String()
}

func buildEntityClusterPrompt() string {
	var b strings.Builder
	b.WriteString("You are a literary character-name normalization engine.\n")
	b.WriteString("You will receive a list of candidate character name groups extracted from a novel.\n")
	b.WriteString("Your job is to:\n")
	b.WriteString("1. MERGE groups/forms that clearly refer to the SAME character (e.g. first name vs last name vs full name, Chinese transliteration vs English original name, nicknames, or minor boundary typos like a trailing stray character; for example: \"安娜\", \"安娜塔希娅\", \"安娜 史迪尔\", \"anastasia steele\" -> \"安娜\"; \"克里斯钦\", \"克里斯钦 格雷\", \"christian grey\" -> \"克里斯钦\"; \"凯特\", \"凯瑟琳\", \"凯瑟琳 卡凡纳\" -> \"凯特\").\n")
	b.WriteString("2. Pick the most natural, recognizable primary name in the book's language as \"canonical\" (usually the most frequent short/full name, e.g. \"安娜\", \"克里斯钦\", \"凯特\").\n")
	b.WriteString("3. Put obvious non-character nouns (e.g. \"童子军\", generic roles) or real-world literary/historical references that are not story characters (e.g. \"黛丝姑娘\") into \"drop\".\n")
	b.WriteString("4. NEVER merge two distinct characters (e.g. siblings/parents sharing a surname unless only one character has that surname).\n")
	b.WriteString("Output ONLY a JSON object, no markdown fences or explanations.\n")
	b.WriteString("Schema: {\"entities\":[{\"canonical\":\"<primary name>\",\"aliases\":[\"<form1>\",\"<form2>\"]}],\"drop\":[\"<noise_form>\"]}\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Every form in \"aliases\" and \"drop\" must come from the candidate forms provided.\n")
	b.WriteString("- Include \"canonical\" inside its own \"aliases\" list (or ensure it is one of the group's forms).\n")
	return b.String()
}

// applyLLMEntityCluster 把 LLM 返回的合并/去噪方案应用到候选组，生成给 RebuildEntities 的 [][]string。
//
// 安全保证：
//   - 每组第一个元素必须是 chosen canonical 的 NormKey（RebuildEntities 以首元素作展示名）；
//   - 每个输入 NormKey 最多只归属一个组（防止同一写法同时出现在两个实体里）；
//   - LLM 遗漏的合法候选组原样保留（不因漏写而丢人物），仅明确列入 drop 的噪音组被剔除。
func applyLLMEntityCluster(raw string, groups []normalize.Group) ([][]string, error) {
	cleaned := extractJSONObject(stripCodeFence(raw))
	var parsed llmEntityClusterResponse
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Entities) == 0 && len(parsed.Drop) == 0 {
		return nil, fmt.Errorf("empty entity cluster response")
	}

	// 建立 normKey -> 所属原始 Group 的全部 normKeys 映射。
	keyToGroupKeys := map[string][]string{}
	allInputKeys := make([]string, 0, len(groups)*2)
	for _, g := range groups {
		var gKeys []string
		for _, m := range g.Members {
			nk := normalize.Normalize(m.Surface).NormKey
			if nk != "" {
				gKeys = append(gKeys, nk)
			}
		}
		for _, k := range gKeys {
			keyToGroupKeys[k] = gKeys
			allInputKeys = append(allInputKeys, k)
		}
	}

	dropped := map[string]struct{}{}
	for _, d := range parsed.Drop {
		nk := normalize.Normalize(d).NormKey
		if nk != "" {
			dropped[nk] = struct{}{}
		}
	}

	assigned := map[string]struct{}{}
	var out [][]string

	for _, ent := range parsed.Entities {
		canonKey := normalize.Normalize(ent.Canonical).NormKey
		var keys []string
		seenInEnt := map[string]struct{}{}
		addKey := func(k string) {
			if k == "" {
				return
			}
			if _, isDrop := dropped[k]; isDrop {
				return
			}
			if _, used := assigned[k]; used {
				return
			}
			if _, dup := seenInEnt[k]; dup {
				return
			}
			seenInEnt[k] = struct{}{}
			keys = append(keys, k)
		}

		// 若 canonical 本身就是候选 key 之一，放首位让 RebuildEntities 选用它作为展示名。
		if _, exists := keyToGroupKeys[canonKey]; exists {
			addKey(canonKey)
		}
		for _, a := range ent.Aliases {
			ak := normalize.Normalize(a).NormKey
			addKey(ak)
			// 如果某个 alias 属于原始预聚类组，把同组其它变体也带上，避免分裂。
			for _, gk := range keyToGroupKeys[ak] {
				addKey(gk)
			}
		}
		if len(keys) > 0 {
			for _, k := range keys {
				assigned[k] = struct{}{}
			}
			out = append(out, keys)
		}
	}

	// 兜底保留：未被 LLM 提及也未被 drop 的原始组原样保留。
	for _, g := range groups {
		var keys []string
		for _, m := range g.Members {
			nk := normalize.Normalize(m.Surface).NormKey
			if nk == "" {
				continue
			}
			if _, isDrop := dropped[nk]; isDrop {
				continue
			}
			if _, used := assigned[nk]; used {
				continue
			}
			assigned[nk] = struct{}{}
			keys = append(keys, nk)
		}
		if len(keys) > 0 {
			out = append(out, keys)
		}
	}

	// 若全部被丢弃导致为空，退回原始组。
	if len(out) == 0 {
		return groupsToNormKeys(groups), nil
	}

	// 确定性排序：保持输出稳定。
	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out, nil
}
