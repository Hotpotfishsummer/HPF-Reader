package store

import (
	"testing"
)

// TestReplaceRelationsPreservesUserRows 锁定 M6-2 契约对齐的核心承诺：
// **source='user' 的关系在自动流水线重跑后必须存活**。
//
// 契约（api/openapi.yaml CharacterGraphEdge.source）：user 是用户手工确认，
// 重跑不得覆盖。M6-1 建表时曾用 'user_confirmed'，已统一为契约三值之一 'user'——
// 这个测试锁的就是「保护逻辑认的是新值 user，不是旧值 user_confirmed」。
func TestReplaceRelationsPreservesUserRows(t *testing.T) {
	s, ctx := testStore(t)
	userID, bookID := correctionFixture(t, s, ctx)

	// 造两个实体作为关系的两端。
	if _, err := s.RebuildEntities(ctx, userID, bookID, [][]string{{"darcy"}, {"elizabeth"}}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	ents, err := s.ListEntities(ctx, bookID)
	if err != nil {
		t.Fatalf("list entities: %v", err)
	}
	if len(ents) != 2 {
		t.Fatalf("entities = %d, want 2", len(ents))
	}
	var darcyID, elizabethID string
	for _, e := range ents {
		switch e.Canonical {
		case "darcy":
			darcyID = e.ID
		case "elizabeth":
			elizabethID = e.ID
		}
	}

	// 1. 用户手工确认一条关系（source='user'）。
	userRel := Relation{
		FromEntity: darcyID, ToEntity: elizabethID,
		RelType: "romantic", RelLabel: "夫妻", Confidence: 1.0,
		FirstChapter: 30, Source: "user",
	}
	if err := s.ReplaceRelations(ctx, bookID, []Relation{userRel}); err != nil {
		t.Fatalf("seed user relation: %v", err)
	}

	// 2. 自动流水线重跑：只带 LLM 抽出的边（不含用户那条）。
	llmRel := Relation{
		FromEntity: darcyID, ToEntity: elizabethID,
		RelType: "ally", Confidence: 0.9, FirstChapter: 5, Source: "llm",
	}
	if err := s.ReplaceRelations(ctx, bookID, []Relation{llmRel}); err != nil {
		t.Fatalf("replace with llm relations: %v", err)
	}

	// 3. 用户那条必须还在（rel_type=romantic），LLM 那条也进来了。
	rels, err := s.ListRelations(ctx, bookID)
	if err != nil {
		t.Fatalf("list relations: %v", err)
	}
	var foundUser, foundLLM bool
	for _, r := range rels {
		if r.RelType == "romantic" && r.Source == "user" && r.RelLabel == "夫妻" {
			foundUser = true
		}
		if r.RelType == "ally" && r.Source == "llm" {
			foundLLM = true
		}
		if r.Source != "user" && r.Source != "llm" && r.Source != "cooccur" {
			t.Errorf("source = %q，不在契约三值 (cooccur|llm|user) 内", r.Source)
		}
	}
	if !foundUser {
		t.Errorf("**重跑把用户确认的关系冲掉了**: %+v", rels)
	}
	if !foundLLM {
		t.Errorf("LLM 抽取的关系未落库: %+v", rels)
	}
}

// TestReplaceCooccurRelationsOnlyTouchesCooccur 锁定共现替换的「替换单元」：
// ReplaceCooccurRelations 只清 rel_type='cooccur' 的边，
// LLM 语义边与用户确认边都不能被动。
//
// 为什么这条重要：共现计算是零 LLM 的廉价重算，每次 entity_normalize 都会跑；
// 若它误删 LLM 边，等于一次免费计算把花钱抽出来的语义关系冲掉了。
func TestReplaceCooccurRelationsOnlyTouchesCooccur(t *testing.T) {
	s, ctx := testStore(t)
	userID, bookID := correctionFixture(t, s, ctx)

	if _, err := s.RebuildEntities(ctx, userID, bookID, [][]string{{"darcy"}, {"elizabeth"}, {"wickham"}}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	ents, err := s.ListEntities(ctx, bookID)
	if err != nil {
		t.Fatalf("list entities: %v", err)
	}
	ids := map[string]string{}
	for _, e := range ents {
		ids[e.Canonical] = e.ID
	}

	// 1. 铺底：一条 LLM 边 + 一条用户边 + 一条旧共现边。
	if err := s.ReplaceRelations(ctx, bookID, []Relation{
		{FromEntity: ids["darcy"], ToEntity: ids["elizabeth"],
			RelType: "romantic", RelLabel: "夫妻", Confidence: 1.0, FirstChapter: 30, Source: "user"},
		{FromEntity: ids["darcy"], ToEntity: ids["wickham"],
			RelType: "rival", Confidence: 0.9, FirstChapter: 10, Source: "llm"},
	}); err != nil {
		t.Fatalf("seed relations: %v", err)
	}
	if err := s.ReplaceCooccurRelations(ctx, bookID, []Relation{
		{FromEntity: ids["darcy"], ToEntity: ids["elizabeth"],
			Confidence: 0.3, FirstChapter: 0},
	}); err != nil {
		t.Fatalf("seed cooccur: %v", err)
	}

	// 2. 重算共现：换成另一批共现边。
	if err := s.ReplaceCooccurRelations(ctx, bookID, []Relation{
		{FromEntity: ids["elizabeth"], ToEntity: ids["wickham"],
			Confidence: 0.25, FirstChapter: 3},
	}); err != nil {
		t.Fatalf("replace cooccur: %v", err)
	}

	// 3. 断言：LLM 边与用户边原样存活，旧共现边被替换成新的。
	rels, err := s.ListRelations(ctx, bookID)
	if err != nil {
		t.Fatalf("list relations: %v", err)
	}
	var userOK, llmOK, newCooccurOK bool
	oldCooccurGone := true
	for _, r := range rels {
		switch {
		case r.RelType == "romantic" && r.Source == "user":
			userOK = true
		case r.RelType == "rival" && r.Source == "llm":
			llmOK = true
		case r.RelType == "cooccur" && r.FromEntity == ids["darcy"] && r.ToEntity == ids["elizabeth"]:
			oldCooccurGone = false // 旧共现边还在 = 替换失败
		case r.RelType == "cooccur" && r.FromEntity == ids["elizabeth"] && r.ToEntity == ids["wickham"]:
			newCooccurOK = true
			if r.Source != "cooccur" {
				t.Errorf("共现边 source = %q, want cooccur", r.Source)
			}
		}
	}
	if !userOK {
		t.Errorf("共现重算动了用户确认边: %+v", rels)
	}
	if !llmOK {
		t.Errorf("共现重算动了 LLM 语义边: %+v", rels)
	}
	if !oldCooccurGone {
		t.Errorf("旧共现边未被替换: %+v", rels)
	}
	if !newCooccurOK {
		t.Errorf("新共现边未落库: %+v", rels)
	}
}

// TestGetCharacterGraphSpoilerFilter 锁定防剧透过滤（本接口的核心语义）：
// first_chapter > maxChapter 的边不得返回；只在后期章节出场的实体不得成为节点。
func TestGetCharacterGraphSpoilerFilter(t *testing.T) {
	s, ctx := testStore(t)
	userID, bookID := correctionFixture(t, s, ctx)

	if _, err := s.RebuildEntities(ctx, userID, bookID, [][]string{{"darcy"}, {"elizabeth"}, {"wickham"}}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	ents, err := s.ListEntities(ctx, bookID)
	if err != nil {
		t.Fatalf("list entities: %v", err)
	}
	ids := map[string]string{}
	for _, e := range ents {
		ids[e.Canonical] = e.ID
	}

	// mention：darcy/elizabeth 第 0 章出场，wickham 第 10 章才出场。
	darcyID, elizabethID, wickhamID := ids["darcy"], ids["elizabeth"], ids["wickham"]
	if err := s.ReplaceMentions(ctx, bookID, []Mention{
		{EntityID: &darcyID, ChapterIndex: 0, ParaIndex: 0, Surface: "Darcy"},
		{EntityID: &elizabethID, ChapterIndex: 0, ParaIndex: 1, Surface: "Elizabeth"},
		{EntityID: &wickhamID, ChapterIndex: 10, ParaIndex: 0, Surface: "Wickham"},
	}); err != nil {
		t.Fatalf("replace mentions: %v", err)
	}
	// 边：一条第 0 章可知，一条第 10 章才揭示。
	if err := s.ReplaceRelations(ctx, bookID, []Relation{
		{FromEntity: ids["darcy"], ToEntity: ids["elizabeth"],
			RelType: "cooccur", Confidence: 0.3, FirstChapter: 0, Source: "cooccur"},
		{FromEntity: ids["darcy"], ToEntity: ids["wickham"],
			RelType: "rival", Confidence: 0.9, FirstChapter: 10, Source: "llm"},
	}); err != nil {
		t.Fatalf("replace relations: %v", err)
	}

	// 读者读到第 5 章：只能看到 darcy/elizabeth 与她们的共现边。
	g, err := s.GetCharacterGraph(ctx, bookID, 5)
	if err != nil {
		t.Fatalf("get graph: %v", err)
	}
	if len(g.Edges) != 1 || g.Edges[0].RelType != "cooccur" {
		t.Errorf("maxChapter=5 的边 = %+v, want 只有共现边", g.Edges)
	}
	for _, n := range g.Nodes {
		if n.Canonical == "wickham" {
			t.Errorf("**剧透**：wickham 第 10 章才出场，却在 maxChapter=5 的节点里")
		}
	}
	if len(g.Nodes) != 2 {
		t.Errorf("maxChapter=5 的节点数 = %d, want 2: %+v", len(g.Nodes), g.Nodes)
	}

	// 读到第 10 章：wickham 与 rival 边都该出现了。
	g2, err := s.GetCharacterGraph(ctx, bookID, 10)
	if err != nil {
		t.Fatalf("get graph 10: %v", err)
	}
	if len(g2.Edges) != 2 {
		t.Errorf("maxChapter=10 的边数 = %d, want 2: %+v", len(g2.Edges), g2.Edges)
	}
	if len(g2.Nodes) != 3 {
		t.Errorf("maxChapter=10 的节点数 = %d, want 3: %+v", len(g2.Nodes), g2.Nodes)
	}

	// 空图谱是合法状态（尚未抽取的书）：返回空切片而不是错误。
	_, emptyBookID := correctionFixture(t, s, ctx)
	g3, err := s.GetCharacterGraph(ctx, emptyBookID, 100)
	if err != nil {
		t.Fatalf("空书 get graph: %v", err)
	}
	if len(g3.Nodes) != 0 || len(g3.Edges) != 0 {
		t.Errorf("空书应返回空图谱: %+v", g3)
	}
}
