package clipper

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"
)

// BuildEPUB 将一篇或多篇文章打包为符合 EPUB 3 规范的字节流。
func BuildEPUB(bookTitle, author string, articles []*Article) ([]byte, error) {
	if len(articles) == 0 {
		return nil, errors.New("at least one article is required")
	}
	if strings.TrimSpace(bookTitle) == "" {
		bookTitle = articles[0].Title
	}
	if strings.TrimSpace(bookTitle) == "" {
		bookTitle = "Web Clip"
	}
	if strings.TrimSpace(author) == "" {
		author = articles[0].Author
		if author == "" {
			author = articles[0].SiteName
		}
		if author == "" {
			author = "Web Clipper"
		}
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	// 1. mimetype 必须是 ZIP 的第一个条目，且必须以 Store（无压缩）存储。
	mimeHeader := &zip.FileHeader{
		Name:   "mimetype",
		Method: zip.Store,
	}
	mw, err := zw.CreateHeader(mimeHeader)
	if err != nil {
		return nil, err
	}
	if _, err := mw.Write([]byte("application/epub+zip")); err != nil {
		return nil, err
	}

	// 2. META-INF/container.xml
	if err := writeZipText(zw, "META-INF/container.xml", `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>
`); err != nil {
		return nil, err
	}

	// 3. OEBPS/styles.css
	if err := writeZipText(zw, "OEBPS/styles.css", `body {
  font-family: serif;
  line-height: 1.75;
  margin: 0;
  padding: 0;
}
h1, h2, h3, h4 {
  line-height: 1.35;
  margin-top: 1.4em;
  margin-bottom: 0.6em;
}
p {
  margin: 0.8em 0;
}
.clip-meta {
  font-size: 0.85em;
  opacity: 0.7;
  margin-bottom: 1.5em;
  padding-bottom: 0.8em;
  border-bottom: 1px solid #d4d4d8;
}
blockquote {
  margin: 1em 0;
  padding: 0.4em 1em;
  border-left: 3px solid #9ca3af;
  opacity: 0.9;
}
pre {
  white-space: pre-wrap;
  word-break: break-word;
  padding: 0.8em;
  border-radius: 6px;
  background: rgba(127, 127, 127, 0.1);
  font-size: 0.88em;
}
figure.clip-figure {
  margin: 1.2em 0;
  text-align: center;
}
figure.clip-figure img {
  max-width: 100%;
  height: auto;
}
`); err != nil {
		return nil, err
	}

	// 4. 写入各章节 XHTML 与内嵌图片
	var manifestItems strings.Builder
	var spineItems strings.Builder
	var navItems strings.Builder
	var ncxPoints strings.Builder

	manifestItems.WriteString(`    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` + "\n")
	manifestItems.WriteString(`    <item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>` + "\n")
	manifestItems.WriteString(`    <item id="css" href="styles.css" media-type="text/css"/>` + "\n")

	imgCounter := 0
	for i, art := range articles {
		chNum := i + 1
		chID := fmt.Sprintf("chap-%d", chNum)
		chHref := fmt.Sprintf("chapter-%d.xhtml", chNum)
		chTitle := strings.TrimSpace(art.Title)
		if chTitle == "" {
			chTitle = fmt.Sprintf("Article %d", chNum)
		}

		// 重映射图片路径以防多篇文章图片名冲突
		body := art.BodyXHTML
		for _, img := range art.Images {
			imgCounter++
			ext := "jpg"
			if dot := strings.LastIndex(img.Filename, "."); dot != -1 {
				ext = img.Filename[dot+1:]
			}
			uniqueHref := fmt.Sprintf("images/img-%d.%s", imgCounter, ext)
			uniqueID := fmt.Sprintf("img-%d", imgCounter)
			body = strings.ReplaceAll(body, `src="`+img.Filename+`"`, `src="`+uniqueHref+`"`)

			if err := writeZipBytes(zw, "OEBPS/"+uniqueHref, img.Data); err != nil {
				return nil, err
			}
			manifestItems.WriteString(fmt.Sprintf(`    <item id="%s" href="%s" media-type="%s"/>`+"\n",
				uniqueID, uniqueHref, img.MediaType))
		}

		metaParts := make([]string, 0, 3)
		if art.Author != "" {
			metaParts = append(metaParts, html.EscapeString(art.Author))
		}
		if art.SiteName != "" && art.SiteName != art.Author {
			metaParts = append(metaParts, html.EscapeString(art.SiteName))
		}
		if art.SourceURL != "" {
			escapedURL := html.EscapeString(art.SourceURL)
			metaParts = append(metaParts, fmt.Sprintf(`<a href="%s">%s</a>`, escapedURL, escapedURL))
		}
		metaBlock := ""
		if len(metaParts) > 0 {
			metaBlock = `<p class="clip-meta">` + strings.Join(metaParts, " · ") + `</p>`
		}

		xhtml := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="zh-CN">
<head>
  <meta charset="UTF-8"/>
  <title>%s</title>
  <link rel="stylesheet" type="text/css" href="styles.css"/>
</head>
<body>
  <h1>%s</h1>
  %s
  %s
</body>
</html>
`, html.EscapeString(chTitle), html.EscapeString(chTitle), metaBlock, body)

		if err := writeZipText(zw, "OEBPS/"+chHref, xhtml); err != nil {
			return nil, err
		}

		manifestItems.WriteString(fmt.Sprintf(`    <item id="%s" href="%s" media-type="application/xhtml+xml"/>`+"\n", chID, chHref))
		spineItems.WriteString(fmt.Sprintf(`    <itemref idref="%s"/>`+"\n", chID))
		navItems.WriteString(fmt.Sprintf(`      <li><a href="%s">%s</a></li>`+"\n", chHref, html.EscapeString(chTitle)))
		ncxPoints.WriteString(fmt.Sprintf(`    <navPoint id="navPoint-%d" playOrder="%d">
      <navLabel><text>%s</text></navLabel>
      <content src="%s"/>
    </navPoint>`+"\n", chNum, chNum, html.EscapeString(chTitle), chHref))
	}

	// 5. OEBPS/nav.xhtml
	navXHTML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<head>
  <meta charset="UTF-8"/>
  <title>%s</title>
</head>
<body>
  <nav epub:type="toc" id="toc">
    <h1>目录</h1>
    <ol>
%s    </ol>
  </nav>
</body>
</html>
`, html.EscapeString(bookTitle), navItems.String())
	if err := writeZipText(zw, "OEBPS/nav.xhtml", navXHTML); err != nil {
		return nil, err
	}

	// 6. OEBPS/toc.ncx & OEBPS/content.opf
	idSum := sha256.Sum256([]byte(bookTitle + "|" + author + "|" + articles[0].SourceURL))
	uid := "urn:uuid:" + hex.EncodeToString(idSum[:16])
	modified := time.Now().UTC().Format("2006-01-02T15:04:05Z")

	ncx := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
  <head>
    <meta name="dtb:uid" content="%s"/>
  </head>
  <docTitle><text>%s</text></docTitle>
  <navMap>
%s  </navMap>
</ncx>
`, uid, html.EscapeString(bookTitle), ncxPoints.String())
	if err := writeZipText(zw, "OEBPS/toc.ncx", ncx); err != nil {
		return nil, err
	}

	opf := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="bookid">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="bookid">%s</dc:identifier>
    <dc:title>%s</dc:title>
    <dc:creator>%s</dc:creator>
    <dc:language>zh-CN</dc:language>
    <meta property="dcterms:modified">%s</meta>
  </metadata>
  <manifest>
%s  </manifest>
  <spine toc="ncx">
%s  </spine>
</package>
`, uid, html.EscapeString(bookTitle), html.EscapeString(author), modified, manifestItems.String(), spineItems.String())
	if err := writeZipText(zw, "OEBPS/content.opf", opf); err != nil {
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeZipText(zw *zip.Writer, name, content string) error {
	return writeZipBytes(zw, name, []byte(content))
}

func writeZipBytes(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
