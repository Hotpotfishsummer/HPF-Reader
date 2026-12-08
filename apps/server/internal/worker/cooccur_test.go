package worker

import (
	"testing"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// TestBuildCooccurRelationsPairsSameChapter 验证共现计算的核心语义：
// 同章出现的实体两两配对成边，不同章的不配对。
//
// 这是「同章共现」契约语义（relType='cooccur'）的地基：
// 若配对范围错了（跨章配对或漏配），整张关系图都是错的。
func TestBuildCooccurRelationsPairsSameChapter(t *testing.T) {
	e := func(id string) *string { return &id }
	mentions := []store.Mention{
		// 第 0 章：A、B、C 三人同台 → 3 条边（A-B, A-C, B-C）。
		{EntityID: e("a"), ChapterIndex: 0, Surface: "A"},
		{EntityID: e("b"), ChapterIndex: 0, Surface: "B"},
		{EntityID: e("c"), ChapterIndex: 0, Surface: "C"},
		// 第 1 章：只有 A、D → 1 条边（A-D）。
		{EntityID: e("a"), ChapterIndex: 1, Surface: "A"},
		{EntityID: e("d"), ChapterIndex: 1, Surface: "D"},
		// 第 2 章：只有 B 一人 → 不产生边。
		{EntityID: e("b"), ChapterIndex: 2, Surface: "B"},
	}
	edges := buildCooccurRelations(mentions)
	if len(edges) != 4 {
		t.Fatalf("edges = %d, want 4: %+v", len(edges), edges)
	}
	// 每条边都必须是 cooccur 类型与来源（契约枚举值）。
	for _, e := range edges {
		if e.RelType != "cooccur" {
			t.Errorf("relType = %q, want cooccur", e.RelType)
		}
		if e.Source != "cooccur" {
			t.Errorf("source = %q, want cooccur", e.Source)
		}
	}
	// A-B 边必须存在，且 firstChapter=0（首次共现章）。
	if !hasEdge(edges, "a", "b", 0) {
		t.Errorf("缺 A-B 边（firstChapter=0）: %+v", edges)
	}
	if !hasEdge(edges, "a", "d", 1) {
		t.Errorf("缺 A-D 边（firstChapter=1）: %+v", edges)
	}
	// B 与 D 从未同章 → 不得有边。
	if hasPair(edges, "b", "d") {
		t.Errorf("B-D 跨章不应配对: %+v", edges)
	}
}

// TestBuildCooccurRelationsSkipsUnassignedMention 验证未归属实体的 mention 不参与共现。
//
// entity_id 为 nil 的写法是「疑似人名」（聚类未确认），它们没有节点可挂，
// 参与共现会产生幽灵边。但它们仍留在 mention 表里供章节级统计。
func TestBuildCooccurRelationsSkipsUnassignedMention(t *testing.T) {
	e := func(id string) *string { return &id }
	mentions := []store.Mention{
		{EntityID: e("a"), ChapterIndex: 0, Surface: "A"},
		{EntityID: nil, ChapterIndex: 0, Surface: "某疑似人名"}, // 未归属：跳过
		{EntityID: e("b"), ChapterIndex: 0, Surface: "B"},
	}
	edges := buildCooccurRelations(mentions)
	if len(edges) != 1 {
		t.Fatalf("edges = %d, want 1（疑似 mention 不应产生边）: %+v", len(edges), edges)
	}
	if !hasEdge(edges, "a", "b", 0) {
		t.Errorf("缺 A-B 边: %+v", edges)
	}
}

// TestBuildCooccurRelationsConfidenceCapped 验证置信度模型：
// 基础 0.2，每次额外共现 +0.05，**封顶 0.45**（不跨过契约的「推测」门槛 0.5）。
//
// 为什么封顶是核心承诺：共现次数再多也不能断言「这两人有关系」——
// 同章出现可能只是场景描写。跨过 0.5 会让前端把共现边画成「推测关系」（虚线），
// 这是共现计算无权断言的语义。契约：「<0.5 仅共现」。
func TestBuildCooccurRelationsConfidenceCapped(t *testing.T) {
	e := func(id string) *string { return &id }
	var mentions []store.Mention
	// A 与 B 在 20 章里同台：0.2 + 19*0.05 = 1.15 → 必须封顶 0.45。
	for ch := 0; ch < 20; ch++ {
		mentions = append(mentions,
			store.Mention{EntityID: e("a"), ChapterIndex: ch, Surface: "A"},
			store.Mention{EntityID: e("b"), ChapterIndex: ch, Surface: "B"},
		)
	}
	edges := buildCooccurRelations(mentions)
	if len(edges) != 1 {
		t.Fatalf("edges = %d, want 1", len(edges))
	}
	if edges[0].Confidence != cooccurMaxConfidence {
		t.Errorf("confidence = %v, want 封顶 %v", edges[0].Confidence, cooccurMaxConfidence)
	}
	if edges[0].Confidence >= 0.5 {
		t.Errorf("共现边置信度 %v 跨过了契约的推测门槛 0.5", edges[0].Confidence)
	}
	if edges[0].FirstChapter != 0 {
		t.Errorf("firstChapter = %d, want 0（首次共现章）", edges[0].FirstChapter)
	}
}

// TestBuildCooccurRelationsUndirected 验证边是无向的：
// 同一对实体无论 mention 顺序如何，只产生一条边（a<b 去重）。
func TestBuildCooccurRelationsUndirected(t *testing.T) {
	e := func(id string) *string { return &id }
	mentions := []store.Mention{
		{EntityID: e("z"), ChapterIndex: 0, Surface: "Z"},
		{EntityID: e("a"), ChapterIndex: 0, Surface: "A"},
		{EntityID: e("z"), ChapterIndex: 0, Surface: "Z"}, // 同人同章重复 mention
	}
	edges := buildCooccurRelations(mentions)
	if len(edges) != 1 {
		t.Fatalf("edges = %d, want 1（无向去重 + 同章同人只算一次）: %+v", len(edges), edges)
	}
	// 边的方向必须规范化为 a<z。
	if edges[0].FromEntity != "a" || edges[0].ToEntity != "z" {
		t.Errorf("边方向 = %s->%s, want a->z（规范化）",
			edges[0].FromEntity, edges[0].ToEntity)
	}
}

// TestBuildCooccurRelationsDeterministic 验证输出确定性：
// 同一输入算两次，输出必须完全一致（重跑幂等的地基）。
func TestBuildCooccurRelationsDeterministic(t *testing.T) {
	e := func(id string) *string { return &id }
	mentions := []store.Mention{
		{EntityID: e("c"), ChapterIndex: 1, Surface: "C"},
		{EntityID: e("a"), ChapterIndex: 0, Surface: "A"},
		{EntityID: e("b"), ChapterIndex: 0, Surface: "B"},
		{EntityID: e("a"), ChapterIndex: 1, Surface: "A"},
		{EntityID: e("b"), ChapterIndex: 1, Surface: "B"},
	}
	r1 := buildCooccurRelations(mentions)
	r2 := buildCooccurRelations(mentions)
	if len(r1) != len(r2) {
		t.Fatalf("两次计算边数不同: %d vs %d", len(r1), len(r2))
	}
	for i := range r1 {
		if r1[i].FromEntity != r2[i].FromEntity || r1[i].ToEntity != r2[i].ToEntity ||
			r1[i].FirstChapter != r2[i].FirstChapter || r1[i].Confidence != r2[i].Confidence {
			t.Fatalf("第 %d 条边两次计算不同: %+v vs %+v", i, r1[i], r2[i])
		}
	}
}

// ---- helpers ----

func hasEdge(edges []store.Relation, from, to string, firstChapter int) bool {
	for _, e := range edges {
		if e.FromEntity == from && e.ToEntity == to && e.FirstChapter == firstChapter {
			return true
		}
	}
	return false
}

func hasPair(edges []store.Relation, x, y string) bool {
	for _, e := range edges {
		if (e.FromEntity == x && e.ToEntity == y) || (e.FromEntity == y && e.ToEntity == x) {
			return true
		}
	}
	return false
}

// TestBuildCooccurRelationsProximityBonus 验证同章段落邻近共现加权：
// 同段/相邻段（|p1-p2| <= 2）共现的置信度高于同章远距离共现，且均严格 < 0.5。
func TestBuildCooccurRelationsProximityBonus(t *testing.T) {
	e := func(id string) *string { return &id }
	mentions := []store.Mention{
		{EntityID: e("a"), ChapterIndex: 0, ParaIndex: 1, Surface: "A"},
		{EntityID: e("b"), ChapterIndex: 0, ParaIndex: 2, Surface: "B"},   // 与 A 相邻段
		{EntityID: e("c"), ChapterIndex: 0, ParaIndex: 100, Surface: "C"}, // 与 A/B 远距离
	}
	edges := buildCooccurRelations(mentions)
	var abConf, acConf float64
	for _, ed := range edges {
		if ed.FromEntity == "a" && ed.ToEntity == "b" {
			abConf = ed.Confidence
		}
		if ed.FromEntity == "a" && ed.ToEntity == "c" {
			acConf = ed.Confidence
		}
	}
	if abConf <= acConf {
		t.Fatalf("相邻段共现置信度 (%v) 应大于远距离共现 (%v)", abConf, acConf)
	}
	if abConf >= 0.5 {
		t.Fatalf("共现置信度 %v 不得跨越 0.5 门槛", abConf)
	}
}
