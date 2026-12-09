package worker

import (
	"testing"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

func TestParseChapterRelationsWhitelistAndDirection(t *testing.T) {
	roster := []chapterEntityRoster{
		{ID: "e-1", Canonical: "贾宝玉", Aliases: []string{"宝玉"}},
		{ID: "e-2", Canonical: "林黛玉", Aliases: []string{"黛玉"}},
		{ID: "e-3", Canonical: "袭人", Aliases: []string{"花袭人"}},
	}

	raw := "```json\n" + `{
		"relations": [
			{"from": "宝玉", "to": "林黛玉", "rel_type": "romantic", "rel_label": "青梅竹马", "confidence": 0.92, "evidence": "宝玉与黛玉同读西厢"},
			{"from": "贾宝玉", "to": "袭人", "rel_type": "superior", "rel_label": "主仆", "confidence": 0.95, "evidence": "袭人是宝玉的大丫鬟"},
			{"from": "贾宝玉", "to": "路人甲", "rel_type": "ally", "rel_label": "朋友", "confidence": 0.8, "evidence": "幻觉人物应被丢弃"},
			{"from": "贾宝玉", "to": "贾宝玉", "rel_type": "ally", "rel_label": "自恋", "confidence": 0.8, "evidence": "自环应被丢弃"}
		]
	}` + "\n```"

	got, err := parseChapterRelations(raw, 4, roster)
	if err != nil {
		t.Fatalf("parseChapterRelations error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}

	// 1. romantic 是对称关系，应按 ID 排序归一化 (e-1 < e-2)
	r0 := got[0]
	if r0.FromEntity != "e-1" || r0.ToEntity != "e-2" || r0.RelType != "romantic" || r0.RelLabel != "青梅竹马" {
		t.Errorf("unexpected romantic relation: %+v", r0)
	}
	if r0.FirstChapter != 4 || r0.Source != "llm" {
		t.Errorf("unexpected metadata: %+v", r0)
	}

	// 2. superior 是有向关系，保留 from=e-1 (贾宝玉) -> to=e-3 (袭人)
	r1 := got[1]
	if r1.FromEntity != "e-1" || r1.ToEntity != "e-3" || r1.RelType != "superior" || r1.RelLabel != "主仆" {
		t.Errorf("unexpected superior relation: %+v", r1)
	}
}

func TestAggregateChapterRelationsPreservesEarliestChapterAndEvidence(t *testing.T) {
	in := []store.Relation{
		{
			FromEntity: "a", ToEntity: "b", RelType: "ally",
			RelLabel: "同伴", Confidence: 0.80, FirstChapter: 12,
			Evidence: "第12章一起行动", Source: "llm",
		},
		{
			FromEntity: "a", ToEntity: "b", RelType: "ally",
			RelLabel: "挚友", Confidence: 0.90, FirstChapter: 3,
			Evidence: "第3章结为好友", Source: "llm",
		},
	}

	out := aggregateChapterRelations(in)
	if len(out) != 1 {
		t.Fatalf("len(out) = %d, want 1", len(out))
	}
	r := out[0]
	if r.FirstChapter != 3 {
		t.Errorf("FirstChapter = %d, want 3 (earliest for spoiler protection)", r.FirstChapter)
	}
	if r.Evidence != "第3章结为好友" {
		t.Errorf("Evidence = %q, want earliest chapter evidence", r.Evidence)
	}
	if r.RelLabel != "挚友" {
		t.Errorf("RelLabel = %q, want 挚友 (highest confidence label)", r.RelLabel)
	}
	if r.Confidence <= 0.90 {
		t.Errorf("Confidence = %v, want > 0.90 after multi-chapter boost", r.Confidence)
	}
}
