package booktext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// ExtractFB2 从 FictionBook 2.0 (.fb2 或 ZIP 包装的 .fb2.zip) 抽取章节与段落。
func ExtractFB2(r io.ReaderAt, size int64) ([]Chapter, error) {
	raw, err := readFB2Bytes(r, size)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty fb2 file", ErrMalformed)
	}

	chapters := parseFB2XML(raw)
	if len(chapters) == 0 {
		return nil, fmt.Errorf("%w: no readable text in fb2", ErrMalformed)
	}
	return chapters, nil
}

// readFB2Bytes 兼容纯 XML .fb2 与 ZIP 包装的 .fb2.zip。
func readFB2Bytes(r io.ReaderAt, size int64) ([]byte, error) {
	if size >= 4 {
		var magic [4]byte
		if _, err := r.ReadAt(magic[:], 0); err == nil &&
			magic[0] == 'P' && magic[1] == 'K' && magic[2] == 0x03 && magic[3] == 0x04 {
			zr, err := zip.NewReader(r, size)
			if err != nil {
				return nil, fmt.Errorf("%w: bad fb2 zip: %v", ErrMalformed, err)
			}
			for _, f := range zr.File {
				if strings.HasSuffix(strings.ToLower(f.Name), ".fb2") {
					rc, err := f.Open()
					if err != nil {
						return nil, err
					}
					defer func() { _ = rc.Close() }()
					return io.ReadAll(io.LimitReader(rc, maxPlainTextBytes))
				}
			}
			return nil, fmt.Errorf("%w: no .fb2 entry inside zip", ErrMalformed)
		}
	}
	return readAllBounded(r, size, maxPlainTextBytes)
}

var fb2ParaTags = map[string]bool{
	"p": true, "v": true, "subtitle": true, "text-author": true, "date": true,
}

var fb2SkipTags = map[string]bool{
	"description": true, "binary": true, "stylesheet": true,
}

func parseFB2XML(raw []byte) []Chapter {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	dec.CharsetReader = charsetReader

	var (
		chapters     []Chapter
		curTitle     strings.Builder
		curParas     []string
		curPara      strings.Builder
		skipDepth    int
		inBody       bool
		inTitle      bool
		inPara       bool
		sectionDepth int
	)

	flushPara := func() {
		s := collapseSpace(curPara.String())
		curPara.Reset()
		if s == "" {
			return
		}
		if inTitle {
			if curTitle.Len() > 0 {
				curTitle.WriteByte(' ')
			}
			curTitle.WriteString(s)
		} else {
			curParas = append(curParas, s)
		}
	}

	flushChapter := func() {
		flushPara()
		title := collapseSpace(curTitle.String())
		if len(curParas) > 0 {
			idx := len(chapters)
			chapters = append(chapters, Chapter{
				Index:      idx,
				Title:      title,
				Href:       fmt.Sprintf("fb2:%d", idx),
				Paragraphs: curParas,
			})
			curParas = nil
			curTitle.Reset()
		}
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if fb2SkipTags[name] {
				skipDepth++
				continue
			}
			if skipDepth > 0 {
				continue
			}
			switch name {
			case "body":
				// 跳过脚注专用的 <body name="notes">，保留主正文。
				isNotes := false
				for _, attr := range t.Attr {
					if strings.EqualFold(attr.Name.Local, "name") && strings.EqualFold(attr.Value, "notes") {
						isNotes = true
						break
					}
				}
				if isNotes {
					skipDepth++
				} else {
					inBody = true
				}
			case "section":
				if !inBody {
					continue
				}
				// 进入新章节前，把外层已累积的段落收成一章，避免父子 section 混在一起。
				flushChapter()
				sectionDepth++
			case "title":
				if inBody {
					inTitle = true
				}
			default:
				if inBody && fb2ParaTags[name] {
					flushPara()
					inPara = true
				}
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if fb2SkipTags[name] {
				if skipDepth > 0 {
					skipDepth--
				}
				continue
			}
			if skipDepth > 0 {
				if name == "body" {
					skipDepth--
				}
				continue
			}
			switch name {
			case "body":
				flushChapter()
				inBody = false
			case "section":
				if inBody {
					flushChapter()
					if sectionDepth > 0 {
						sectionDepth--
					}
				}
			case "title":
				if inTitle {
					flushPara()
					inTitle = false
				}
			default:
				if inBody && fb2ParaTags[name] {
					flushPara()
					inPara = false
				}
			}
		case xml.CharData:
			if skipDepth > 0 || !inBody {
				continue
			}
			if inPara || inTitle {
				curPara.WriteString(string(t))
			}
		}
	}
	flushChapter()
	return chapters
}
