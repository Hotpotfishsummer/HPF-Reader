package booktext

import (
	"strings"
	"unicode/utf8"
)

// 正文段落索引（防剧透 AI 问书 / 前情提要共用）。
//
// 与翻译分块（chunk.go，约 6000 token/块）不同，检索需要**小而准**的片段：
// 块太大，一次检索就塞满上下文窗口，且引用回跳只能定位到「某一大段附近」；
// 块太小，单片缺乏上下文，BM25 与 LLM 都难以判断相关性。约 500 字是常见折中。
//
// 进度口径（关键）：progress 按「全书非空段落的 rune 累计占比」计算，
// 与 worker.buildBookProgressIndex（book_mention.book_progress）完全一致，
// 所以问书与人物图谱共用同一道 maxProgress 防剧透闸门。

// PassageVersion 是切片规则版本：规则变化时必须递增，触发全部书重建索引。
const PassageVersion = "passage-v1"

// TargetPassageRunes 是每片的目标字数（按 rune 计）。
const TargetPassageRunes = 500

// MaxPassageRunes 是单片硬上限：超长段落（整章无分段）会被按句读切开。
const MaxPassageRunes = 900

// Passage 是一个检索单元。
type Passage struct {
	Index         int
	ChapterIndex  int
	ChapterTitle  string
	ProgressStart float64
	ProgressEnd   float64
	Text          string
}

// BuildPassages 把章节切成段落对齐的检索片段，并为每片标注全书进度区间。
//
// 不跨章：片段边界一定落在章节边界上，引用时「第 N 章」才准确。
// targetRunes <= 0 时使用 TargetPassageRunes。
func BuildPassages(chapters []Chapter, targetRunes int) []Passage {
	if targetRunes <= 0 {
		targetRunes = TargetPassageRunes
	}
	maxRunes := MaxPassageRunes
	if maxRunes < targetRunes*2 {
		maxRunes = targetRunes * 2
	}

	// 第一遍：总 rune 数（与 buildBookProgressIndex 同口径：只计非空段落）。
	total := 0
	for _, ch := range chapters {
		for _, p := range ch.Paragraphs {
			if strings.TrimSpace(p) == "" {
				continue
			}
			total += utf8.RuneCountInString(p)
		}
	}
	if total == 0 {
		return nil
	}
	frac := func(pos int) float64 {
		v := float64(pos) / float64(total)
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}

	var (
		out    []Passage
		offset int
	)
	for _, ch := range chapters {
		var (
			cur      []string
			curRunes int
			curStart int
		)
		flush := func() {
			if len(cur) == 0 {
				return
			}
			out = append(out, Passage{
				Index:         len(out),
				ChapterIndex:  ch.Index,
				ChapterTitle:  ch.Title,
				ProgressStart: frac(curStart),
				ProgressEnd:   frac(curStart + curRunes),
				Text:          strings.Join(cur, "\n"),
			})
			cur = nil
			curRunes = 0
		}
		for _, p := range ch.Paragraphs {
			if strings.TrimSpace(p) == "" {
				continue
			}
			pr := utf8.RuneCountInString(p)
			// 超长段落：先收尾当前片，再把它按句读切成多片（进度按片内偏移推进）。
			if pr > maxRunes {
				flush()
				pieceStart := offset
				for _, piece := range splitLongParagraph(p, targetRunes) {
					n := utf8.RuneCountInString(piece)
					out = append(out, Passage{
						Index:         len(out),
						ChapterIndex:  ch.Index,
						ChapterTitle:  ch.Title,
						ProgressStart: frac(pieceStart),
						ProgressEnd:   frac(pieceStart + n),
						Text:          strings.TrimSpace(piece),
					})
					pieceStart += n
				}
				offset += pr
				continue
			}
			if len(cur) > 0 && curRunes+pr > targetRunes {
				flush()
			}
			if len(cur) == 0 {
				curStart = offset
			}
			cur = append(cur, p)
			curRunes += pr
			offset += pr
		}
		flush()
	}
	return out
}

// splitLongParagraph 把超长段落按句末标点切成约 target 字的片段（不丢字）。
func splitLongParagraph(p string, target int) []string {
	var (
		out []string
		b   strings.Builder
		n   int
	)
	for _, r := range p {
		b.WriteRune(r)
		n++
		if n >= target && isSentenceEnd(r) {
			out = append(out, b.String())
			b.Reset()
			n = 0
		} else if n >= target*2 {
			// 找不到句读的极端情况：硬切，避免单片无限增长。
			out = append(out, b.String())
			b.Reset()
			n = 0
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func isSentenceEnd(r rune) bool {
	switch r {
	case '。', '！', '？', '…', '.', '!', '?', '；', ';', '”', '」':
		return true
	}
	return false
}
