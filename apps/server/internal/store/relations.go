package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Relation 是 book_relation 的领域映射：两个实体间的一条有向关系。
//
// rel_type 与 rel_label 分开存的理由（见迁移 00008 注释）：
// type 是机器可枚举的类（family/romantic/…），用于图渲染分组与过滤；
// label 是给人看的自由文本（「养父」「前女友」），用于展示。
// 只存 label 会让「按家族关系筛选」变成脆弱的字符串匹配。
type Relation struct {
	ID           string
	BookID       string
	FromEntity   string
	ToEntity     string
	RelType      string
	RelLabel     string
	Confidence    float64
	FirstChapter  int
	FirstProgress float64 // 全书正文字符累计占比（0.0..1.0），用于无目录依赖的防剧透揭示
	Evidence      string
	Source       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ReplaceRelations 用一次抽取的结果**整体替换**某本书的自动产出关系。
//
// 为什么只替换自动产出（llm/cooccur）而不是整表：
// source='user' 的关系是用户手工确认的，属于**不可重算输入**，
// 重跑自动流水线绝不能冲掉它——这与 book_correction 的设计一脉相承。
// 因此删除时按 source 过滤，只清自动抽取的部分，用户确认的行原样保留。
//
// source 取值与 api/openapi.yaml 的 CharacterGraphEdge.source 严格一致：
// cooccur / llm / user 三值（M6-1 建表时曾用 user_confirmed/llm_extracted，
// 已在迁移 00008 与契约对齐为这三值，调用方不得再传旧值）。
func (s *Store) ReplaceRelations(ctx context.Context, bookID string, rs []Relation) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 只清自动产出的关系：用户确认（source='user'）的行是不可重算输入，必须保留。
	if _, err := tx.Exec(ctx, `
		DELETE FROM book_relation WHERE book_id = $1 AND source <> 'user'`, bookID); err != nil {
		return wrap(err)
	}
	if len(rs) > 0 {
		batch := &pgx.Batch{}
		for _, r := range rs {
			source := r.Source
			if source == "" {
				source = "llm"
			}
			// ON CONFLICT 更新而不是跳过：同一对实体同一类关系重跑时
			// 应刷新置信度与证据（模型升级后判断可能更准），而不是堆重复行。
			batch.Queue(`
				INSERT INTO book_relation
					(book_id, from_entity, to_entity, rel_type, rel_label, confidence,
					 first_chapter, first_progress, evidence, source)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
				ON CONFLICT (book_id, from_entity, to_entity, rel_type) DO UPDATE SET
					rel_label = EXCLUDED.rel_label,
					confidence = EXCLUDED.confidence,
					first_chapter = EXCLUDED.first_chapter,
					first_progress = EXCLUDED.first_progress,
					evidence = EXCLUDED.evidence,
					source = EXCLUDED.source,
					updated_at = now()`,
				bookID, r.FromEntity, r.ToEntity, r.RelType, r.RelLabel, r.Confidence,
				r.FirstChapter, r.FirstProgress, r.Evidence, source)
		}
		br := tx.SendBatch(ctx, batch)
		for range rs {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return wrap(err)
			}
		}
		if err := br.Close(); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return wrap(err)
	}
	return nil
}

// ListRelations 读出某本书的全部关系（按首次出场章节排序，供时间轴视图）。
func (s *Store) ListRelations(ctx context.Context, bookID string) ([]Relation, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, book_id, from_entity, to_entity, rel_type, rel_label, confidence,
		       first_chapter, first_progress, evidence, source, created_at, updated_at
		FROM book_relation WHERE book_id = $1
		ORDER BY first_progress, first_chapter, rel_type, id`, bookID)
	if err != nil {
		return nil, wrap(err)
	}
	defer rows.Close()
	out := []Relation{}
	for rows.Next() {
		var r Relation
		if err := rows.Scan(&r.ID, &r.BookID, &r.FromEntity, &r.ToEntity, &r.RelType,
			&r.RelLabel, &r.Confidence, &r.FirstChapter, &r.FirstProgress, &r.Evidence, &r.Source,
			&r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, wrap(err)
		}
		out = append(out, r)
	}
	return out, wrap(rows.Err())
}

// ReplaceCooccurRelations 用一次共现计算的结果**整体替换**某本书的共现弱边。
//
// 与 ReplaceRelations 分开一个方法的理由：
// 共现边（rel_type='cooccur', source='cooccur'）是零 LLM 的确定性输出，
// 每次 entity_normalize 重跑后都会整体重建；而 LLM 语义关系（二期）是
// 另一条流水线，两者的「替换单元」不同。若共用一个方法，重跑共现计算会
// 把 LLM 抽出的语义边也删掉——它们不该被一次零 LLM 的重算冲掉。
//
// 保护语义与 ReplaceRelations 一致：source='user' 的行绝不动。
// 共现边内部用 UPSERT 去重（同一对实体只留一条 cooccur 边，
// first_chapter 取最早共现章，confidence 随共现次数刷新）。
func (s *Store) ReplaceCooccurRelations(ctx context.Context, bookID string, rs []Relation) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 只清共现边：LLM 语义边与用户确认边都不是这次重算的对象。
	if _, err := tx.Exec(ctx, `
		DELETE FROM book_relation WHERE book_id = $1 AND rel_type = 'cooccur' AND source = 'cooccur'`,
		bookID); err != nil {
		return wrap(err)
	}
	if len(rs) > 0 {
		batch := &pgx.Batch{}
		for _, r := range rs {
			batch.Queue(`
				INSERT INTO book_relation
					(book_id, from_entity, to_entity, rel_type, rel_label, confidence,
					 first_chapter, first_progress, evidence, source)
				VALUES ($1, $2, $3, 'cooccur', '', $4, $5, $6, '', 'cooccur')
				ON CONFLICT (book_id, from_entity, to_entity, rel_type) DO UPDATE SET
					confidence = EXCLUDED.confidence,
					first_chapter = LEAST(book_relation.first_chapter, EXCLUDED.first_chapter),
					first_progress = LEAST(book_relation.first_progress, EXCLUDED.first_progress),
					updated_at = now()`,
				bookID, r.FromEntity, r.ToEntity, r.Confidence, r.FirstChapter, r.FirstProgress)
		}
		br := tx.SendBatch(ctx, batch)
		for range rs {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return wrap(err)
			}
		}
		if err := br.Close(); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return wrap(err)
	}
	return nil
}

// ReplaceLLMRelations 用一次 LLM 关系抽取的结果整体替换某本书的语义关系边。
//
// 与 ReplaceRelations / ReplaceCooccurRelations 分开：
//   - 只删除 source='llm' 的旧边，保留共现边（source='cooccur'）与用户手工边（source='user'）；
//   - ON CONFLICT 时若已有同键用户确认边（source='user'），WHERE 子句保护其不被覆盖。
func (s *Store) ReplaceLLMRelations(ctx context.Context, bookID string, rs []Relation) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		DELETE FROM book_relation WHERE book_id = $1 AND source = 'llm'`, bookID); err != nil {
		return wrap(err)
	}
	if len(rs) > 0 {
		batch := &pgx.Batch{}
		for _, r := range rs {
			batch.Queue(`
				INSERT INTO book_relation
					(book_id, from_entity, to_entity, rel_type, rel_label, confidence,
					 first_chapter, first_progress, evidence, source)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'llm')
				ON CONFLICT (book_id, from_entity, to_entity, rel_type) DO UPDATE SET
					rel_label = EXCLUDED.rel_label,
					confidence = EXCLUDED.confidence,
					first_chapter = LEAST(book_relation.first_chapter, EXCLUDED.first_chapter),
					first_progress = LEAST(book_relation.first_progress, EXCLUDED.first_progress),
					evidence = EXCLUDED.evidence,
					source = 'llm',
					updated_at = now()
				WHERE book_relation.source <> 'user'`,
				bookID, r.FromEntity, r.ToEntity, r.RelType, r.RelLabel, r.Confidence,
				r.FirstChapter, r.FirstProgress, r.Evidence)
		}
		br := tx.SendBatch(ctx, batch)
		for range rs {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return wrap(err)
			}
		}
		if err := br.Close(); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return wrap(err)
	}
	return nil
}

// CharacterGraphNode 是图谱查询返回的节点（一个人物实体及其出场统计）。
type CharacterGraphNode struct {
	ID            string
	Canonical     string
	Kind          string
	ChapterCount  int
	FirstChapter  int
	FirstProgress float64
	Aliases       []string
}

// CharacterGraph 是 GetCharacterGraph 的返回：按 maxChapter 过滤后的节点与边。
type CharacterGraph struct {
	Nodes []CharacterGraphNode
	Edges []Relation
}

// GetCharacterGraph 返回一本书按 maxChapter 过滤后的人物关系图谱。
//
// 防剧透过滤（本方法存在的核心理由）：
// 只返回 first_chapter <= maxChapter 的边——后期才揭示的关系（反转、身世）
// 不会被提前返回。节点也只保留「在过滤后的边里出现，或在 maxChapter 及之前
// 有 mention」的实体：一个人第 40 章才出场，读者读到第 10 章时就不该在图里看到他。
//
// 为什么节点不过滤 first_chapter 而是靠 mention：
// book_entity 表本身没有 first_chapter 列（实体是聚类结果，不含坐标），
// 出场统计必须来自 book_mention。用 mention 的 MIN(chapter_index) 作为
// firstChapter、COUNT(DISTINCT chapter_index) 作为 chapterCount，
// 与 UI 的「出场章节」悬浮卡用同一份数据，不会出现两处口径不一致。
func (s *Store) GetCharacterGraph(ctx context.Context, bookID string, maxChapter int) (CharacterGraph, error) {
	// ---- 边：只取 maxChapter 及之前已揭示的 ----
	edgeRows, err := s.pool.Query(ctx, `
		SELECT id, book_id, from_entity, to_entity, rel_type, rel_label, confidence,
		       first_chapter, first_progress, evidence, source, created_at, updated_at
		FROM book_relation
		WHERE book_id = $1 AND first_chapter <= $2
		ORDER BY first_chapter, rel_type, id`, bookID, maxChapter)
	if err != nil {
		return CharacterGraph{}, wrap(err)
	}
	defer edgeRows.Close()
	edges := []Relation{}
	for edgeRows.Next() {
		var r Relation
		if err := edgeRows.Scan(&r.ID, &r.BookID, &r.FromEntity, &r.ToEntity, &r.RelType,
			&r.RelLabel, &r.Confidence, &r.FirstChapter, &r.FirstProgress, &r.Evidence, &r.Source,
			&r.CreatedAt, &r.UpdatedAt); err != nil {
			return CharacterGraph{}, wrap(err)
		}
		edges = append(edges, r)
	}
	if err := edgeRows.Err(); err != nil {
		return CharacterGraph{}, wrap(err)
	}

	// ---- 节点：实体 + mention 统计（限 maxChapter 及之前）----
	nodeRows, err := s.pool.Query(ctx, `
		WITH mention_stats AS (
			SELECT entity_id,
			       COUNT(DISTINCT chapter_index) AS chapter_count,
			       MIN(chapter_index) AS first_chapter,
			       MIN(book_progress) AS first_progress
			FROM book_mention
			WHERE book_id = $1 AND entity_id IS NOT NULL AND chapter_index <= $2
			GROUP BY entity_id
		),
		edged AS (
			SELECT from_entity AS entity_id FROM book_relation
			WHERE book_id = $1 AND first_chapter <= $2
			UNION
			SELECT to_entity FROM book_relation
			WHERE book_id = $1 AND first_chapter <= $2
		)
		SELECT e.id, e.canonical, e.kind,
		       COALESCE(ms.chapter_count, 0), COALESCE(ms.first_chapter, 0), COALESCE(ms.first_progress, 0),
		       COALESCE(
		           (SELECT array_agg(DISTINCT surface ORDER BY surface)
		            FROM book_entity_member m, LATERAL unnest(m.surfaces) AS surface
		            WHERE m.entity_id = e.id AND surface <> e.canonical),
		           '{}'
		       ) AS aliases
		FROM book_entity e
		LEFT JOIN mention_stats ms ON ms.entity_id = e.id
		WHERE e.book_id = $1
		  AND (ms.entity_id IS NOT NULL OR e.id IN (SELECT entity_id FROM edged))
		ORDER BY COALESCE(ms.first_chapter, 0), e.canonical`, bookID, maxChapter)
	if err != nil {
		return CharacterGraph{}, wrap(err)
	}
	defer nodeRows.Close()
	nodes := []CharacterGraphNode{}
	for nodeRows.Next() {
		var n CharacterGraphNode
		if err := nodeRows.Scan(&n.ID, &n.Canonical, &n.Kind,
			&n.ChapterCount, &n.FirstChapter, &n.FirstProgress, &n.Aliases); err != nil {
			return CharacterGraph{}, wrap(err)
		}
		nodes = append(nodes, n)
	}
	if err := nodeRows.Err(); err != nil {
		return CharacterGraph{}, wrap(err)
	}
	return CharacterGraph{Nodes: nodes, Edges: edges}, nil
}

// GetCharacterGraphByProgress 返回一本书按全书阅读进度（0.0..1.0）过滤后的人物关系图谱。
//
// 完全不依赖书籍目录结构：只返回 first_progress <= maxProgress 的边，
// 以及在 book_progress <= maxProgress 范围内有出场 mention 或被可见边引用的节点。
// 当目录残缺、TXT 分章不准或全书仅有一节时，仍可按真实阅读进度平滑揭示人物与关系。
func (s *Store) GetCharacterGraphByProgress(ctx context.Context, bookID string, maxProgress float64) (CharacterGraph, error) {
	if maxProgress < 0 {
		maxProgress = 0
	}
	if maxProgress > 1 {
		maxProgress = 1
	}
	// 加极小浮点容差，避免 float32(REAL) 存库舍入导致边界 1.0 或刚好读到的节点被误滤。
	cutoff := maxProgress + 1e-5

	edgeRows, err := s.pool.Query(ctx, `
		SELECT id, book_id, from_entity, to_entity, rel_type, rel_label, confidence,
		       first_chapter, first_progress, evidence, source, created_at, updated_at
		FROM book_relation
		WHERE book_id = $1 AND first_progress <= $2
		ORDER BY first_progress, first_chapter, rel_type, id`, bookID, cutoff)
	if err != nil {
		return CharacterGraph{}, wrap(err)
	}
	defer edgeRows.Close()
	edges := []Relation{}
	for edgeRows.Next() {
		var r Relation
		if err := edgeRows.Scan(&r.ID, &r.BookID, &r.FromEntity, &r.ToEntity, &r.RelType,
			&r.RelLabel, &r.Confidence, &r.FirstChapter, &r.FirstProgress, &r.Evidence, &r.Source,
			&r.CreatedAt, &r.UpdatedAt); err != nil {
			return CharacterGraph{}, wrap(err)
		}
		edges = append(edges, r)
	}
	if err := edgeRows.Err(); err != nil {
		return CharacterGraph{}, wrap(err)
	}

	nodeRows, err := s.pool.Query(ctx, `
		WITH mention_stats AS (
			SELECT entity_id,
			       COUNT(DISTINCT chapter_index) AS chapter_count,
			       MIN(chapter_index) AS first_chapter,
			       MIN(book_progress) AS first_progress
			FROM book_mention
			WHERE book_id = $1 AND entity_id IS NOT NULL AND book_progress <= $2
			GROUP BY entity_id
		),
		edged AS (
			SELECT from_entity AS entity_id FROM book_relation
			WHERE book_id = $1 AND first_progress <= $2
			UNION
			SELECT to_entity FROM book_relation
			WHERE book_id = $1 AND first_progress <= $2
		)
		SELECT e.id, e.canonical, e.kind,
		       COALESCE(ms.chapter_count, 0), COALESCE(ms.first_chapter, 0), COALESCE(ms.first_progress, 0),
		       COALESCE(
		           (SELECT array_agg(DISTINCT surface ORDER BY surface)
		            FROM book_entity_member m, LATERAL unnest(m.surfaces) AS surface
		            WHERE m.entity_id = e.id AND surface <> e.canonical),
		           '{}'
		       ) AS aliases
		FROM book_entity e
		LEFT JOIN mention_stats ms ON ms.entity_id = e.id
		WHERE e.book_id = $1
		  AND (ms.entity_id IS NOT NULL OR e.id IN (SELECT entity_id FROM edged))
		ORDER BY COALESCE(ms.first_progress, 0), e.canonical`, bookID, cutoff)
	if err != nil {
		return CharacterGraph{}, wrap(err)
	}
	defer nodeRows.Close()
	nodes := []CharacterGraphNode{}
	for nodeRows.Next() {
		var n CharacterGraphNode
		if err := nodeRows.Scan(&n.ID, &n.Canonical, &n.Kind,
			&n.ChapterCount, &n.FirstChapter, &n.FirstProgress, &n.Aliases); err != nil {
			return CharacterGraph{}, wrap(err)
		}
		nodes = append(nodes, n)
	}
	if err := nodeRows.Err(); err != nil {
		return CharacterGraph{}, wrap(err)
	}
	return CharacterGraph{Nodes: nodes, Edges: edges}, nil
}
