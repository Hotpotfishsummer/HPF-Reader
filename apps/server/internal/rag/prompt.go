package rag

import (
	"fmt"
	"strings"
)

// Turn 是一轮历史对话（只带最近几轮，控制上下文长度）。
type Turn struct {
	Role    string // user | assistant
	Content string
}

// Source 是发给客户端、也写进 prompt 的编号引用。
type Source struct {
	N             int     `json:"n"`
	PassageIndex  int     `json:"passageIndex"`
	ChapterIndex  int     `json:"chapterIndex"`
	ChapterTitle  string  `json:"chapterTitle"`
	ProgressStart float64 `json:"progressStart"`
	ProgressEnd   float64 `json:"progressEnd"`
	Snippet       string  `json:"snippet"`
}

// ToSources 给上下文片段编号（从 1 开始），并生成用于 UI 展示的摘录。
func ToSources(ps []Passage) []Source {
	out := make([]Source, len(ps))
	for i, p := range ps {
		out[i] = Source{
			N:             i + 1,
			PassageIndex:  p.Index,
			ChapterIndex:  p.ChapterIndex,
			ChapterTitle:  p.ChapterTitle,
			ProgressStart: p.ProgressStart,
			ProgressEnd:   p.ProgressEnd,
			Snippet:       snippet(p.Text, 120),
		}
	}
	return out
}

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func langName(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch {
	case strings.HasPrefix(l, "en"):
		return "English"
	case strings.HasPrefix(l, "ja"):
		return "Japanese"
	case l == "" || strings.HasPrefix(l, "zh"):
		return "Simplified Chinese"
	default:
		return lang
	}
}

// AskSystemPrompt 是问书的 system prompt。
//
// 防剧透写进 prompt 是第二道闸门（第一道是 Gate 只给已读正文）：
// 模型可能「本来就读过这本名著」，必须明确禁止它用自己的知识补全后文。
func AskSystemPrompt(bookTitle string, progressPct int, lang string) string {
	var b strings.Builder
	b.WriteString("You are a spoiler-free reading companion inside an e-book reader.\n")
	if bookTitle != "" {
		fmt.Fprintf(&b, "Book: %q. ", bookTitle)
	}
	fmt.Fprintf(&b, "The reader has read about %d%% of the book.\n", progressPct)
	b.WriteString("Rules (strict):\n")
	b.WriteString("1. Answer ONLY from the numbered excerpts provided, which come from the part the reader has already read.\n")
	b.WriteString("2. NEVER reveal, hint at, or speculate about anything that happens later in the book, even if you know this book. If the excerpts do not contain the answer, say that it has not been covered in what the reader has read so far.\n")
	b.WriteString("3. Cite excerpts inline with their numbers in square brackets, e.g. [1] or [2][3]. Do not invent citation numbers.\n")
	b.WriteString("4. Be concise: usually 2-6 sentences. Use plain Markdown, no headings.\n")
	fmt.Fprintf(&b, "5. Reply in %s.\n", langName(lang))
	return b.String()
}

// BuildAskMessage 把引用片段、最近对话与问题拼成单条 user 消息。
func BuildAskMessage(ctx []Passage, history []Turn, question string) string {
	var b strings.Builder
	b.WriteString("Excerpts from the part already read:\n\n")
	if len(ctx) == 0 {
		b.WriteString("(no relevant excerpts found)\n\n")
	}
	for i, p := range ctx {
		title := p.ChapterTitle
		if title == "" {
			title = fmt.Sprintf("Chapter %d", p.ChapterIndex+1)
		}
		fmt.Fprintf(&b, "[%d] (%s, at %.0f%%)\n%s\n\n", i+1, title, p.ProgressStart*100, strings.TrimSpace(p.Text))
	}
	if len(history) > 0 {
		b.WriteString("Recent conversation:\n")
		for _, t := range history {
			role := "Reader"
			if t.Role == "assistant" {
				role = "Assistant"
			}
			fmt.Fprintf(&b, "%s: %s\n", role, strings.TrimSpace(t.Content))
		}
		b.WriteString("\n")
	}
	b.WriteString("Question: ")
	b.WriteString(strings.TrimSpace(question))
	return b.String()
}

// RecapSystemPrompt 是前情提要的 system prompt。
func RecapSystemPrompt(bookTitle string, lang string) string {
	var b strings.Builder
	b.WriteString("You write a short \"Previously on...\" recap for a reader returning to a book after a break.\n")
	if bookTitle != "" {
		fmt.Fprintf(&b, "Book: %q.\n", bookTitle)
	}
	b.WriteString("Rules (strict):\n")
	b.WriteString("1. Use ONLY the excerpts provided (the most recent part the reader has read). They are in reading order and may be sampled.\n")
	b.WriteString("2. NEVER mention or hint at anything beyond the last excerpt, even if you know this book.\n")
	b.WriteString("3. Output Markdown: one short paragraph (at most ~120 words / 200 Chinese characters) recalling where the story stands, ending at the reader's current position; then up to 3 bullet points of open threads worth remembering. No headings.\n")
	b.WriteString("4. Mention the listed active characters by name when relevant, so the reader remembers who they are.\n")
	fmt.Fprintf(&b, "5. Reply in %s. It should be readable in about 10 seconds.\n", langName(lang))
	return b.String()
}

// BuildRecapMessage 拼前情提要的 user 消息。
func BuildRecapMessage(window []Passage, characters []string) string {
	var b strings.Builder
	if len(characters) > 0 {
		b.WriteString("Recently active characters: ")
		b.WriteString(strings.Join(characters, ", "))
		b.WriteString("\n\n")
	}
	b.WriteString("Recent excerpts (in order):\n\n")
	for _, p := range window {
		title := p.ChapterTitle
		if title == "" {
			title = fmt.Sprintf("Chapter %d", p.ChapterIndex+1)
		}
		fmt.Fprintf(&b, "(%s)\n%s\n\n", title, strings.TrimSpace(p.Text))
	}
	b.WriteString("Write the recap now.")
	return b.String()
}
