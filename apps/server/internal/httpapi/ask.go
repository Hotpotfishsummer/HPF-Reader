package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/ai"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/booktext"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/idgen"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/rag"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

const codeIndexRequired = "index_required"

// ---- DTO ----

type bookIndexStatusDTO struct {
	BookID            string  `json:"bookId"`
	Ready             bool    `json:"ready"`
	PassageCount      int     `json:"passageCount"`
	Supported         bool    `json:"supported"`
	UnsupportedReason *string `json:"unsupportedReason,omitempty"`
	ActiveJobID       *string `json:"activeJobId,omitempty"`
}

type askHistoryDTO struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type askBookRequest struct {
	Question    string          `json:"question"`
	MaxProgress *float64        `json:"maxProgress"`
	History     []askHistoryDTO `json:"history,omitempty"`
	Lang        string          `json:"lang,omitempty"`
	Model       string          `json:"model,omitempty"`
}

type recapBookRequest struct {
	MaxProgress *float64 `json:"maxProgress"`
	Lang        string   `json:"lang,omitempty"`
	Model       string   `json:"model,omitempty"`
}

// handleGetBookIndex 返回一本书的正文段落索引状态（GET /v1/books/{bookId}/index）。
func (s *Server) handleGetBookIndex(w http.ResponseWriter, r *http.Request) {
	claims, _ := claimsFrom(r.Context())
	bookID := r.PathValue("bookId")
	if !idgen.IsUUID(bookID) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bookId must be a UUID", nil)
		return
	}
	book, err := s.store.GetBook(r.Context(), claims.UserID, bookID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	dto := bookIndexStatusDTO{
		BookID:    book.ID,
		Supported: booktext.SupportsFormat(book.Format),
	}
	if !dto.Supported {
		reason := booktext.UnsupportedReason(book.Format)
		dto.UnsupportedReason = &reason
		writeJSON(w, http.StatusOK, dto)
		return
	}
	st, err := s.store.GetPassageIndexState(r.Context(), book.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	dto.PassageCount = st.Count
	dto.Ready = st.Count > 0 && st.SourceHash == store.PassageSourceHash(book)
	if !dto.Ready {
		if job := s.findActiveIndexJob(r.Context(), claims.UserID, book.ID); job != nil {
			dto.ActiveJobID = &job.ID
		}
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleAskBook 是防剧透 AI 问书接口（POST /v1/books/{bookId}/ask，SSE）。
//
// SSE 事件顺序：
//
//	event: sources  data: {"sources":[...]}
//	event: delta    data: {"text":"..."}
//	event: done     data: {"answer":"...","sources":[...],"model":"..."}
//	event: error    data: {"code":"...","message":"..."}
//
// 若书尚未建立正文索引，自动入队 book_index 任务并返回 409 index_required，
// 前端轮询该 jobId 完成后自动重发提问。
func (s *Server) handleAskBook(w http.ResponseWriter, r *http.Request) {
	claims, _ := claimsFrom(r.Context())
	bookID := r.PathValue("bookId")
	if !idgen.IsUUID(bookID) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bookId must be a UUID", nil)
		return
	}
	var req askBookRequest
	if err := decodeJSON(w, r, &req, 256<<10); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid JSON body: "+err.Error(), nil)
		return
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "question is required", nil)
		return
	}
	if len(question) > 2000 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "question exceeds 2000 characters", nil)
		return
	}
	if req.MaxProgress == nil || math.IsNaN(*req.MaxProgress) || *req.MaxProgress < 0 || *req.MaxProgress > 1 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "maxProgress (0..1) is required", nil)
		return
	}
	if s.translator == nil {
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "AI gateway is not configured", nil)
		return
	}

	book, gated, ok := s.loadGatedPassages(w, r, claims.UserID, bookID, *req.MaxProgress)
	if !ok {
		return
	}

	hits := rag.Search(gated, question, 6)
	selected := rag.SelectContext(gated, hits, 2, 6000)
	sources := rag.ToSources(selected)
	history := sanitizeAskHistory(req.History)

	aiReq := ai.TranslateRequest{
		Text:                 rag.BuildAskMessage(selected, history, question),
		Model:                req.Model,
		SystemPromptOverride: rag.AskSystemPrompt(book.Title, int(math.Round(*req.MaxProgress*100)), req.Lang),
	}

	s.streamAIWithQuota(w, r, claims.UserID, "ask", aiReq,
		"sources", map[string]any{"sources": sources},
		func(full string) map[string]any {
			return map[string]any{
				"answer":  full,
				"sources": sources,
				"model":   s.translator.Name(),
			}
		},
	)
}

// handleRecapBook 是「前情提要」浮卡接口（POST /v1/books/{bookId}/recap，SSE）。
//
// SSE 事件顺序：
//
//	event: meta     data: {"characters":[...],"fromProgress":0.12,"toProgress":0.25,"chapterCount":3}
//	event: delta    data: {"text":"..."}
//	event: done     data: {"recap":"...","characters":[...],"model":"..."}
//	event: error    data: {"code":"...","message":"..."}
func (s *Server) handleRecapBook(w http.ResponseWriter, r *http.Request) {
	claims, _ := claimsFrom(r.Context())
	bookID := r.PathValue("bookId")
	if !idgen.IsUUID(bookID) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bookId must be a UUID", nil)
		return
	}
	var req recapBookRequest
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid JSON body: "+err.Error(), nil)
		return
	}
	if req.MaxProgress == nil || math.IsNaN(*req.MaxProgress) || *req.MaxProgress < 0 || *req.MaxProgress > 1 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "maxProgress (0..1) is required", nil)
		return
	}
	if s.translator == nil {
		writeError(w, http.StatusServiceUnavailable, codeUnavailable, "AI gateway is not configured", nil)
		return
	}

	book, gated, ok := s.loadGatedPassages(w, r, claims.UserID, bookID, *req.MaxProgress)
	if !ok {
		return
	}
	if len(gated) == 0 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "not enough reading progress to generate recap", nil)
		return
	}

	window, fromProg := rag.RecapWindow(gated, 3, 0.15, 5000)
	chars, err := s.store.ListActiveCharacters(r.Context(), book.ID, fromProg, *req.MaxProgress, 6)
	if err != nil {
		// 活跃人物是增强信息，查库失败不阻断前情提要。
		s.log.Warn("list active characters for recap failed", "error", err, "book_id", book.ID)
		chars = []string{}
	}
	if chars == nil {
		chars = []string{}
	}

	aiReq := ai.TranslateRequest{
		Text:                 rag.BuildRecapMessage(window, chars),
		Model:                req.Model,
		SystemPromptOverride: rag.RecapSystemPrompt(book.Title, req.Lang),
	}

	s.streamAIWithQuota(w, r, claims.UserID, "recap", aiReq,
		"meta", map[string]any{
			"characters":   chars,
			"fromProgress": fromProg,
			"toProgress":   *req.MaxProgress,
			"chapterCount": countDistinctChapters(window),
		},
		func(full string) map[string]any {
			return map[string]any{
				"recap":      full,
				"characters": chars,
				"model":      s.translator.Name(),
			}
		},
	)
}

// loadGatedPassages 校验书籍归属与格式、检查正文索引（缺失则自动入队并返回 409），
// 再按 maxProgress 截断返回已读片段。返回 false 表示已写入 HTTP 错误响应。
func (s *Server) loadGatedPassages(
	w http.ResponseWriter, r *http.Request, userID, bookID string, maxProgress float64,
) (store.Book, []rag.Passage, bool) {
	ctx := r.Context()
	book, err := s.store.GetBook(ctx, userID, bookID)
	if err != nil {
		writeStoreError(w, err)
		return store.Book{}, nil, false
	}
	if !booktext.SupportsFormat(book.Format) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, booktext.UnsupportedReason(book.Format), map[string]any{
			"format": book.Format,
		})
		return store.Book{}, nil, false
	}
	if book.StorageKey == nil || *book.StorageKey == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "book has no uploaded file yet", nil)
		return store.Book{}, nil, false
	}

	st, err := s.store.GetPassageIndexState(ctx, book.ID)
	if err != nil {
		writeStoreError(w, err)
		return store.Book{}, nil, false
	}
	if st.Count == 0 || st.SourceHash != store.PassageSourceHash(book) {
		job := s.findActiveIndexJob(ctx, userID, book.ID)
		if job == nil {
			created, cErr := s.store.CreateAIJob(ctx, userID, book.ID, "book_index", nil)
			if cErr != nil {
				writeStoreError(w, cErr)
				return store.Book{}, nil, false
			}
			job = &created
		}
		writeError(w, http.StatusConflict, codeIndexRequired, "book index is being prepared", map[string]any{
			"jobId":  job.ID,
			"status": job.Status,
		})
		return store.Book{}, nil, false
	}

	raw, err := s.store.ListPassagesUpTo(ctx, book.ID, maxProgress)
	if err != nil {
		writeStoreError(w, err)
		return store.Book{}, nil, false
	}
	ps := make([]rag.Passage, len(raw))
	for i, p := range raw {
		ps[i] = rag.Passage{
			Index:         p.Index,
			ChapterIndex:  p.ChapterIndex,
			ChapterTitle:  p.ChapterTitle,
			ProgressStart: p.ProgressStart,
			ProgressEnd:   p.ProgressEnd,
			Text:          p.Text,
		}
	}
	return book, rag.Gate(ps, maxProgress), true
}

func (s *Server) findActiveIndexJob(ctx context.Context, userID, bookID string) *store.AIJob {
	jobs, err := s.store.ListAIJobs(ctx, userID, bookID, 10)
	if err != nil {
		return nil
	}
	for i := range jobs {
		j := jobs[i]
		if j.Kind == "book_index" && (j.Status == "queued" || j.Status == "running") {
			return &j
		}
	}
	return nil
}

// streamAIWithQuota 复用翻译接口的成本闸门 + SSE 推流 + 结算记账骨架。
func (s *Server) streamAIWithQuota(
	w http.ResponseWriter,
	r *http.Request,
	userID, feature string,
	aiReq ai.TranslateRequest,
	initEvent string,
	initData any,
	donePayload func(full string) map[string]any,
) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, codeInternal, "streaming is not supported by this server", nil)
		return
	}

	ctx := r.Context()
	if err := s.checkGlobalAIBudget(ctx); err != nil {
		s.metrics.IncAI(false)
		writeQuotaExceeded(w, err)
		return
	}
	reserved := int64(ai.EstimateRequestTokens(aiReq)) + 500
	if reserved < 1 {
		reserved = 1
	}
	if _, err := s.store.Reserve(ctx, userID, reserved); err != nil {
		var qe *store.ErrQuotaExceeded
		if errors.As(err, &qe) {
			s.metrics.IncAI(false)
			writeQuotaExceeded(w, err)
			return
		}
		writeStoreError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	if initEvent != "" {
		if !s.writeSSE(w, flusher, initEvent, initData) {
			s.settleAI(r, userID, feature, s.translator.Name(), reserved, ai.Usage{
				Source: ai.UsageSourceEstimated,
			}, "canceled", "client disconnected")
			return
		}
	}

	stream, errs, usageCh, err := s.translator.TranslateStreamWithUsage(ctx, aiReq)
	if err != nil {
		s.settleAI(r, userID, feature, s.translator.Name(), reserved, ai.Usage{
			Source: ai.UsageSourceEstimated,
		}, "failed", err.Error())
		s.metrics.IncAI(false)
		s.writeSSE(w, flusher, "error", map[string]any{"code": codeUnavailable, "message": err.Error()})
		return
	}

	var builder strings.Builder
	clientGone := false
	for chunk := range stream {
		builder.WriteString(chunk)
		if !s.writeSSE(w, flusher, "delta", map[string]any{"text": chunk}) {
			clientGone = true
			break
		}
	}
	streamErr := <-errs
	usage := <-usageCh

	status := "ok"
	var errMsg string
	switch {
	case clientGone:
		status = "canceled"
		errMsg = "client disconnected"
	case streamErr != nil && !errors.Is(streamErr, context.Canceled):
		status = "failed"
		errMsg = streamErr.Error()
	}
	s.settleAI(r, userID, feature, s.translator.Name(), reserved, usage, status, errMsg)

	if status == "ok" {
		s.metrics.IncAI(true)
		s.writeSSE(w, flusher, "done", donePayload(builder.String()))
		return
	}
	if !clientGone {
		s.metrics.IncAI(false)
		s.writeSSE(w, flusher, "error", map[string]any{"code": codeUnavailable, "message": errMsg})
	}
}

func sanitizeAskHistory(in []askHistoryDTO) []rag.Turn {
	if len(in) == 0 {
		return nil
	}
	const maxTurns = 6
	if len(in) > maxTurns {
		in = in[len(in)-maxTurns:]
	}
	out := make([]rag.Turn, 0, len(in))
	for _, h := range in {
		if h.Role != "user" && h.Role != "assistant" {
			continue
		}
		text := strings.TrimSpace(h.Content)
		if text == "" {
			continue
		}
		rs := []rune(text)
		if len(rs) > 600 {
			text = string(rs[:600]) + "…"
		}
		out = append(out, rag.Turn{Role: h.Role, Content: text})
	}
	return out
}

func countDistinctChapters(ps []rag.Passage) int {
	seen := make(map[int]bool)
	for _, p := range ps {
		seen[p.ChapterIndex] = true
	}
	return len(seen)
}
