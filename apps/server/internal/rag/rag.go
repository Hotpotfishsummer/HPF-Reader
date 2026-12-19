// Package rag 实现「防剧透 AI 问书」与「前情提要」的检索与 prompt 组装。
//
// 全部是纯函数（不碰数据库、不碰网络），便于单测锁死两条核心语义：
//
//  1. **防剧透闸门**（Gate）：只保留读者已经读到的正文；跨过当前位置的那一片按比例截断，
//     绝不多给 LLM 一个字。与人物图谱 GetCharacterGraphByProgress 同一 maxProgress 口径。
//  2. **零依赖检索**（BM25）：中日韩文字按二元组、拉丁文字按单词切词，在内存里打分。
//     不需要 embedding 接口，也不需要 pgvector，普通 postgres:16 部署即可使用。
package rag

import (
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Passage 是检索单元（与 store.Passage / booktext.Passage 同形，避免 rag 依赖 store）。
type Passage struct {
	Index         int
	ChapterIndex  int
	ChapterTitle  string
	ProgressStart float64
	ProgressEnd   float64
	Text          string
}

// progressEpsilon 吸收客户端 toFixed(4) 与服务端 REAL 精度误差。
const progressEpsilon = 1e-5

// Gate 是防剧透闸门：只保留 ProgressStart <= maxProgress 的片段，
// 并把「横跨当前位置」的那一片按 rune 比例截断到当前位置。
//
// 输入需按 Index 升序；输出保持顺序。maxProgress 会被钳到 [0, 1]。
func Gate(ps []Passage, maxProgress float64) []Passage {
	if maxProgress < 0 {
		maxProgress = 0
	}
	if maxProgress > 1 {
		maxProgress = 1
	}
	out := make([]Passage, 0, len(ps))
	for _, p := range ps {
		if p.ProgressStart > maxProgress+progressEpsilon {
			continue
		}
		if p.ProgressEnd > maxProgress+progressEpsilon {
			span := p.ProgressEnd - p.ProgressStart
			if span <= 0 {
				continue
			}
			ratio := (maxProgress - p.ProgressStart) / span
			runes := []rune(p.Text)
			keep := int(math.Floor(float64(len(runes))*ratio + 1e-9))
			if keep <= 0 {
				continue
			}
			if keep < len(runes) {
				p.Text = string(runes[:keep])
			}
			p.ProgressEnd = maxProgress
		}
		out = append(out, p)
	}
	return out
}

// ---------- 切词 ----------

// stopTerms 是问句里高频但无检索价值的词（IDF 也会压低它们，这里只是去掉最吵的那批）。
var stopTerms = map[string]bool{
	"什么": true, "为什": true, "怎么": true, "怎样": true, "哪里": true, "哪个": true,
	"是谁": true, "谁是": true, "一下": true, "这个": true, "那个": true, "没有": true,
	"之前": true, "前面": true, "后来": true, "时候": true, "现在": true, "他们": true,
	"我们": true, "你们": true, "一个": true, "的是": true, "了吗": true, "是什": true,
	"the": true, "and": true, "who": true, "what": true, "why": true, "how": true,
	"was": true, "were": true, "is": true, "are": true, "did": true, "does": true,
	"of": true, "to": true, "in": true, "a": true, "an": true, "he": true, "she": true,
	"his": true, "her": true, "it": true, "that": true, "this": true, "with": true,
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

// Tokenize 把文本切成检索词：
//   - 中日韩连续字符串 → 二元组（长度为 1 时保留单字），人名/地名通常 2~3 字，二元组召回最稳；
//   - 拉丁字母/数字 → 小写单词；
//   - 其它符号作为分隔符。
func Tokenize(s string) []string {
	var (
		out  []string
		word []rune
		cjk  []rune
	)
	flushWord := func() {
		if len(word) > 0 {
			w := strings.ToLower(string(word))
			if !stopTerms[w] && (len(word) > 1 || unicode.IsDigit(word[0])) {
				out = append(out, w)
			}
			word = word[:0]
		}
	}
	flushCJK := func() {
		switch {
		case len(cjk) == 1:
			out = append(out, string(cjk))
		case len(cjk) > 1:
			for i := 0; i+1 < len(cjk); i++ {
				t := string(cjk[i : i+2])
				if !stopTerms[t] {
					out = append(out, t)
				}
			}
		}
		cjk = cjk[:0]
	}
	for _, r := range s {
		switch {
		case isCJK(r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			word = append(word, unicode.ToLower(r))
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	return out
}

// ---------- BM25 ----------

// Hit 是一条检索命中。
type Hit struct {
	Passage Passage
	Score   float64
}

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// Search 用 BM25 在（已过闸门的）片段里检索 query，返回得分最高的 k 条（得分 > 0）。
// 同分时按出现顺序（更早的片段优先：人物首次登场往往最能回答「他是谁」）。
func Search(ps []Passage, query string, k int) []Hit {
	if k <= 0 || len(ps) == 0 {
		return nil
	}
	qTerms := uniq(Tokenize(query))
	if len(qTerms) == 0 {
		return nil
	}
	qSet := make(map[string]bool, len(qTerms))
	for _, t := range qTerms {
		qSet[t] = true
	}

	// 只统计查询词的 tf/df，避免为整本书建完整倒排表。
	tfs := make([]map[string]int, len(ps))
	lens := make([]int, len(ps))
	df := make(map[string]int, len(qTerms))
	totalLen := 0
	for i, p := range ps {
		toks := Tokenize(p.Text)
		lens[i] = len(toks)
		totalLen += len(toks)
		var tf map[string]int
		for _, t := range toks {
			if !qSet[t] {
				continue
			}
			if tf == nil {
				tf = make(map[string]int)
			}
			tf[t]++
		}
		tfs[i] = tf
		for t := range tf {
			df[t]++
		}
	}
	n := float64(len(ps))
	avgLen := float64(totalLen) / n
	if avgLen <= 0 {
		avgLen = 1
	}

	hits := make([]Hit, 0, len(ps))
	for i, tf := range tfs {
		if len(tf) == 0 {
			continue
		}
		score := 0.0
		for _, t := range qTerms {
			f := float64(tf[t])
			if f == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[t])+0.5)/(float64(df[t])+0.5))
			norm := f * (bm25K1 + 1) / (f + bm25K1*(1-bm25B+bm25B*float64(lens[i])/avgLen))
			score += idf * norm
		}
		if score > 0 {
			hits = append(hits, Hit{Passage: ps[i], Score: score})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].Score > hits[b].Score })
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits
}

func uniq(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := in[:0:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---------- 组装上下文 ----------

// SelectContext 组合最终交给 LLM 的片段：BM25 命中 + 当前位置之前最近的 recent 片段
// （回答「刚才那个人是谁」这类指代问题），去重后按书中顺序排列，并受 budgetRunes 约束。
//
// 预算优先保留检索命中（按得分），其次是最近片段。
func SelectContext(gated []Passage, hits []Hit, recent int, budgetRunes int) []Passage {
	if budgetRunes <= 0 {
		budgetRunes = 6000
	}
	chosen := make(map[int]Passage)
	used := 0
	add := func(p Passage) bool {
		if _, ok := chosen[p.Index]; ok {
			return true
		}
		n := utf8.RuneCountInString(p.Text)
		if used+n > budgetRunes && len(chosen) > 0 {
			return false
		}
		chosen[p.Index] = p
		used += n
		return true
	}
	for _, h := range hits {
		if !add(h.Passage) {
			break
		}
	}
	for i := len(gated) - 1; i >= 0 && recent > 0; i-- {
		recent--
		if !add(gated[i]) {
			break
		}
	}
	out := make([]Passage, 0, len(chosen))
	for _, p := range chosen {
		out = append(out, p)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Index < out[b].Index })
	return out
}

// RecapWindow 选出前情提要的素材：当前位置之前最近 chapters 章（且不早于 maxProgress-maxSpan），
// 总字数超出 budgetRunes 时均匀抽样并保证保留最后 3 片（离当前位置最近的情节最重要）。
//
// 返回素材与窗口起点进度（用于查询该区间的活跃人物）。
func RecapWindow(gated []Passage, chapters int, maxSpan float64, budgetRunes int) ([]Passage, float64) {
	if len(gated) == 0 {
		return nil, 0
	}
	if chapters <= 0 {
		chapters = 3
	}
	if budgetRunes <= 0 {
		budgetRunes = 5000
	}
	last := gated[len(gated)-1]
	floor := last.ProgressEnd - maxSpan
	if maxSpan <= 0 {
		floor = 0
	}

	start := len(gated) - 1
	seenCh := map[int]bool{last.ChapterIndex: true}
	for i := len(gated) - 1; i >= 0; i-- {
		p := gated[i]
		if !seenCh[p.ChapterIndex] {
			if len(seenCh) >= chapters {
				break
			}
			seenCh[p.ChapterIndex] = true
		}
		if p.ProgressStart < floor && i < len(gated)-1 {
			break
		}
		start = i
	}
	window := gated[start:]

	total := 0
	for _, p := range window {
		total += utf8.RuneCountInString(p.Text)
	}
	if total <= budgetRunes {
		return append([]Passage(nil), window...), window[0].ProgressStart
	}

	// 抽样：保留最后 3 片，剩余预算均匀撒在更早的片段上。
	tailN := 3
	if tailN > len(window) {
		tailN = len(window)
	}
	tail := window[len(window)-tailN:]
	head := window[:len(window)-tailN]
	used := 0
	for _, p := range tail {
		used += utf8.RuneCountInString(p.Text)
	}
	var picked []Passage
	if remain := budgetRunes - used; remain > 0 && len(head) > 0 {
		avg := 1
		hTotal := 0
		for _, p := range head {
			hTotal += utf8.RuneCountInString(p.Text)
		}
		avg = hTotal / len(head)
		if avg < 1 {
			avg = 1
		}
		want := remain / avg
		if want > len(head) {
			want = len(head)
		}
		if want > 0 {
			step := float64(len(head)) / float64(want)
			for i := 0; i < want; i++ {
				picked = append(picked, head[int(float64(i)*step)])
			}
		}
	}
	picked = append(picked, tail...)
	return picked, window[0].ProgressStart
}
