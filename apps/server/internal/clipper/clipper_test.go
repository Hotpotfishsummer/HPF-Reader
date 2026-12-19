package clipper

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchArticleAndBuildEPUB(t *testing.T) {
	// 1x1 合法 PNG
	tinyPNG := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
		0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
		0x42, 0x60, 0x82,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pic.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tinyPNG)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html>
<html>
<head>
  <title>深度技术博客</title>
  <meta name="author" content="Alice">
  <meta property="og:site_name" content="TechNotes">
</head>
<body>
  <nav><a href="/">首页导航不该进来</a></nav>
  <article>
    <h1>EPUB 3 剪藏原理</h1>
    <p>这是第一段足够长的正文内容，用来验证 Readability 抽取能够保留完整段落并剔除脚本和导航栏。</p>
    <p>第二段包含配图与引用，确保离线阅读体验与原生电子书一致。</p>
    <img src="/pic.png" alt="示意图">
    <script>alert("xss")</script>
  </article>
  <footer>版权声明</footer>
</body>
</html>`))
	}))
	defer srv.Close()

	art, err := FetchArticle(context.Background(), srv.URL+"/post", Options{AllowPrivate: true})
	if err != nil {
		t.Fatalf("FetchArticle failed: %v", err)
	}
	if art.Title != "EPUB 3 剪藏原理" {
		t.Fatalf("unexpected title: %q", art.Title)
	}
	if art.Author != "Alice" {
		t.Fatalf("unexpected author: %q", art.Author)
	}
	if strings.Contains(art.BodyXHTML, "alert") || strings.Contains(art.BodyXHTML, "首页导航") {
		t.Fatalf("noise was not stripped: %s", art.BodyXHTML)
	}
	if len(art.Images) != 1 {
		t.Fatalf("expected 1 embedded image, got %d", len(art.Images))
	}

	epubBytes, err := BuildEPUB(art.Title, art.Author, []*Article{art})
	if err != nil {
		t.Fatalf("BuildEPUB failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(epubBytes), int64(len(epubBytes)))
	if err != nil {
		t.Fatalf("invalid epub zip: %v", err)
	}
	if len(zr.File) < 5 {
		t.Fatalf("too few files in epub: %d", len(zr.File))
	}
	if zr.File[0].Name != "mimetype" || zr.File[0].Method != zip.Store {
		t.Fatalf("first entry must be uncompressed mimetype, got %s method=%d", zr.File[0].Name, zr.File[0].Method)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, required := range []string{"META-INF/container.xml", "OEBPS/content.opf", "OEBPS/nav.xhtml", "OEBPS/chapter-1.xhtml", "OEBPS/images/img-1.png"} {
		if !names[required] {
			t.Fatalf("missing required epub file: %s", required)
		}
	}
}

func TestParseFeedRSSAndAtom(t *testing.T) {
	rssXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
  <title>My Tech RSS</title>
  <link>https://example.com</link>
  <item>
    <title>Post One</title>
    <link>https://example.com/1</link>
    <description><![CDATA[<p>Hello <b>World</b></p>]]></description>
  </item>
</channel></rss>`)

	feed, err := ParseFeed(rssXML)
	if err != nil {
		t.Fatalf("ParseFeed RSS failed: %v", err)
	}
	if feed.Title != "My Tech RSS" || len(feed.Items) != 1 || feed.Items[0].Link != "https://example.com/1" {
		t.Fatalf("unexpected rss feed: %+v", feed)
	}

	atomXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom Blog</title>
  <entry>
    <title>Atom Entry</title>
    <link rel="alternate" href="https://example.com/atom-1"/>
    <summary>Summary text</summary>
  </entry>
</feed>`)

	atomFeed, err := ParseFeed(atomXML)
	if err != nil {
		t.Fatalf("ParseFeed Atom failed: %v", err)
	}
	if atomFeed.Title != "Atom Blog" || len(atomFeed.Items) != 1 || atomFeed.Items[0].Link != "https://example.com/atom-1" {
		t.Fatalf("unexpected atom feed: %+v", atomFeed)
	}
}

func TestValidateURLBlocksPrivateHosts(t *testing.T) {
	for _, bad := range []string{"http://127.0.0.1/secret", "http://localhost:8080/a", "http://192.168.1.1/", "file:///etc/passwd"} {
		if _, err := validateURL(bad, false); err == nil {
			t.Fatalf("expected private/invalid url to be blocked: %s", bad)
		}
	}
}
