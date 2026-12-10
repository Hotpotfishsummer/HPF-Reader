package worker

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

func TestBuildCandidateEvidenceCardsAndGroupIDAlignment(t *testing.T) {
	groups := []normalize.Group{
		{Canonical: "安娜", Members: []normalize.Form{{Surface: "安娜", Count: 50}}},
		{Canonical: "史迪尔", Members: []normalize.Form{{Surface: "史迪尔", Count: 20}}},
		{Canonical: "安娜塔希", Members: []normalize.Form{{Surface: "安娜塔希", Count: 5}, {Surface: "安娜塔希娅", Count: 12}}},
		{Canonical: "克里斯钦", Members: []normalize.Form{{Surface: "克里斯钦", Count: 40}}},
		{Canonical: "christian grey", Members: []normalize.Form{{Surface: "christian grey", Count: 10}}},
		{Canonical: "童子军", Members: []normalize.Form{{Surface: "童子军", Count: 1}}},
		{Canonical: "泰勒", Members: []normalize.Form{{Surface: "泰勒", Count: 8}}},
	}

	chunks := []store.TranslationChunk{
		{
			ChapterIndex: 1,
			Status:       "done",
			SourceText:   "我叫安娜塔希娅·史迪尔，大家都叫我安娜。\n\n「史迪尔小姐，请坐。」克里斯钦说，泰勒站在门外。",
		},
	}
	mentions := []store.Mention{
		{ChapterIndex: 1, ParaIndex: 0, CharStart: 2, CharEnd: 6, Surface: "安娜塔希娅"},
		{ChapterIndex: 1, ParaIndex: 0, CharStart: 7, CharEnd: 10, Surface: "史迪尔"},
		{ChapterIndex: 1, ParaIndex: 0, CharStart: 16, CharEnd: 18, Surface: "安娜"},
		{ChapterIndex: 1, ParaIndex: 1, CharStart: 1, CharEnd: 4, Surface: "史迪尔"},
		{ChapterIndex: 1, ParaIndex: 1, CharStart: 10, CharEnd: 14, Surface: "克里斯钦"},
		{ChapterIndex: 1, ParaIndex: 1, CharStart: 16, CharEnd: 18, Surface: "泰勒"},
	}
	sameAs := [][]string{
		{"安娜", "安娜塔希娅", "史迪尔"},
		{"安娜", "史迪尔"},
		{"克里斯钦", "christian grey"},
	}

	cards, votes := buildCandidateEvidenceCards(groups, chunks, mentions, sameAs)
	if len(cards) != len(groups) {
		t.Fatalf("len(cards) = %d, want %d", len(cards), len(groups))
	}
	// 安娜(50) 应是 G1，克里斯钦(40) 应是 G2，史迪尔(20) 应是 G3，安娜塔希(17) 应是 G4
	if cards[0].ID != "G1" || cards[0].Canonical != "安娜" {
		t.Fatalf("card[0] = %+v, want G1 安娜", cards[0])
	}
	if len(cards[0].Snippets) == 0 || !strings.Contains(cards[0].Snippets[0], "安娜") {
		t.Errorf("G1 should have context snippet, got %+v", cards[0].Snippets)
	}
	if len(votes) == 0 {
		t.Fatal("expected non-empty same_as votes")
	}

	// 验证按 group_ids 精准合并与 drop_ids 剔除
	// G1=安娜, G2=克里斯钦, G3=史迪尔, G4=安娜塔希, G5=christian grey, G6=泰勒, G7=童子军
	raw := `{
		"entities": [
			{"canonical": "安娜", "group_ids": ["G1", "G3", "G4"], "reason": "自述全名安娜塔希娅·史迪尔"},
			{"canonical": "克里斯钦", "group_ids": ["G2", "G5"], "reason": "中英文同一人"}
		],
		"drop_ids": ["G7"]
	}`

	out, preferred, err := applyLLMEntityCluster(raw, groups, cards)
	if err != nil {
		t.Fatalf("applyLLMEntityCluster error: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("len(out) = %d, want 3: %+v", len(out), out)
	}
	if preferred["史迪尔"] != "安娜" || preferred["christian grey"] != "克里斯钦" {
		t.Errorf("unexpected preferred canonicals: %+v", preferred)
	}
	if out[0][0] != "安娜" || len(out[0]) != 4 {
		t.Errorf("first group = %+v, want canonical 安娜 with 4 keys", out[0])
	}
	if out[1][0] != "克里斯钦" || len(out[1]) != 2 {
		t.Errorf("second group = %+v, want canonical 克里斯钦 with 2 keys", out[1])
	}
	if out[2][0] != "泰勒" || len(out[2]) != 1 {
		t.Errorf("third group = %+v, want fallback 泰勒", out[2])
	}
}

func TestTolerantStringMatrix(t *testing.T) {
	raw := `{"names":["安娜","史迪尔小姐"],"same_as":[[["安娜","史迪尔小姐"]],["克里斯钦",null,123,"格雷先生"],["单人"]]}`
	var ext mentionExtraction
	if err := json.Unmarshal([]byte(raw), &ext); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ext.SameAs) != 2 {
		t.Fatalf("len(SameAs) = %d, want 2: %+v", len(ext.SameAs), ext.SameAs)
	}
	if len(ext.SameAs[0]) != 2 || ext.SameAs[0][0] != "安娜" || ext.SameAs[0][1] != "史迪尔小姐" {
		t.Errorf("SameAs[0] = %+v", ext.SameAs[0])
	}
	if len(ext.SameAs[1]) != 2 || ext.SameAs[1][0] != "克里斯钦" || ext.SameAs[1][1] != "格雷先生" {
		t.Errorf("SameAs[1] = %+v", ext.SameAs[1])
	}
}
