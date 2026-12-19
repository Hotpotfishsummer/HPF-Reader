package worker

import (
	"context"
	"fmt"
	"sort"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// 共现边的置信度模型（零 LLM，纯计数）：
//
// 共现边回答的问题只有一个：「这两个人在同一章里一起出现过吗？」
// 它不是语义关系（不知道他们是敌是友），所以契约把它定为 confidence < 0.5
// 的弱边（openapi.yaml：「<0.5 仅共现，默认不展示」）。
//
// 计分规则：基础 0.2 + 每次额外同章共现 +0.04 + 每章近距共现（段落差 ≤ 2）+0.03，封顶 0.45。
// 为什么封顶 0.45 而不是 0.5：共现次数再多也不能跨过「推测」门槛——
// 跨过去就意味着「我们认为他们有关系」，而这恰恰是共现计算**不能**断言的事
// （同章出现可能只是场景描写里同时提到）。把语义判断留给二期的 LLM 关系抽取。
const (
	cooccurBaseConfidence = 0.2
	cooccurStepConfidence = 0.04
	cooccurNearBonus      = 0.03
	cooccurNearParaWindow = 2
	cooccurMaxConfidence  = 0.45
)

// cooccurPair 是一对实体在一章里的共现（中间结果）。
type cooccurPair struct {
	a, b string // 实体 id，保证 a < b（无向去重）
}

// runCooccur 在 entity_normalize 完成后计算共现边并整体替换 book_relation 的共现部分。
//
// 算法分两层：
//  1. buildCooccurRelations 是纯函数（mention 列表 → 共现边列表），可单测；
//  2. 本方法只负责「读 mention → 调纯函数 → 整体替换共现边」的 IO 编排。
//
// 为什么按章而不是按段落共现：
// 段落级共现噪声太大（一段里提到两个人不代表任何关系），章节级是
// 「这两个人在这一章的戏里同台」的最小稳定单位。契约的 relType='cooccur'
// 语义就是「同章共现」（见 openapi.yaml CharacterGraphEdge 注释）。
func (w *Worker) runCooccur(ctx context.Context, bookID string) (int, error) {
	mentions, err := w.deps.Store.ListMentions(ctx, bookID)
	if err != nil {
		return 0, fmt.Errorf("list mentions: %w", err)
	}
	relations := buildCooccurRelations(mentions)
	if err := w.deps.Store.ReplaceCooccurRelations(ctx, bookID, relations); err != nil {
		return 0, fmt.Errorf("replace cooccur relations: %w", err)
	}
	return len(relations), nil
}

// buildCooccurRelations 把 mention 列表算成共现边列表（纯函数，零 IO）。
//
// 步骤：
//  1. 按 chapter_index 分组，收集每章出现过的**去重实体集合**
//     （entity_id 为 nil 的 mention 跳过：未归属实体的写法没有节点可挂，
//     参与共现只会产生「幽灵实体」之间的边）；
//  2. 同章实体两两配对（无向，a<b 去重），累计共现次数与首共现章；
//  3. 按共现次数计分（见文件头常量），输出按 (firstChapter, from, to) 排序——
//     同一输入永远产生同一输出，重跑幂等（ReplaceCooccurRelations 整体替换后
//     表内容完全一致，测试也可直接断言）。
func buildCooccurRelations(mentions []store.Mention) []store.Relation {
	// 1. 按章分组：chapter -> entityID -> 本章出现的段落号列表与最早进度。
	type entInChapter struct {
		paras       []int
		minProgress float64
		hasProgress bool
	}
	byChapter := map[int]map[string]*entInChapter{}
	for _, m := range mentions {
		if m.EntityID == nil {
			continue
		}
		perEnt, ok := byChapter[m.ChapterIndex]
		if !ok {
			perEnt = map[string]*entInChapter{}
			byChapter[m.ChapterIndex] = perEnt
		}
		entry, ok := perEnt[*m.EntityID]
		if !ok {
			entry = &entInChapter{minProgress: m.BookProgress, hasProgress: true}
			perEnt[*m.EntityID] = entry
		}
		entry.paras = append(entry.paras, m.ParaIndex)
		if m.BookProgress < entry.minProgress {
			entry.minProgress = m.BookProgress
		}
	}

	// 2. 同章两两配对，累计共现章数、近距共现章数、首共现章与首共现全书进度。
	type acc struct {
		count         int
		nearCount     int
		firstChapter  int
		firstProgress float64
	}
	pairs := map[cooccurPair]*acc{}
	for chapter, perEnt := range byChapter {
		if len(perEnt) < 2 {
			continue // 单人章不产生边
		}
		ids := make([]string, 0, len(perEnt))
		for id := range perEnt {
			ids = append(ids, id)
		}
		sort.Strings(ids) // 排序保证配对无向去重 + 输出确定性
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				p := cooccurPair{a: ids[i], b: ids[j]}
				// 两人首次同章共现时的进度 = 两人中较晚在当前章出场者的进度（此时读者才看到两人同台）。
				pairProg := perEnt[ids[i]].minProgress
				if perEnt[ids[j]].minProgress > pairProg {
					pairProg = perEnt[ids[j]].minProgress
				}
				a, ok := pairs[p]
				if !ok {
					a = &acc{firstChapter: chapter, firstProgress: pairProg}
					pairs[p] = a
				}
				a.count++
				if hasNearParagraph(perEnt[ids[i]].paras, perEnt[ids[j]].paras, cooccurNearParaWindow) {
					a.nearCount++
				}
				if chapter < a.firstChapter {
					a.firstChapter = chapter
				}
				if pairProg < a.firstProgress {
					a.firstProgress = pairProg
				}
			}
		}
	}

	// 3. 计分 + 排序输出。
	relations := make([]store.Relation, 0, len(pairs))
	for p, a := range pairs {
		conf := cooccurBaseConfidence +
			float64(a.count-1)*cooccurStepConfidence +
			float64(a.nearCount)*cooccurNearBonus
		if conf > cooccurMaxConfidence {
			conf = cooccurMaxConfidence
		}
		relations = append(relations, store.Relation{
			FromEntity:    p.a,
			ToEntity:      p.b,
			RelType:       "cooccur",
			Confidence:    conf,
			FirstChapter:  a.firstChapter,
			FirstProgress: a.firstProgress,
			Source:        "cooccur",
		})
	}
	sort.Slice(relations, func(i, j int) bool {
		if relations[i].FirstChapter != relations[j].FirstChapter {
			return relations[i].FirstChapter < relations[j].FirstChapter
		}
		if relations[i].FromEntity != relations[j].FromEntity {
			return relations[i].FromEntity < relations[j].FromEntity
		}
		return relations[i].ToEntity < relations[j].ToEntity
	})
	return relations
}

// hasNearParagraph 判断两个实体在本章是否有段落距离 <= window 的共现。
func hasNearParagraph(psA, psB []int, window int) bool {
	for _, a := range psA {
		for _, b := range psB {
			d := a - b
			if d < 0 {
				d = -d
			}
			if d <= window {
				return true
			}
		}
	}
	return false
}
