package worker

import (
	"context"
	"errors"
	"fmt"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// 任务级哨兵错误。
var (
	// errNotImplemented 表示该 kind 的执行器还没接上（骨架阶段）。
	errNotImplemented = errors.New("worker: executor not implemented yet")
	// errUnknownKind 表示 ai_jobs.kind 是未知取值。
	errUnknownKind = errors.New("worker: unknown job kind")
)

// normalizeResult 是 entity_normalize 任务的 result 形态。
type normalizeResult struct {
	// Status 说明本阶段进度：ok / partial（配额耗尽暂停时已完成的块保留）。
	Status string `json:"status"`
	// TotalChunks / DoneChunks 与 book_translate 保持一致的进度语义。
	TotalChunks int `json:"totalChunks"`
	DoneChunks  int `json:"doneChunks"`
	// EntityCount 是抽取到的实体数。
	EntityCount int `json:"entityCount"`
	// MergedCount 是自动合并的对数（每对都要能在 correction 日志里被拆开）。
	MergedCount int `json:"mergedCount"`
	// ReplayedCorrections 是本次重放的用户修正事件数。
	// **重放是核心语义**：重跑不能冲掉用户的人工修改（80 号调研 §A7）。
	ReplayedCorrections int `json:"replayedCorrections"`
	// CooccurEdges 是本次重建的共现弱边数（零 LLM，见 cooccur.go）。
	CooccurEdges int `json:"cooccurEdges"`
	// SemanticEdges 是本次 LLM 抽取的语义关系边数（见 relations_extract.go）。
	SemanticEdges int `json:"semanticEdges,omitempty"`
}

// summarizeResult 是 summarize 任务的 result 形态（骨架）。
type summarizeResult struct {
	Status       string `json:"status"`
	TotalChunks  int    `json:"totalChunks"`
	DoneChunks   int    `json:"doneChunks"`
	SummaryChars int    `json:"summaryChars"`
}

// runSummarize 是 summarize 的骨架实现。
//
// 优先级最低：摘要不影响正确性，只是锦上添花。
// 与 book_translate 共享同一套分块/断点续跑结构，实现时直接复用 chunk 表即可，
// 只需把 feature 换成 "summarize" 以便配额按功能分别统计。
func (w *Worker) runSummarize(ctx context.Context, job store.AIJob) (summarizeResult, error) {
	if job.BookID == nil {
		return summarizeResult{}, fmt.Errorf("summarize requires bookId")
	}
	return summarizeResult{Status: "not_implemented"},
		fmt.Errorf("%w: summarize", errNotImplemented)
}
