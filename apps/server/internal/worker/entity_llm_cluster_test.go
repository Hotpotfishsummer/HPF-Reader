package worker

import (
	"testing"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
)

func TestApplyLLMEntityClusterMergesAliasesAndDropsNoise(t *testing.T) {
	groups := []normalize.Group{
		{Canonical: "安娜", Members: []normalize.Form{{Surface: "安娜", Count: 50}}},
		{Canonical: "安娜塔希", Members: []normalize.Form{{Surface: "安娜塔希", Count: 5}, {Surface: "安娜塔希娅", Count: 12}}},
		{Canonical: "anastasia steele", Members: []normalize.Form{{Surface: "anastasia steele", Count: 3}}},
		{Canonical: "克里斯钦", Members: []normalize.Form{{Surface: "克里斯钦", Count: 40}}},
		{Canonical: "格雷", Members: []normalize.Form{{Surface: "格雷", Count: 15}}},
		{Canonical: "童子军", Members: []normalize.Form{{Surface: "童子军", Count: 1}}},
		{Canonical: "泰勒", Members: []normalize.Form{{Surface: "泰勒", Count: 10}}},
	}

	raw := `{
		"entities": [
			{"canonical": "安娜", "aliases": ["安娜", "安娜塔希", "anastasia steele"]},
			{"canonical": "克里斯钦", "aliases": ["克里斯钦", "格雷"]}
		],
		"drop": ["童子军"]
	}`

	out, err := applyLLMEntityCluster(raw, groups)
	if err != nil {
		t.Fatalf("applyLLMEntityCluster error: %v", err)
	}

	// 应有 3 组：安娜(4个key)、克里斯钦(2个key)、泰勒(兜底保留1个key)；童子军被丢弃。
	if len(out) != 3 {
		t.Fatalf("len(out) = %d, want 3: %+v", len(out), out)
	}
	if out[0][0] != "安娜" || len(out[0]) != 4 {
		t.Errorf("first group = %+v, want canonical 安娜 with 4 members", out[0])
	}
	if out[1][0] != "克里斯钦" || len(out[1]) != 2 {
		t.Errorf("second group = %+v, want canonical 克里斯钦 with 2 members", out[1])
	}
	if out[2][0] != "泰勒" || len(out[2]) != 1 {
		t.Errorf("third group = %+v, want fallback 泰勒", out[2])
	}
}
