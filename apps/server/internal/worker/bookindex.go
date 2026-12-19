package worker

import (
	"context"
	"errors"
	"fmt"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/booktext"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/storage"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// bookIndexResult 是 book_index 任务的 result 形态。
type bookIndexResult struct {
	// Status: ok（新建/重建）/ unchanged（书文件与切片规则都没变，直接复用）。
	Status       string `json:"status"`
	PassageCount int    `json:"passageCount"`
	ChapterCount int    `json:"chapterCount"`
}

// runBookIndex 为一本书建立正文段落索引（不调用 LLM、不产生费用）。
//
// 幂等：source_hash 未变且已有片段时直接返回 unchanged，重复入队不会重复写库。
func (w *Worker) runBookIndex(ctx context.Context, job store.AIJob) (bookIndexResult, error) {
	if job.BookID == nil {
		return bookIndexResult{}, fmt.Errorf("book_index requires bookId")
	}
	book, err := w.deps.Store.GetBook(ctx, job.UserID, *job.BookID)
	if err != nil {
		return bookIndexResult{}, fmt.Errorf("get book: %w", err)
	}
	hash := store.PassageSourceHash(book)
	if st, err := w.deps.Store.GetPassageIndexState(ctx, book.ID); err == nil && st.Count > 0 && st.SourceHash == hash {
		return bookIndexResult{Status: "unchanged", PassageCount: st.Count}, nil
	}

	chapters, err := w.loadBookChapters(ctx, book)
	if err != nil {
		return bookIndexResult{}, err
	}
	passages := booktext.BuildPassages(chapters, 0)
	if len(passages) == 0 {
		return bookIndexResult{}, fmt.Errorf("book yielded no text passages")
	}
	if err := w.deps.Store.ReplacePassages(ctx, book.ID, hash, passages); err != nil {
		return bookIndexResult{}, fmt.Errorf("write passages: %w", err)
	}
	return bookIndexResult{Status: "ok", PassageCount: len(passages), ChapterCount: len(chapters)}, nil
}

// loadBookChapters 从存储读取书文件并抽取章节。
func (w *Worker) loadBookChapters(ctx context.Context, book store.Book) ([]booktext.Chapter, error) {
	if book.StorageKey == nil || *book.StorageKey == "" {
		return nil, fmt.Errorf("book has no uploaded file yet")
	}
	if !booktext.SupportsFormat(book.Format) {
		return nil, fmt.Errorf("%w: %s", booktext.ErrUnsupportedFormat, booktext.UnsupportedReason(book.Format))
	}
	f, _, err := w.deps.Storage.Open(ctx, *book.StorageKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, fmt.Errorf("book file missing from storage: %s", *book.StorageKey)
		}
		return nil, fmt.Errorf("open book file: %w", err)
	}
	defer func() { _ = f.Close() }()
	size, err := w.deps.Storage.Stat(ctx, *book.StorageKey)
	if err != nil {
		return nil, fmt.Errorf("stat book file: %w", err)
	}
	chapters, err := booktext.Extract(book.Format, f, size)
	if err != nil {
		return nil, fmt.Errorf("extract %s: %w", book.Format, err)
	}
	if len(chapters) == 0 {
		return nil, fmt.Errorf("book yielded no chapters")
	}
	return chapters, nil
}
