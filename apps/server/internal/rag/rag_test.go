package rag

import (
	"strings"
	"testing"
)

func TestGate_SpoilerFreeTruncation(t *testing.T) {
	ps := []Passage{
		{Index: 0, ChapterIndex: 0, ProgressStart: 0.0, ProgressEnd: 0.4, Text: "前半段已知剧情。"},
		{Index: 1, ChapterIndex: 1, ProgressStart: 0.4, ProgressEnd: 0.8, Text: "AAAAABBBBBCCCCCDDDDD"}, // 20 runes
		{Index: 2, ChapterIndex: 2, ProgressStart: 0.8, ProgressEnd: 1.0, Text: "终极反转剧透：凶手是管家。"},
	}

	// 读到 0.6：第 0 片完整保留，第 1 片截断到一半（前 10 字），第 2 片完全丢弃。
	gated := Gate(ps, 0.6)
	if len(gated) != 2 {
		t.Fatalf("expected 2 gated passages, got %d", len(gated))
	}
	if gated[0].Text != ps[0].Text {
		t.Fatalf("passage 0 should be intact, got %q", gated[0].Text)
	}
	if gated[1].Text != "AAAAABBBBB" {
		t.Fatalf("passage 1 should be truncated to half, got %q", gated[1].Text)
	}
	if strings.Contains(gated[1].Text, "C") || strings.Contains(gated[1].Text, "D") {
		t.Fatalf("spoiler leaked in truncated passage: %q", gated[1].Text)
	}
	for _, p := range gated {
		if strings.Contains(p.Text, "凶手") {
			t.Fatalf("future passage leaked: %+v", p)
		}
	}
}

func TestSearch_BM25ChineseAndEnglish(t *testing.T) {
	ps := []Passage{
		{Index: 0, ChapterIndex: 0, Text: "清晨的阳光洒在集市上，商贩们叫卖着新鲜的蔬果。"},
		{Index: 1, ChapterIndex: 1, Text: "顾沉舟从怀里掏出半块青铜罗盘，低声提起十年前的沉船旧案。"},
		{Index: 2, ChapterIndex: 2, Text: "Elizabeth Bennet walked across the muddy fields toward Netherfield Park."},
	}

	zhHits := Search(ps, "顾沉舟的青铜罗盘是什么来历？", 3)
	if len(zhHits) == 0 || zhHits[0].Passage.Index != 1 {
		t.Fatalf("expected passage 1 top hit for zh query, got %+v", zhHits)
	}

	enHits := Search(ps, "Where did Elizabeth Bennet walk?", 3)
	if len(enHits) == 0 || enHits[0].Passage.Index != 2 {
		t.Fatalf("expected passage 2 top hit for en query, got %+v", enHits)
	}
}

func TestRecapWindow_RespectsChaptersAndBudget(t *testing.T) {
	var ps []Passage
	for i := 0; i < 12; i++ {
		ps = append(ps, Passage{
			Index:         i,
			ChapterIndex:  i / 2, // 6 chapters, 2 passages each
			ProgressStart: float64(i) / 12.0,
			ProgressEnd:   float64(i+1) / 12.0,
			Text:          strings.Repeat("甲乙丙丁戊", 40), // 200 runes each
		})
	}
	window, from := RecapWindow(ps, 3, 0.5, 900)
	if len(window) == 0 {
		t.Fatal("expected non-empty recap window")
	}
	// 最后 3 片必须保留（index 9, 10, 11）。
	last3 := window[len(window)-3:]
	if last3[0].Index != 9 || last3[1].Index != 10 || last3[2].Index != 11 {
		t.Fatalf("expected last 3 passages preserved, got %+v", last3)
	}
	// 不得包含超过最近 3 章（chapter 3,4,5）之前的章节。
	for _, p := range window {
		if p.ChapterIndex < 3 {
			t.Fatalf("unexpected older chapter %d in 3-chapter window", p.ChapterIndex)
		}
	}
	if from < float64(6)/12.0-1e-6 {
		t.Fatalf("unexpected window start progress: %v", from)
	}
}

func TestPrompts_IncludeRulesAndCitations(t *testing.T) {
	sys := AskSystemPrompt("三体", 42, "zh-CN")
	if !strings.Contains(sys, "42%") || !strings.Contains(sys, "NEVER reveal") {
		t.Fatalf("unexpected ask system prompt: %s", sys)
	}
	msg := BuildAskMessage(
		[]Passage{{Index: 0, ChapterIndex: 0, ChapterTitle: "科学边界", ProgressStart: 0.1, Text: "汪淼看到了倒计时。"}},
		[]Turn{{Role: "user", Content: "汪淼是谁？"}},
		"倒计时是怎么回事？",
	)
	if !strings.Contains(msg, "[1] (科学边界") || !strings.Contains(msg, "Question: 倒计时是怎么回事？") {
		t.Fatalf("unexpected ask message: %s", msg)
	}

	rMsg := BuildRecapMessage(
		[]Passage{{Index: 0, ChapterIndex: 0, ChapterTitle: "第一章", Text: "故事开始。"}},
		[]string{"汪淼", "史强"},
	)
	if !strings.Contains(rMsg, "汪淼, 史强") {
		t.Fatalf("recap message missing active characters: %s", rMsg)
	}
}
