package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Mention 是 book_mention 的领域映射：一个写法在书中的一个具体出场坐标。
//
// 与 EntityMember 的区别必须说清：
// EntityMember 回答「这个人有哪些名字」（分组结果），
// Mention 回答「这个名字在书里哪里出现过」（坐标）。
// 前者是聚类的输出，后者是抽取的原始证据——UI 的悬浮卡与出场统计都靠后者。
type Mention struct {
	ID           string
	BookID       string
	EntityID     *string // nil = 尚未归属实体（疑似写法）
	ChapterIndex int
	ParaIndex    int
	CharStart    int // -1 = 无精确区间
	CharEnd      int
	Surface      string
	Confidence   float64
	BookProgress float64 // 全书正文字符累计占比（0.0..1.0），与目录结构解耦
	CreatedAt    time.Time
}

// ReplaceMentions 用一次抽取的结果**整体替换**某本书的 mention 表。
//
// 为什么与 ReplaceEntities 一样是「整体替换」而不是「增量插入」：
// mention 是自动流水线的可重算输出。重跑时若增量插入而不清旧数据，
// 上次抽取的坐标会残留下来，同一段落出现两行 mention——
// UI 会把一个人显示两次，而且无法区分「这次抽到的」和「上次残留的」。
// 整体替换没有这个问题：重放结果就是全部真相。
//
// 调用方必须保证传入的 mention 已经挂好 entity_id（聚类与重放完成后）。
func (s *Store) ReplaceMentions(ctx context.Context, bookID string, ms []Mention) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM book_mention WHERE book_id = $1`, bookID); err != nil {
		return wrap(err)
	}
	if len(ms) > 0 {
		batch := &pgx.Batch{}
		for _, m := range ms {
			batch.Queue(`
				INSERT INTO book_mention
					(book_id, entity_id, chapter_index, para_index, char_start, char_end, surface, confidence, book_progress)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
				bookID, m.EntityID, m.ChapterIndex, m.ParaIndex, m.CharStart, m.CharEnd,
				m.Surface, m.Confidence, m.BookProgress)
		}
		// SendBatch 在单个往返里执行全部 INSERT：一本书的 mention 可能上千条，
		// 逐条走网络会让「重跑重建」从秒级变成分钟级。
		br := tx.SendBatch(ctx, batch)
		for range ms {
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

// ListMentions 读出某本书的全部 mention（按章节、段落排序）。
//
// 全量读而不是分页：一本书的 mention 量级在千级，
// UI 的出场统计与关系图都是一次性全量加载，分页只会增加复杂度。
func (s *Store) ListMentions(ctx context.Context, bookID string) ([]Mention, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, book_id, entity_id, chapter_index, para_index, char_start, char_end,
		       surface, confidence, book_progress, created_at
		FROM book_mention WHERE book_id = $1
		ORDER BY chapter_index, para_index, char_start`, bookID)
	if err != nil {
		return nil, wrap(err)
	}
	defer rows.Close()
	out := []Mention{}
	for rows.Next() {
		var m Mention
		if err := rows.Scan(&m.ID, &m.BookID, &m.EntityID, &m.ChapterIndex, &m.ParaIndex,
			&m.CharStart, &m.CharEnd, &m.Surface, &m.Confidence, &m.BookProgress, &m.CreatedAt); err != nil {
			return nil, wrap(err)
		}
		out = append(out, m)
	}
	return out, wrap(rows.Err())
}
