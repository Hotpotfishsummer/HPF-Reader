package booktext

import (
	"fmt"
	"io"
	"strings"
)

// SupportedFormats 列出服务端可以直接抽取正文文本的电子书格式。
//
// 不包含：
//   - pdf：可能包含扫描图片型页面，无可靠纯文本层，明确提示暂不支持；
//   - cbz：纯图片漫画压缩包，无正文文本。
var supportedFormats = map[string]bool{
	"epub": true,
	"txt":  true,
	"mobi": true,
	"azw3": true,
	"fb2":  true,
	"html": true,
	"md":   true,
}

// SupportsFormat 返回该格式是否支持服务端正文文本抽取（用于整书翻译、人物关系图谱等后台 AI 任务）。
func SupportsFormat(format string) bool {
	return supportedFormats[normalizeFormat(format)]
}

// UnsupportedReason 返回格式不支持后台 AI 任务时的可读中文提示。
func UnsupportedReason(format string) string {
	f := normalizeFormat(format)
	switch f {
	case "pdf":
		return "PDF 暂不支持后台 AI 任务（可能包含扫描图片型页面，暂不支持自动文本抽取）"
	case "cbz":
		return "CBZ 漫画格式不含可抽取的正文文本，暂不支持后台 AI 任务"
	default:
		if f == "" {
			return "书籍格式未知，暂不支持后台 AI 任务"
		}
		return fmt.Sprintf("%s 格式暂不支持后台 AI 任务", strings.ToUpper(f))
	}
}

// Extract 按书籍格式统一分发文本抽取，返回按阅读顺序排列的章节列表。
//
// 支持格式：epub、txt、mobi、azw3、fb2、html、md。
// 对 pdf、cbz 及未知格式返回包装了 ErrUnsupportedFormat 的明确错误。
func Extract(format string, r io.ReaderAt, size int64) ([]Chapter, error) {
	f := normalizeFormat(format)
	switch f {
	case "epub":
		return ExtractEPUB(r, size)
	case "txt":
		return ExtractTXT(r, size)
	case "mobi", "azw3":
		return ExtractMOBI(r, size)
	case "fb2":
		return ExtractFB2(r, size)
	case "html":
		return ExtractHTML(r, size)
	case "md":
		return ExtractMD(r, size)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedFormat, UnsupportedReason(f))
	}
}

func normalizeFormat(format string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
}

// readAllBounded 从 ReaderAt 读取全量字节，带安全上限防 OOM。
func readAllBounded(r io.ReaderAt, size int64, maxBytes int64) ([]byte, error) {
	if size <= 0 {
		return nil, nil
	}
	n := size
	if maxBytes > 0 && n > maxBytes {
		n = maxBytes
	}
	buf := make([]byte, n)
	readN, err := io.ReadFull(io.NewSectionReader(r, 0, n), buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return buf[:readN], nil
}
