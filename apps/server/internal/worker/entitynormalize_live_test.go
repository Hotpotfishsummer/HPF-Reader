package worker

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/ai"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/booktext"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/normalize"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// TestEntityExtractLiveGateway 用真实本地网关（如 http://127.0.0.1:3425）验证
// 生产级 extractChapterMentions → parseChapterMentions → Cluster → buildCooccurRelations 全链路。
// 仅在设置 HPF_LIVE_GATEWAY 环境变量时运行，常规 CI/单测自动跳过。
func TestEntityExtractLiveGateway(t *testing.T) {
	gw := os.Getenv("HPF_LIVE_GATEWAY")
	if gw == "" {
		t.Skip("HPF_LIVE_GATEWAY not set; skipping live gateway test")
	}
	model := os.Getenv("HPF_LIVE_MODEL")
	if model == "" {
		model = "remote-magpie/zcode/GLM-5.3-Flash"
	}

	epubPath := filepath.Join("..", "..", "..", "..", "spikes", "character-graph", "book1.epub")
	f, err := os.Open(epubPath)
	if err != nil {
		t.Fatalf("open epub: %v", err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		t.Fatalf("stat epub: %v", err)
	}
	chapters, err := booktext.ExtractEPUB(f, fi.Size())
	if err != nil {
		t.Fatalf("extract epub: %v", err)
	}
	if len(chapters) < 2 {
		t.Fatalf("expected >= 2 chapters, got %d", len(chapters))
	}

	tr, err := ai.New(ai.Config{
		Provider: "openai",
		BaseURL:  gw,
		APIKey:   "local-dev",
		Model:    model,
		Timeout:  120 * time.Second,
	})
	if err != nil {
		t.Fatalf("ai.New: %v", err)
	}
	w := &Worker{
		deps: Deps{
			Translator: tr,
			Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		},
	}

	opts := entityNormalizeOptions{Model: model}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	var allMentions []store.Mention
	var dropped int
	for _, ch := range chapters[:2] {
		chunk := store.TranslationChunk{
			ChunkIndex:   ch.Index,
			ChapterIndex: ch.Index,
			SourceText:   ch.Text(),
		}
		raw, usage, err := w.extractChapterMentions(ctx, chunk, nil, opts)
		if err != nil {
			t.Fatalf("chapter %d extractChapterMentions failed: %v", ch.Index, err)
		}
		cm := parseChapterMentions(raw, chunk, func(msg string, args ...any) {
			dropped++
		})
		t.Logf("chapter %d (%s): paras=%d mentions=%d dropped=%d usage=(in=%d out=%d)",
			ch.Index, ch.Title, len(ch.Paragraphs), len(cm.mentions), dropped, usage.InputTokens, usage.OutputTokens)
		allMentions = append(allMentions, cm.mentions...)
	}

	if len(allMentions) == 0 {
		t.Fatalf("expected mentions from chapters[0..1], got 0")
	}

	counts := map[string]int{}
	for _, m := range allMentions {
		counts[m.Surface]++
	}
	forms := make([]normalize.Form, 0, len(counts))
	for s, n := range counts {
		forms = append(forms, normalize.Form{Surface: s, Count: n})
	}
	groups := normalize.Cluster(forms)

	keyToID := map[string]string{}
	for _, g := range groups {
		for _, mem := range g.Members {
			keyToID[normalize.Normalize(mem.Surface).NormKey] = g.Canonical
		}
	}
	for i := range allMentions {
		if id, ok := keyToID[normalize.Normalize(allMentions[i].Surface).NormKey]; ok {
			eid := id
			allMentions[i].EntityID = &eid
		}
	}
	edges := buildCooccurRelations(allMentions)
	t.Logf("clustered groups=%d cooccur edges=%d", len(groups), len(edges))
	for i, g := range groups {
		if i >= 10 {
			break
		}
		t.Logf("  group %d: canonical=%q members=%v", i+1, g.Canonical, g.Members)
	}
}
