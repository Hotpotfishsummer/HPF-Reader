package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/booktext"
	"github.com/jackc/pgx/v5"
)

// PassageSourceHash 计算「书文件版本 + 切片规则版本」的指纹。
//
// 优先用 file_hash（内容哈希），没有时退化为 storage_key + 文件大小：
// 两者都能保证「同一份文件」得到相同指纹，文件替换后指纹必然变化。
func PassageSourceHash(book Book) string {
	var key string
	switch {
	case book.FileHash != nil && *book.FileHash != "":
		key = "h:" + *book.FileHash
	case book.StorageKey != nil:
		key = fmt.Sprintf("k:%s:%d", *book.StorageKey, book.FileSize)
	}
	sum := sha256.Sum256([]byte(booktext.PassageVersion + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// Passage 是 book_passage 的领域映射（防剧透 AI 问书 / 前情提要的检索单元）。
type Passage struct {
	Index         int
	ChapterIndex  int
	ChapterTitle  string
	ProgressStart float64
	ProgressEnd   float64
	Text          string
}

// PassageIndexState 描述一本书的正文索引状态。
type PassageIndexState struct {
	Count      int
	SourceHash string
}

// ReplacePassages 在一个事务里整本替换正文索引。
//
// 整本替换而不是增量：索引是可重算输出，书文件或切片规则变了，旧片段的
// 进度坐标就全部失效，局部修补只会制造「新旧坐标混杂」的隐性剧透风险。
func (s *Store) ReplacePassages(ctx context.Context, bookID, sourceHash string, ps []booktext.Passage) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM book_passage WHERE book_id = $1`, bookID); err != nil {
		return wrap(err)
	}
	if len(ps) > 0 {
		rows := make([][]any, len(ps))
		for i, p := range ps {
			rows[i] = []any{bookID, p.Index, p.ChapterIndex, p.ChapterTitle,
				float32(p.ProgressStart), float32(p.ProgressEnd), p.Text, sourceHash}
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"book_passage"},
			[]string{"book_id", "passage_idx", "chapter_index", "chapter_title",
				"progress_start", "progress_end", "content", "source_hash"},
			pgx.CopyFromRows(rows)); err != nil {
			return wrap(err)
		}
	}
	return wrap(tx.Commit(ctx))
}

// GetPassageIndexState 返回一本书当前的索引片段数与生成它的 source_hash（无索引时 Count=0）。
func (s *Store) GetPassageIndexState(ctx context.Context, bookID string) (PassageIndexState, error) {
	var st PassageIndexState
	err := s.pool.QueryRow(ctx, `
        SELECT count(*), COALESCE(max(source_hash), '')
        FROM book_passage WHERE book_id = $1`, bookID).Scan(&st.Count, &st.SourceHash)
	return st, wrap(err)
}

// ListPassagesUpTo 按书中顺序返回 progress_start <= maxProgress 的片段（防剧透闸门第一层）。
//
// 横跨当前位置的那一片也会返回，由 rag.Gate 负责按比例截断——
// 截断是文本语义，放在纯函数里更容易测试。
func (s *Store) ListPassagesUpTo(ctx context.Context, bookID string, maxProgress float64) ([]Passage, error) {
	rows, err := s.pool.Query(ctx, `
        SELECT passage_idx, chapter_index, chapter_title, progress_start, progress_end, content
        FROM book_passage
        WHERE book_id = $1 AND progress_start <= $2
        ORDER BY passage_idx`, bookID, maxProgress+1e-5)
	if err != nil {
		return nil, wrap(err)
	}
	defer rows.Close()
	out := []Passage{}
	for rows.Next() {
		var (
			p          Passage
			start, end float32
		)
		if err := rows.Scan(&p.Index, &p.ChapterIndex, &p.ChapterTitle, &start, &end, &p.Text); err != nil {
			return nil, wrap(err)
		}
		p.ProgressStart = float64(start)
		p.ProgressEnd = float64(end)
		out = append(out, p)
	}
	return out, wrap(rows.Err())
}

// ListActiveCharacters 返回进度区间 [from, to] 内出场次数最多的人物（规范名）。
//
// 数据来自人物图谱流水线（book_mention + book_entity）；没跑过图谱的书返回空列表，
// 调用方据此降级为「只有文字摘要」。区间上界就是读者当前进度，天然防剧透。
func (s *Store) ListActiveCharacters(ctx context.Context, bookID string, from, to float64, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 6
	}
	rows, err := s.pool.Query(ctx, `
        SELECT e.canonical
        FROM book_mention m
        JOIN book_entity e ON e.id = m.entity_id
        WHERE m.book_id = $1 AND e.kind = 'person'
          AND m.book_progress >= $2 AND m.book_progress <= $3
        GROUP BY e.canonical
        ORDER BY count(*) DESC, e.canonical
        LIMIT $4`, bookID, from, to+1e-5, limit)
	if err != nil {
		return nil, wrap(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, wrap(err)
		}
		out = append(out, name)
	}
	return out, wrap(rows.Err())
}
