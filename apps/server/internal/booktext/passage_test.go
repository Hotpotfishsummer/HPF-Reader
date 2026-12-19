package booktext

import (
	"strings"
	"testing"
)

func TestBuildPassages_BoundariesAndProgress(t *testing.T) {
	chapters := []Chapter{
		{
			Index:      0,
			Title:      "第一章",
			Paragraphs: []string{"林清风走进山谷。", "   ", "他在溪边拾起一块玉佩。"},
		},
		{
			Index:      1,
			Title:      "第二章",
			Paragraphs: []string{"夜幕降临，山谷起了大雾。", "远处传来马蹄声。"},
		},
	}

	ps := BuildPassages(chapters, 100)
	if len(ps) != 2 {
		t.Fatalf("expected 2 passages (one per chapter), got %d", len(ps))
	}
	if ps[0].ChapterIndex != 0 || ps[0].ChapterTitle != "第一章" {
		t.Fatalf("unexpected passage 0 chapter: %+v", ps[0])
	}
	if ps[1].ChapterIndex != 1 || ps[1].ChapterTitle != "第二章" {
		t.Fatalf("unexpected passage 1 chapter: %+v", ps[1])
	}
	if ps[0].ProgressStart != 0 {
		t.Fatalf("expected passage 0 start 0, got %v", ps[0].ProgressStart)
	}
	if ps[0].ProgressEnd <= 0 || ps[0].ProgressEnd >= 1 {
		t.Fatalf("expected passage 0 end in (0,1), got %v", ps[0].ProgressEnd)
	}
	if ps[1].ProgressStart != ps[0].ProgressEnd {
		t.Fatalf("expected contiguous progress: %v vs %v", ps[0].ProgressEnd, ps[1].ProgressStart)
	}
	if ps[1].ProgressEnd != 1 {
		t.Fatalf("expected last passage end 1, got %v", ps[1].ProgressEnd)
	}
}

func TestBuildPassages_SplitsLongParagraph(t *testing.T) {
	sentence := "这是一段很长的正文句子用于测试超长段落切分。"
	longPara := strings.Repeat(sentence, 80) // ~1760 runes > MaxPassageRunes(900)
	ps := BuildPassages([]Chapter{{Index: 0, Title: "长章", Paragraphs: []string{longPara}}}, 500)
	if len(ps) < 2 {
		t.Fatalf("expected long paragraph to split into >=2 passages, got %d", len(ps))
	}
	var joined strings.Builder
	for i, p := range ps {
		if i > 0 && p.ProgressStart < ps[i-1].ProgressEnd-1e-9 {
			t.Fatalf("non-monotonic progress at %d: %v < %v", i, p.ProgressStart, ps[i-1].ProgressEnd)
		}
		joined.WriteString(p.Text)
	}
	if joined.String() != longPara {
		t.Fatalf("split dropped or altered text: len %d vs %d", len(joined.String()), len(longPara))
	}
}
