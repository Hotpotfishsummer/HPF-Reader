package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/clipper"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/storage"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

type clipURLRequest struct {
	URL    string  `json:"url"`
	Title  *string `json:"title,omitempty"`
	Author *string `json:"author,omitempty"`
}

type clipRSSPreviewRequest struct {
	URL string `json:"url"`
}

type clipRSSDigestRequest struct {
	FeedURL  string   `json:"feedUrl,omitempty"`
	URLs     []string `json:"urls,omitempty"`
	Title    *string  `json:"title,omitempty"`
	Author   *string  `json:"author,omitempty"`
	MaxItems int      `json:"maxItems,omitempty"`
}

type clipBookResponse struct {
	Book         bookDTO `json:"book"`
	ChapterCount int     `json:"chapterCount"`
	ImageCount   int     `json:"imageCount"`
	Deduplicated bool    `json:"deduplicated"`
}

// handleClipURL 抓取单个网页文章、打包为 EPUB 并直接入库到用户云端书库。
func (s *Server) handleClipURL(w http.ResponseWriter, r *http.Request) {
	claims, _ := claimsFrom(r.Context())
	var req clipURLRequest
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid JSON body: "+err.Error(), nil)
		return
	}
	targetURL := strings.TrimSpace(req.URL)
	if targetURL == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "url is required", nil)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	art, err := clipper.FetchArticle(ctx, targetURL, clipper.Options{Timeout: 20 * time.Second})
	if err != nil {
		writeError(w, http.StatusBadGateway, codeInvalidRequest, "clip failed: "+err.Error(), nil)
		return
	}

	title := art.Title
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		title = strings.TrimSpace(*req.Title)
	}
	author := art.Author
	if req.Author != nil && strings.TrimSpace(*req.Author) != "" {
		author = strings.TrimSpace(*req.Author)
	}
	if author == "" {
		author = art.SiteName
	}

	epubBytes, err := clipper.BuildEPUB(title, author, []*clipper.Article{art})
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "failed to package epub: "+err.Error(), nil)
		return
	}

	s.saveClippedEPUB(w, r, claims.UserID, title, author, epubBytes, 1, len(art.Images))
}

// handleClipRSSPreview 抓取并预览 RSS 2.0 / Atom 订阅源条目列表。
func (s *Server) handleClipRSSPreview(w http.ResponseWriter, r *http.Request) {
	var req clipRSSPreviewRequest
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid JSON body: "+err.Error(), nil)
		return
	}
	targetURL := strings.TrimSpace(req.URL)
	if targetURL == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "url is required", nil)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	feed, err := clipper.FetchFeed(ctx, targetURL, clipper.Options{Timeout: 20 * time.Second})
	if err != nil {
		writeError(w, http.StatusBadGateway, codeInvalidRequest, "feed fetch failed: "+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, feed)
}

// handleClipRSSDigest 将 RSS 订阅源最新 N 篇或选定多篇 URL 打包成一本多章节合集 EPUB 入库。
func (s *Server) handleClipRSSDigest(w http.ResponseWriter, r *http.Request) {
	claims, _ := claimsFrom(r.Context())
	var req clipRSSDigestRequest
	if err := decodeJSON(w, r, &req, 128<<10); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid JSON body: "+err.Error(), nil)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	urls := make([]string, 0, 12)
	title := ""
	author := ""

	if len(req.URLs) > 0 {
		for _, u := range req.URLs {
			if s := strings.TrimSpace(u); s != "" {
				urls = append(urls, s)
			}
			if len(urls) >= 12 {
				break
			}
		}
	} else if strings.TrimSpace(req.FeedURL) != "" {
		feed, err := clipper.FetchFeed(ctx, strings.TrimSpace(req.FeedURL), clipper.Options{Timeout: 20 * time.Second})
		if err != nil {
			writeError(w, http.StatusBadGateway, codeInvalidRequest, "feed fetch failed: "+err.Error(), nil)
			return
		}
		maxItems := req.MaxItems
		if maxItems <= 0 {
			maxItems = 5
		}
		if maxItems > 12 {
			maxItems = 12
		}
		title = fmt.Sprintf("%s (%s)", feed.Title, time.Now().Format("2006-01-02"))
		author = feed.Title
		for _, it := range feed.Items {
			if strings.TrimSpace(it.Link) != "" {
				urls = append(urls, strings.TrimSpace(it.Link))
			}
			if len(urls) >= maxItems {
				break
			}
		}
	}

	if len(urls) == 0 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "at least one url or feedUrl with items is required", nil)
		return
	}

	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		title = strings.TrimSpace(*req.Title)
	}
	if req.Author != nil && strings.TrimSpace(*req.Author) != "" {
		author = strings.TrimSpace(*req.Author)
	}

	articles := make([]*clipper.Article, 0, len(urls))
	totalImages := 0
	for _, u := range urls {
		art, err := clipper.FetchArticle(ctx, u, clipper.Options{Timeout: 15 * time.Second, MaxImages: 8})
		if err != nil {
			continue
		}
		articles = append(articles, art)
		totalImages += len(art.Images)
	}
	if len(articles) == 0 {
		writeError(w, http.StatusBadGateway, codeInvalidRequest, "could not fetch any readable article from the provided URLs", nil)
		return
	}
	if title == "" {
		title = fmt.Sprintf("RSS Digest (%s)", time.Now().Format("2006-01-02"))
	}
	if author == "" {
		author = articles[0].SiteName
	}

	epubBytes, err := clipper.BuildEPUB(title, author, articles)
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "failed to package digest epub: "+err.Error(), nil)
		return
	}

	s.saveClippedEPUB(w, r, claims.UserID, title, author, epubBytes, len(articles), totalImages)
}

// saveClippedEPUB 将生成的 EPUB 字节写入存储并绑定为用户的云端书籍（支持配额检查与内容去重）。
func (s *Server) saveClippedEPUB(
	w http.ResponseWriter,
	r *http.Request,
	userID string,
	title string,
	author string,
	epubBytes []byte,
	chapterCount int,
	imageCount int,
) {
	sum := sha256.Sum256(epubBytes)
	hash := "sha256:" + hex.EncodeToString(sum[:])
	size := int64(len(epubBytes))

	if ok := s.ensureStorageQuota(w, r, userID, size); !ok {
		return
	}

	var authorPtr *string
	if strings.TrimSpace(author) != "" {
		a := strings.TrimSpace(author)
		authorPtr = &a
	}
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}

	dedup := false
	book, err := s.store.CreateBook(r.Context(), store.BookCreateInput{
		UserID:       userID,
		Title:        title,
		Author:       authorPtr,
		Format:       "epub",
		ContentHash:  &hash,
		ReadingState: "unread",
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			// 已存在同内容剪藏：查找已有条目直接返回
			books, _, listErr := s.store.ListBooks(r.Context(), store.ListBooksParams{UserID: userID, Limit: 200})
			if listErr == nil {
				for _, b := range books {
					if b.FileHash != nil && *b.FileHash == hash {
						writeJSON(w, http.StatusOK, clipBookResponse{
							Book:         toBookDTO(b),
							ChapterCount: chapterCount,
							ImageCount:   imageCount,
							Deduplicated: true,
						})
						return
					}
				}
			}
			writeError(w, http.StatusConflict, codeConflict, "this article was already clipped", nil)
			return
		}
		writeStoreError(w, err)
		return
	}

	key := storage.KeyForHash(hash)
	if existing, err := s.store.GetBookFile(r.Context(), hash); err == nil {
		if _, statErr := s.storage.Stat(r.Context(), existing.StorageKey); statErr == nil {
			dedup = true
			key = existing.StorageKey
			size = existing.SizeBytes
		}
	}
	if !dedup {
		if _, err := s.storage.Put(r.Context(), key, bytes.NewReader(epubBytes)); err != nil {
			s.log.Error("store clipped epub", "error", err, "book_id", book.ID)
			writeError(w, http.StatusInternalServerError, codeInternal, "could not store clipped epub", nil)
			return
		}
	}
	if _, _, err := s.store.EnsureBookFile(r.Context(), hash, key, size); err != nil {
		writeStoreError(w, err)
		return
	}
	attached, err := s.store.AttachBookFile(r.Context(), userID, book.ID, hash, size)
	if err != nil {
		writeAttachError(w, err, hash)
		return
	}

	s.metrics.IncUpload(dedup)
	writeJSON(w, http.StatusCreated, clipBookResponse{
		Book:         toBookDTO(store.BookWithProgress{Book: attached}),
		ChapterCount: chapterCount,
		ImageCount:   imageCount,
		Deduplicated: dedup,
	})
}
