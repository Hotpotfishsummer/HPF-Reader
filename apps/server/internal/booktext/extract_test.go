package booktext

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

func TestSupportsFormat(t *testing.T) {
	supported := []string{"epub", "EPUB", ".txt", "mobi", "azw3", "fb2", "html", "md"}
	for _, f := range supported {
		if !SupportsFormat(f) {
			t.Errorf("expected format %q to be supported", f)
		}
	}
	unsupported := []string{"pdf", "PDF", "cbz", "unknown", ""}
	for _, f := range unsupported {
		if SupportsFormat(f) {
			t.Errorf("expected format %q to be unsupported", f)
		}
	}
}

func TestExtractUnsupportedPDFAndCBZ(t *testing.T) {
	buf := bytes.NewReader([]byte("%PDF-1.7\n"))
	_, err := Extract("pdf", buf, int64(buf.Len()))
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for pdf, got %v", err)
	}
	if !strings.Contains(err.Error(), "PDF") || !strings.Contains(err.Error(), "图片") {
		t.Errorf("expected pdf error to explain image-based pdf limitation, got %q", err.Error())
	}

	cbzBuf := bytes.NewReader([]byte("PK\x03\x04"))
	_, err = Extract("cbz", cbzBuf, int64(cbzBuf.Len()))
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for cbz, got %v", err)
	}
}

func TestExtractTXT_UTF8Chapters(t *testing.T) {
	raw := []byte("这是一段前言。\n\n第一章 初遇\n张三走进了茶馆。\n李四向他挥手。\n\n第二章 离别\n天色渐晚，两人道别。\n")
	r := bytes.NewReader(raw)
	chs, err := Extract("txt", r, int64(len(raw)))
	if err != nil {
		t.Fatalf("Extract txt: %v", err)
	}
	if len(chs) != 3 {
		t.Fatalf("expected 3 chapters (intro + 2 chapters), got %d: %+v", len(chs), chs)
	}
	if chs[0].Title != "前言" || chs[0].Paragraphs[0] != "这是一段前言。" {
		t.Errorf("unexpected intro chapter: %+v", chs[0])
	}
	if chs[1].Title != "第一章 初遇" || len(chs[1].Paragraphs) != 2 {
		t.Errorf("unexpected chapter 1: %+v", chs[1])
	}
	if chs[2].Title != "第二章 离别" || chs[2].Paragraphs[0] != "天色渐晚，两人道别。" {
		t.Errorf("unexpected chapter 2: %+v", chs[2])
	}
}

func TestExtractTXT_GB18030AndUTF16(t *testing.T) {
	src := "第一章 编码测试\n这是一段简体中文小说内容，用于验证 GB18030 自动识别。\n"
	gbBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("encode gb18030: %v", err)
	}
	chs, err := Extract("txt", bytes.NewReader(gbBytes), int64(len(gbBytes)))
	if err != nil {
		t.Fatalf("Extract gb18030 txt: %v", err)
	}
	if len(chs) != 1 || !strings.Contains(chs[0].Text(), "简体中文小说内容") {
		t.Fatalf("gb18030 decode mismatch: %+v", chs)
	}

	utf16Bytes, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("encode utf16: %v", err)
	}
	chs2, err := Extract("txt", bytes.NewReader(utf16Bytes), int64(len(utf16Bytes)))
	if err != nil {
		t.Fatalf("Extract utf16 txt: %v", err)
	}
	if len(chs2) != 1 || !strings.Contains(chs2[0].Text(), "简体中文小说内容") {
		t.Fatalf("utf16 decode mismatch: %+v", chs2)
	}
}

func TestExtractTXT_NoHeadingsFallback(t *testing.T) {
	para := strings.Repeat("这是一段没有章节标题的正文。", 120) // ~1680 runes
	raw := []byte(para + "\n\n" + para + "\n\n" + para)
	chs, err := Extract("txt", bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Extract txt fallback: %v", err)
	}
	if len(chs) < 2 {
		t.Fatalf("expected long txt without headings to split into multiple sections, got %d", len(chs))
	}
}

func TestExtractFB2_PlainAndZip(t *testing.T) {
	fb2XML := `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description><title-info><book-title>测试书</book-title></title-info></description>
  <body>
    <section>
      <title><p>Chapter One</p></title>
      <p>Elizabeth walked across the meadow.</p>
      <p>Darcy watched from afar.</p>
    </section>
    <section>
      <title><p>Chapter Two</p></title>
      <p>The letter arrived at dawn.</p>
    </section>
  </body>
  <body name="notes">
    <section><p>Footnote should be skipped.</p></section>
  </body>
  <binary id="cover.jpg" content-type="image/jpeg">AAAA</binary>
</FictionBook>`

	chs, err := Extract("fb2", bytes.NewReader([]byte(fb2XML)), int64(len(fb2XML)))
	if err != nil {
		t.Fatalf("Extract fb2: %v", err)
	}
	if len(chs) != 2 {
		t.Fatalf("expected 2 fb2 chapters, got %d: %+v", len(chs), chs)
	}
	if chs[0].Title != "Chapter One" || len(chs[0].Paragraphs) != 2 {
		t.Errorf("unexpected fb2 ch0: %+v", chs[0])
	}
	if strings.Contains(chs[0].Text()+chs[1].Text(), "Footnote") || strings.Contains(chs[0].Text()+chs[1].Text(), "AAAA") {
		t.Errorf("notes or binary leaked into fb2 chapters: %+v", chs)
	}

	// 测试 ZIP 包装的 .fb2.zip
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, err := zw.Create("book.fb2")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	_, _ = w.Write([]byte(fb2XML))
	_ = zw.Close()

	zchs, err := Extract("fb2", bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil {
		t.Fatalf("Extract fb2.zip: %v", err)
	}
	if len(zchs) != 2 {
		t.Fatalf("expected 2 chapters from fb2.zip, got %d", len(zchs))
	}
}

func TestExtractMDAndHTML(t *testing.T) {
	md := "# 第一章 开始\n\n第一段内容。\n\n## 第二章 继续\n\n第二段内容。\n"
	chs, err := Extract("md", bytes.NewReader([]byte(md)), int64(len(md)))
	if err != nil {
		t.Fatalf("Extract md: %v", err)
	}
	if len(chs) != 2 || chs[0].Title != "第一章 开始" || chs[1].Title != "第二章 继续" {
		t.Fatalf("unexpected md chapters: %+v", chs)
	}

	htmlDoc := "<html><body><h1>Part 1</h1><p>Alpha text.</p><h1>Part 2</h1><p>Beta text.</p></body></html>"
	hchs, err := Extract("html", bytes.NewReader([]byte(htmlDoc)), int64(len(htmlDoc)))
	if err != nil {
		t.Fatalf("Extract html: %v", err)
	}
	if len(hchs) != 2 || !strings.Contains(hchs[0].Text(), "Alpha text.") || !strings.Contains(hchs[1].Text(), "Beta text.") {
		t.Fatalf("unexpected html chapters: %+v", hchs)
	}
}

// buildSyntheticMOBI 构造一个最小合法 PalmDB + MOBI 文件供单测使用。
func buildSyntheticMOBI(compression uint16, encryption uint16, textRecords [][]byte, textLength uint32, trailingFlags uint16) []byte {
	rec0 := make([]byte, 248)
	binary.BigEndian.PutUint16(rec0[0:2], compression)
	binary.BigEndian.PutUint32(rec0[4:8], textLength)
	binary.BigEndian.PutUint16(rec0[8:10], uint16(len(textRecords)))
	binary.BigEndian.PutUint16(rec0[10:12], 4096)
	binary.BigEndian.PutUint16(rec0[12:14], encryption)
	copy(rec0[16:20], "MOBI")
	binary.BigEndian.PutUint32(rec0[20:24], 232) // headerLen
	binary.BigEndian.PutUint32(rec0[28:32], 65001) // UTF-8
	binary.BigEndian.PutUint16(rec0[242:244], trailingFlags)

	records := make([][]byte, 0, 1+len(textRecords))
	records = append(records, rec0)
	records = append(records, textRecords...)

	headerSize := 78 + len(records)*8
	var out bytes.Buffer
	pdbHdr := make([]byte, 78)
	copy(pdbHdr[0:8], "TestBook")
	copy(pdbHdr[60:68], "BOOKMOBI")
	binary.BigEndian.PutUint16(pdbHdr[76:78], uint16(len(records)))
	out.Write(pdbHdr)

	offset := uint32(headerSize)
	for i, rec := range records {
		var entry [8]byte
		binary.BigEndian.PutUint32(entry[0:4], offset)
		binary.BigEndian.PutUint32(entry[4:8], uint32(i))
		out.Write(entry[:])
		offset += uint32(len(rec))
	}
	for _, rec := range records {
		out.Write(rec)
	}
	return out.Bytes()
}

func TestExtractMOBI_UncompressedAndPagebreak(t *testing.T) {
	html := `<html><body><h1>第一章</h1><p>林黛玉进贾府。</p><mbp:pagebreak/><h1>第二章</h1><p>贾宝玉摔玉。</p></body></html>`
	raw := buildSyntheticMOBI(1, 0, [][]byte{[]byte(html)}, uint32(len(html)), 0)

	chs, err := Extract("mobi", bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Extract mobi: %v", err)
	}
	if len(chs) != 2 {
		t.Fatalf("expected 2 mobi chapters split by mbp:pagebreak, got %d: %+v", len(chs), chs)
	}
	if !strings.Contains(chs[0].Text(), "林黛玉进贾府") || !strings.Contains(chs[1].Text(), "贾宝玉摔玉") {
		t.Errorf("unexpected mobi chapter contents: %+v", chs)
	}
}

func TestExtractMOBI_PalmDOCLZ77AndTrailing(t *testing.T) {
	// 构造含 PalmDOC LZ77 压缩的记录：
	// "<p>Hello" + (0x80|('w'->space+char 0xF7)) + "orld</p>"
	// 用简单字面量 + space-char 编码（0xC0|'w' = 0xF7 → " w"）验证 LZ77 解码器 + trailing multibyte 剥离。
	compressed := []byte{'<', 'p', '>', 'H', 'e', 'l', 'l', 'o', 0xC0 | 'w', 'o', 'r', 'l', 'd', '<', '/', 'p', '>'}
	// 附加 2 字节 multibyte trailing（trailingFlags=1，末字节低 2 位 = 1 → 剥离 1+1=2 字节）
	withTrailing := append(append([]byte{}, compressed...), 0xAA, 0x01)
	raw := buildSyntheticMOBI(2, 0, [][]byte{withTrailing}, uint32(len("<p>Hello world</p>")), 1)

	chs, err := Extract("azw3", bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Extract azw3: %v", err)
	}
	if len(chs) != 1 || chs[0].Text() != "Hello world" {
		t.Fatalf("unexpected azw3 text: %+v", chs)
	}
}

func TestExtractMOBI_DRMRejected(t *testing.T) {
	raw := buildSyntheticMOBI(1, 2, [][]byte{[]byte("encrypted")}, 9, 0)
	_, err := Extract("mobi", bytes.NewReader(raw), int64(len(raw)))
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for DRM mobi, got %v", err)
	}
	if !strings.Contains(err.Error(), "DRM") {
		t.Errorf("expected DRM explanation in error, got %q", err.Error())
	}
}
