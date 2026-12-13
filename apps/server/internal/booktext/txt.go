package booktext

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

// maxPlainTextBytes 限制单本纯文本/HTML/MD 读入内存的上限（64MiB），
// 足以容纳超长网文（~2000万字 UTF-8），同时防止恶意大文件撑爆内存。
const maxPlainTextBytes = 64 << 20

// chapterHeadingRe 与前端 txtParser.ts 对齐的章节标题正则：
// 覆盖中文「第X章/回/节/卷/集/幕/篇/部」、英文「Chapter/Section/Part N」及常见序章/尾声。
var chapterHeadingRe = regexp.MustCompile(
	`(?im)^[ \t\x{3000}]*(?:第[0-9一二三四五六七八九十百千万零〇两]+[章回节卷集幕篇部]|(?:Chapter|Section|Part)\s+\d+|(?:序章|序言|楔子|引子|前言|尾声|后记|番外)(?:\s+.*)?)[ \t\x{3000}：:._\-—]*[^\r\n]{0,40}$`,
)

// mdHeadingRe 匹配 Markdown 一级/二级标题。
var mdHeadingRe = regexp.MustCompile(`(?m)^#{1,2}[ \t]+(.+?)[ \t]*#*$`)

// ExtractTXT 从纯文本文件抽取章节与段落（支持 UTF-8 / UTF-16 BOM / GB18030 / Big5 自动探测）。
func ExtractTXT(r io.ReaderAt, size int64) ([]Chapter, error) {
	raw, err := readAllBounded(r, size, maxPlainTextBytes)
	if err != nil {
		return nil, fmt.Errorf("read txt: %w", err)
	}
	text := decodePlainText(raw)
	return splitTextToChapters(text, "txt"), nil
}

// ExtractMD 从 Markdown 文件抽取章节与段落（优先按 #/## 标题分章，否则回退 TXT 规则）。
func ExtractMD(r io.ReaderAt, size int64) ([]Chapter, error) {
	raw, err := readAllBounded(r, size, maxPlainTextBytes)
	if err != nil {
		return nil, fmt.Errorf("read md: %w", err)
	}
	text := normalizeNewlines(decodePlainText(raw))
	locs := mdHeadingRe.FindAllStringSubmatchIndex(text, -1)
	if len(locs) == 0 {
		return splitTextToChapters(text, "md"), nil
	}

	var chapters []Chapter
	if locs[0][0] > 0 {
		if paras := splitLinesToParagraphs(text[:locs[0][0]]); len(paras) > 0 {
			chapters = append(chapters, Chapter{
				Index:      len(chapters),
				Title:      "前言",
				Href:       "md:0",
				Paragraphs: paras,
			})
		}
	}
	for i, loc := range locs {
		title := collapseSpace(text[loc[2]:loc[3]])
		bodyStart := loc[1]
		bodyEnd := len(text)
		if i+1 < len(locs) {
			bodyEnd = locs[i+1][0]
		}
		paras := splitLinesToParagraphs(text[bodyStart:bodyEnd])
		if len(paras) == 0 && title == "" {
			continue
		}
		chapters = append(chapters, Chapter{
			Index:      len(chapters),
			Title:      title,
			Href:       fmt.Sprintf("md:%d", len(chapters)),
			Paragraphs: paras,
		})
	}
	return chapters, nil
}

// ExtractHTML 从单个 HTML/XHTML 文件抽取章节与段落。
func ExtractHTML(r io.ReaderAt, size int64) ([]Chapter, error) {
	raw, err := readAllBounded(r, size, maxPlainTextBytes)
	if err != nil {
		return nil, fmt.Errorf("read html: %w", err)
	}
	text := decodePlainText(raw)
	return extractHTMLChapters([]byte(text), "html"), nil
}

// decodePlainText 自动探测编码并解码为 UTF-8 字符串，策略与前端 txtParser.ts 保持一致：
//  1. 有 BOM 按 BOM（UTF-8 / UTF-16LE / UTF-16BE）；
//  2. 无 BOM 先判断合法 UTF-8；
//  3. 非 UTF-8 在 GB18030 与 Big5 之间按泄漏字符数（U+FFFD / PUA）打分择优，平票优先 GB18030。
func decodePlainText(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	// 1. BOM 探测
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		return string(raw[3:])
	}
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		if out, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(raw); err == nil {
			return string(out)
		}
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		if out, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder().Bytes(raw); err == nil {
			return string(out)
		}
	}
	// 2. 合法 UTF-8
	if utf8.Valid(raw) {
		return string(raw)
	}
	// 3. GB18030 vs Big5 质量打分
	gbBytes, gbErr := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	big5Bytes, big5Err := traditionalchinese.Big5.NewDecoder().Bytes(raw)
	if gbErr == nil && big5Err != nil {
		return string(gbBytes)
	}
	if big5Err == nil && gbErr != nil {
		return string(big5Bytes)
	}
	if gbErr == nil && big5Err == nil {
		gbStr, big5Str := string(gbBytes), string(big5Bytes)
		if countInvalidRunes(gbStr) <= countInvalidRunes(big5Str) {
			return gbStr
		}
		return big5Str
	}
	return strings.ToValidUTF8(string(raw), "")
}

func countInvalidRunes(s string) int {
	n := 0
	for _, r := range s {
		if r == utf8.RuneError || (r >= 0xE000 && r <= 0xF8FF) {
			n++
		}
	}
	return n
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// splitTextToChapters 按章节标题正则把纯文本切分成 Chapter 列表；
// 未命中章节标题时按段落边界累计约 3000 字符切分为多个逻辑节，保证不切断句子。
func splitTextToChapters(text string, prefix string) []Chapter {
	text = normalizeNewlines(text)
	if strings.TrimSpace(text) == "" {
		return nil
	}

	locs := chapterHeadingRe.FindAllStringIndex(text, -1)
	if len(locs) > 0 {
		var chapters []Chapter
		if locs[0][0] > 0 {
			if paras := splitLinesToParagraphs(text[:locs[0][0]]); len(paras) > 0 {
				chapters = append(chapters, Chapter{
					Index:      len(chapters),
					Title:      "前言",
					Href:       fmt.Sprintf("%s:0", prefix),
					Paragraphs: paras,
				})
			}
		}
		for i, loc := range locs {
			title := collapseSpace(text[loc[0]:loc[1]])
			bodyStart := loc[1]
			bodyEnd := len(text)
			if i+1 < len(locs) {
				bodyEnd = locs[i+1][0]
			}
			paras := splitLinesToParagraphs(text[bodyStart:bodyEnd])
			if len(paras) == 0 {
				// 标题后没有正文（例如目录页连续罗列章名），仍保留标题段避免丢内容，
				// 或如果标题本身为空则跳过。
				if title == "" {
					continue
				}
				paras = []string{title}
			}
			chapters = append(chapters, Chapter{
				Index:      len(chapters),
				Title:      title,
				Href:       fmt.Sprintf("%s:%d", prefix, len(chapters)),
				Paragraphs: paras,
			})
		}
		if len(chapters) > 0 {
			return chapters
		}
	}

	// 无明确章标题：按段落边界切分，每节目标约 3000 字符（与前端 txtParser.ts 保持同量级）。
	return chunkParagraphsToChapters(splitLinesToParagraphs(text), prefix, 3000)
}

func splitLinesToParagraphs(s string) []string {
	lines := strings.Split(s, "\n")
	paras := make([]string, 0, len(lines))
	for _, line := range lines {
		cleaned := collapseSpace(line)
		if cleaned != "" {
			paras = append(paras, cleaned)
		}
	}
	return paras
}

func chunkParagraphsToChapters(paras []string, prefix string, targetRunes int) []Chapter {
	if len(paras) == 0 {
		return nil
	}
	var (
		chapters []Chapter
		cur      []string
		curLen   int
	)
	flush := func() {
		if len(cur) == 0 {
			return
		}
		idx := len(chapters)
		chapters = append(chapters, Chapter{
			Index:      idx,
			Title:      fmt.Sprintf("第 %d 节", idx+1),
			Href:       fmt.Sprintf("%s:%d", prefix, idx),
			Paragraphs: cur,
		})
		cur = nil
		curLen = 0
	}
	for _, p := range paras {
		pLen := utf8.RuneCountInString(p)
		if len(cur) > 0 && curLen+pLen > targetRunes {
			flush()
		}
		cur = append(cur, p)
		curLen += pLen
	}
	flush()
	return chapters
}

// htmlHeadingSplitRe 用于在单文件 HTML/MOBI 没有显式 pagebreak 时，按 h1/h2 粗切章节。
var htmlHeadingSplitRe = regexp.MustCompile(`(?i)<h[12]\b`)

// extractHTMLChapters 从单个大 HTML 文档抽取章节：
// 若包含多个 h1/h2 标题则按标题切分章节，否则整体抽取后若过长按段落切节。
func extractHTMLChapters(raw []byte, prefix string) []Chapter {
	locs := htmlHeadingSplitRe.FindAllIndex(raw, -1)
	if len(locs) >= 2 {
		var chapters []Chapter
		if locs[0][0] > 0 {
			if paras, title := extractParagraphs(raw[:locs[0][0]]); len(paras) > 0 {
				chapters = append(chapters, Chapter{
					Index:      len(chapters),
					Title:      title,
					Href:       fmt.Sprintf("%s:%d", prefix, len(chapters)),
					Paragraphs: paras,
				})
			}
		}
		for i, loc := range locs {
			end := len(raw)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			paras, title := extractParagraphs(raw[loc[0]:end])
			if len(paras) == 0 {
				continue
			}
			if title == "" {
				title = paras[0]
			}
			chapters = append(chapters, Chapter{
				Index:      len(chapters),
				Title:      title,
				Href:       fmt.Sprintf("%s:%d", prefix, len(chapters)),
				Paragraphs: paras,
			})
		}
		if len(chapters) > 0 {
			return chapters
		}
	}

	paras, title := extractParagraphs(raw)
	if len(paras) == 0 {
		return nil
	}
	totalRunes := 0
	for _, p := range paras {
		totalRunes += utf8.RuneCountInString(p)
	}
	// 短文档直接返回单章；长文档（> 6000 字且无显式章节标记）按段落边界切节，
	// 避免整本书挤成一个章节导致人物图谱按章抽取超时或剧透控制失效。
	if totalRunes <= 6000 {
		return []Chapter{{
			Index:      0,
			Title:      title,
			Href:       fmt.Sprintf("%s:0", prefix),
			Paragraphs: paras,
		}}
	}
	return chunkParagraphsToChapters(paras, prefix, 4000)
}
