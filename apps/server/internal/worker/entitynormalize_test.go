package worker

import (
	"strings"
	"testing"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/booktext"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// TestParseChapterMentionsBackfillsCoordinates 验证坐标回填：
// LLM 只给 surface + para_index，char_start/char_end 必须由服务端用
// 字符串查找**确定性**算出（按 rune 计，不是字节）。
//
// 为什么必须按 rune：中文段落里「达西」是 2 个 rune 但 6 个字节，
// 若按字节算坐标，UI 高亮会错位到别的字符上。
func TestParseChapterMentionsBackfillsCoordinates(t *testing.T) {
	// 段落结构：两段，第二段含中文人名。
	src := "Elizabeth saw him.\n\n达西先生走了进来，达西跟在后面。"
	chunk := store.TranslationChunk{ChunkIndex: 0, ChapterIndex: 0, SourceText: src}
	raw := `{"mentions":[
		{"surface":"Elizabeth","para_index":0},
		{"surface":"达西先生","para_index":1},
		{"surface":"达西","para_index":1}
	]}`
	var logs []string
	cm := parseChapterMentions(raw, chunk, func(msg string, args ...any) {
		logs = append(logs, msg)
	})
	if len(cm.mentions) != 3 {
		t.Fatalf("mentions = %d, want 3", len(cm.mentions))
	}
	// Elizabeth 在段落 0 开头。
	m0 := cm.mentions[0]
	if m0.CharStart != 0 || m0.CharEnd != len([]rune("Elizabeth")) {
		t.Fatalf("Elizabeth 坐标 = (%d,%d), want (0,%d)",
			m0.CharStart, m0.CharEnd, len([]rune("Elizabeth")))
	}
	// 达西先生 是段落 1 的开头（rune 偏移 0）。
	m1 := cm.mentions[1]
	if m1.CharStart != 0 || m1.CharEnd != len([]rune("达西先生")) {
		t.Fatalf("达西先生 坐标 = (%d,%d), want (0,%d)",
			m1.CharStart, m1.CharEnd, len([]rune("达西先生")))
	}
	// 达西 在「达西先生走了进来，」之后：rune 偏移 = len("达西先生走了进来，")。
	wantStart := len([]rune("达西先生走了进来，"))
	m2 := cm.mentions[2]
	if m2.CharStart != wantStart || m2.CharEnd != wantStart+len([]rune("达西")) {
		t.Fatalf("达西 坐标 = (%d,%d), want (%d,%d)",
			m2.CharStart, m2.CharEnd, wantStart, wantStart+len([]rune("达西")))
	}
	if len(logs) != 0 {
		t.Fatalf("不应有丢弃日志: %v", logs)
	}
}

// TestParseChapterMentionsDropsHallucination 验证幻觉过滤：
// LLM 抽出原文里不存在的写法时，必须丢弃而不是落库。
//
// 假数据比漏数据危害大：假 mention 会聚类出假实体，
// 用户看到「书里根本没这个人」会直接判定功能不可用。
func TestParseChapterMentionsDropsHallucination(t *testing.T) {
	src := "Darcy walked in.\n\nElizabeth smiled."
	chunk := store.TranslationChunk{ChunkIndex: 0, ChapterIndex: 0, SourceText: src}
	raw := `{"mentions":[
		{"surface":"Darcy","para_index":0},
		{"surface":"Wickham","para_index":1},
		{"surface":"Elizabeth","para_index":5}
	]}`
	var logs []string
	cm := parseChapterMentions(raw, chunk, func(msg string, args ...any) {
		logs = append(logs, msg)
	})
	// Wickham 不在原文（幻觉），Elizabeth 的 para_index 越界：都应被丢弃。
	if len(cm.mentions) != 1 {
		t.Fatalf("mentions = %d, want 1（幻觉与越界都应丢弃）", len(cm.mentions))
	}
	if cm.mentions[0].Surface != "Darcy" {
		t.Fatalf("幸存 mention = %q, want Darcy", cm.mentions[0].Surface)
	}
	if len(logs) != 2 {
		t.Fatalf("应有 2 条丢弃日志, got %d: %v", len(logs), logs)
	}
}

// TestStripCodeFence 验证 markdown 围栏剥离。
//
// 尽管 prompt 明确说「no markdown fences」，仍有模型习惯性裹 ```json。
// 剥掉它再解析，比「严格要求不带围栏」的 prompt 技巧更可靠。
func TestStripCodeFence(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`{"mentions":[]}`, `{"mentions":[]}`},
		{"```json\n{\"mentions\":[]}\n```", `{"mentions":[]}`},
		{"```\n{\"mentions\":[]}\n```", `{"mentions":[]}`},
		{"  ```json\n{\"a\":1}\n```  ", `{"a":1}`},
	}
	for _, c := range cases {
		if got := stripCodeFence(c.in); got != c.want {
			t.Errorf("stripCodeFence(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestEntityChunkInputHashStable 验证幂等键的稳定性与敏感性。
//
// 相同输入必须产生相同 hash（断点续跑复用的前提）；
// 模型或原文变化必须产生不同 hash（否则复用错误的抽取结果）。
func TestEntityChunkInputHashStable(t *testing.T) {
	ch := booktext.Chapter{Index: 0, Paragraphs: []string{"Chapter text about Darcy."}}
	opts := entityNormalizeOptions{Model: "m1"}
	h1 := entityChunkInputHash(ch, opts)
	h2 := entityChunkInputHash(ch, opts)
	if h1 != h2 {
		t.Fatalf("相同输入 hash 不同: %s vs %s（幂等失效）", h1, h2)
	}
	// 模型变化 → hash 必须变。
	opts2 := entityNormalizeOptions{Model: "m2"}
	if h1 == entityChunkInputHash(ch, opts2) {
		t.Fatal("模型变化后 hash 未变（会复用旧模型的抽取结果）")
	}
	// 原文变化 → hash 必须变。
	ch2 := booktext.Chapter{Index: 0, Paragraphs: []string{"Chapter text about Elizabeth."}}
	if h1 == entityChunkInputHash(ch2, opts) {
		t.Fatal("原文变化后 hash 未变（会复用错误章节的结果）")
	}
}

// TestSplitParagraphsRoundTrip 验证段落切分与 joinParagraphs 互逆。
//
// para_index 是 LLM 与服务端的契约锚点：LLM 按「空行分隔」数段落，
// 服务端必须按**同一规则**切回，否则坐标全部错位。
func TestSplitParagraphsRoundTrip(t *testing.T) {
	paras := []string{"First para.", "第二段。", "Third para here."}
	joined := strings.Join(paras, "\n\n")
	got := splitParagraphs(joined)
	if len(got) != len(paras) {
		t.Fatalf("段落数 = %d, want %d", len(got), len(paras))
	}
	for i := range paras {
		if got[i] != paras[i] {
			t.Errorf("段落 %d = %q, want %q", i, got[i], paras[i])
		}
	}
	// 空文本返回 nil（空章标 skipped，不进解析）。
	if splitParagraphs("") != nil {
		t.Fatal("空文本应返回 nil")
	}
}

// TestParseChapterMentionsAdjacentParaFallbackAndNoiseFilter 验证：
// 1. JSON 前后带说明文字也能提取；
// 2. para_index 偏 1 段时能通过相邻段兜底回填；
// 3. 通用亲属/尊称噪音（「妈妈」「先生」「宝贝」）会被过滤。
func TestParseChapterMentionsAdjacentParaFallbackAndNoiseFilter(t *testing.T) {
	src := "克里斯钦走进房间。\n\n安娜抬头看他。\n\n妈妈打来电话，先生也在旁边，宝贝。"
	chunk := store.TranslationChunk{ChunkIndex: 0, ChapterIndex: 1, SourceText: src}
	raw := `Result: {"mentions":[
		{"surface":"克里斯钦","para_index":1},
		{"surface":"安娜","para_index":1},
		{"surface":"妈妈","para_index":2},
		{"surface":"先生","para_index":2},
		{"surface":"宝贝","para_index":2}
	]} done.`
	cm := parseChapterMentions(raw, chunk, func(string, ...any) {})
	if len(cm.mentions) != 2 {
		t.Fatalf("mentions = %d, want 2 (2 valid, 3 noise filtered): %+v", len(cm.mentions), cm.mentions)
	}
	if cm.mentions[0].Surface != "克里斯钦" || cm.mentions[0].ParaIndex != 0 {
		t.Errorf("克里斯钦 应通过相邻段兜底定位到 para 0, got %+v", cm.mentions[0])
	}
	if cm.mentions[1].Surface != "安娜" || cm.mentions[1].ParaIndex != 1 {
		t.Errorf("安娜 应定位到 para 1, got %+v", cm.mentions[1])
	}
}

// TestBuildNumberedWindowsSplitsLongChapterPreservingParaIndex 验证超长章分窗保留全局段落号。
func TestBuildNumberedWindowsSplitsLongChapterPreservingParaIndex(t *testing.T) {
	paras := make([]string, 10)
	for i := range paras {
		paras[i] = strings.Repeat("字", 80)
	}
	wins := buildNumberedWindows(paras, 100, 200)
	if len(wins) < 2 {
		t.Fatalf("应拆分成多个窗口, got %d", len(wins))
	}
	if !strings.HasPrefix(wins[0], "[0] ") {
		t.Errorf("首个窗口应从 [0] 开始: %q", wins[0][:20])
	}
	if !strings.Contains(wins[len(wins)-1], "[9] ") {
		t.Errorf("末尾窗口应保留全局段落号 [9]: %q", wins[len(wins)-1])
	}
}

func TestParseChapterMentionsV3NamesBackfill(t *testing.T) {
	src := "达西先生走进了客厅。\n\n伊丽莎白没有看达西，也没有理会他。"
	chunk := store.TranslationChunk{ChunkIndex: 0, ChapterIndex: 2, SourceText: src}
	raw := `{"names":["达西先生","达西","伊丽莎白","不存在的幻觉人物"]}`
	var logs []string
	cm := parseChapterMentions(raw, chunk, func(msg string, args ...any) {
		logs = append(logs, msg)
	})
	if len(cm.mentions) != 3 {
		t.Fatalf("mentions = %d, want 3: %+v", len(cm.mentions), cm.mentions)
	}
	if len(logs) != 1 {
		t.Fatalf("expected 1 hallucination log, got %d: %v", len(logs), logs)
	}
}
