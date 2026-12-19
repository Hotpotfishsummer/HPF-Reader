// Package clipper 提供「稍后阅读剪藏」能力：
//   - 抓取网页正文（Readability 风格清洗 + 配图内嵌）
//   - 解析 RSS 2.0 / Atom 订阅源
//   - 将单篇或多篇文章打包为标准 EPUB 3（纯 Go 标准库，零外部依赖）
package clipper

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	defaultMaxHTMLBytes  = 10 << 20 // 10 MiB
	defaultMaxImageBytes = 2 << 20  // 2 MiB per image
	defaultMaxTotalImg   = 8 << 20  // 8 MiB total images per article
	defaultMaxImages     = 16
	defaultUserAgent     = "HPF-Reader-Clipper/1.0 (+https://github.com/hotpotfish/hpf-reader)"
)

// Options 控制抓取行为（测试中可放开内网地址以使用 httptest.Server）。
type Options struct {
	Client       *http.Client
	AllowPrivate bool
	Timeout      time.Duration
	MaxImages    int
}

// Article 是清洗后的单篇文章结构。
type Article struct {
	Title       string
	Author      string
	SiteName    string
	SourceURL   string
	PublishedAt string
	BodyXHTML   string
	Images      []EmbeddedImage
}

// EmbeddedImage 是内嵌到 EPUB 的离线图片资源。
type EmbeddedImage struct {
	ID        string
	Filename  string // e.g. "images/img-1.jpg"
	MediaType string // e.g. "image/jpeg"
	Data      []byte
}

// FeedItem 是 RSS/Atom 订阅源中的单条文章摘要。
type FeedItem struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	Author      string `json:"author,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
	Summary     string `json:"summary,omitempty"`
}

// FeedPreview 是解析后的订阅源预览。
type FeedPreview struct {
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Link        string     `json:"link,omitempty"`
	Items       []FeedItem `json:"items"`
}

// FetchArticle 抓取单个网页并清洗正文、内嵌配图。
func FetchArticle(ctx context.Context, rawURL string, opts Options) (*Article, error) {
	parsed, err := validateURL(rawURL, opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	body, finalURL, err := fetchBytes(ctx, parsed.String(), defaultMaxHTMLBytes, opts)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(finalURL)
	if err != nil {
		base = parsed
	}
	return ExtractArticle(ctx, string(body), base, opts)
}

// ExtractArticle 从 HTML 字符串中提取纯净正文并下载内嵌图片。
func ExtractArticle(ctx context.Context, rawHTML string, baseURL *url.URL, opts Options) (*Article, error) {
	title := extractTitle(rawHTML)
	author := extractMeta(rawHTML, "author", "article:author", "dc.creator")
	siteName := extractMeta(rawHTML, "og:site_name", "application-name")
	if siteName == "" && baseURL != nil {
		siteName = baseURL.Hostname()
	}
	if title == "" {
		if baseURL != nil {
			title = baseURL.Hostname() + baseURL.Path
		} else {
			title = "Untitled Article"
		}
	}

	cleaned := stripNoise(rawHTML)
	mainHTML := pickMainContent(cleaned)
	bodyXHTML, images := sanitizeAndEmbedImages(ctx, mainHTML, baseURL, opts)

	if strings.TrimSpace(stripTags(bodyXHTML)) == "" {
		return nil, errors.New("could not extract readable content from page")
	}

	sourceURL := ""
	if baseURL != nil {
		sourceURL = baseURL.String()
	}
	return &Article{
		Title:     strings.TrimSpace(title),
		Author:    strings.TrimSpace(author),
		SiteName:  strings.TrimSpace(siteName),
		SourceURL: sourceURL,
		BodyXHTML: bodyXHTML,
		Images:    images,
	}, nil
}

// FetchFeed 抓取并解析 RSS 2.0 或 Atom 订阅源。
func FetchFeed(ctx context.Context, rawURL string, opts Options) (*FeedPreview, error) {
	parsed, err := validateURL(rawURL, opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	body, _, err := fetchBytes(ctx, parsed.String(), defaultMaxHTMLBytes, opts)
	if err != nil {
		return nil, err
	}
	return ParseFeed(body)
}

// ParseFeed 解析 RSS 2.0 或 Atom XML 字节流。
func ParseFeed(data []byte) (*FeedPreview, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty feed response")
	}

	// 尝试 RSS 2.0
	var rss struct {
		XMLName xml.Name `xml:"rss"`
		Channel struct {
			Title       string `xml:"title"`
			Description string `xml:"description"`
			Link        string `xml:"link"`
			Items       []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				Author      string `xml:"author"`
				Creator     string `xml:"creator"`
				PubDate     string `xml:"pubDate"`
				Description string `xml:"description"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(trimmed, &rss); err == nil && (rss.Channel.Title != "" || len(rss.Channel.Items) > 0) {
		items := make([]FeedItem, 0, len(rss.Channel.Items))
		for _, it := range rss.Channel.Items {
			link := strings.TrimSpace(it.Link)
			if link == "" {
				continue
			}
			author := strings.TrimSpace(it.Author)
			if author == "" {
				author = strings.TrimSpace(it.Creator)
			}
			items = append(items, FeedItem{
				Title:       strings.TrimSpace(html.UnescapeString(it.Title)),
				Link:        link,
				Author:      author,
				PublishedAt: strings.TrimSpace(it.PubDate),
				Summary:     truncateSummary(stripTags(it.Description), 220),
			})
			if len(items) >= 50 {
				break
			}
		}
		return &FeedPreview{
			Title:       strings.TrimSpace(html.UnescapeString(rss.Channel.Title)),
			Description: truncateSummary(stripTags(rss.Channel.Description), 240),
			Link:        strings.TrimSpace(rss.Channel.Link),
			Items:       items,
		}, nil
	}

	// 尝试 Atom 1.0
	var atom struct {
		XMLName  xml.Name `xml:"feed"`
		Title    string   `xml:"title"`
		Subtitle string   `xml:"subtitle"`
		Links    []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
		Entries []struct {
			Title     string `xml:"title"`
			Published string `xml:"published"`
			Updated   string `xml:"updated"`
			Summary   string `xml:"summary"`
			Content   string `xml:"content"`
			Author    struct {
				Name string `xml:"name"`
			} `xml:"author"`
			Links []struct {
				Href string `xml:"href,attr"`
				Rel  string `xml:"rel,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(trimmed, &atom); err == nil && (atom.Title != "" || len(atom.Entries) > 0) {
		feedLink := pickAtomLink(atom.Links)
		items := make([]FeedItem, 0, len(atom.Entries))
		for _, e := range atom.Entries {
			link := pickAtomLink(e.Links)
			if link == "" {
				continue
			}
			pub := strings.TrimSpace(e.Published)
			if pub == "" {
				pub = strings.TrimSpace(e.Updated)
			}
			sum := e.Summary
			if strings.TrimSpace(sum) == "" {
				sum = e.Content
			}
			items = append(items, FeedItem{
				Title:       strings.TrimSpace(html.UnescapeString(e.Title)),
				Link:        link,
				Author:      strings.TrimSpace(e.Author.Name),
				PublishedAt: pub,
				Summary:     truncateSummary(stripTags(sum), 220),
			})
			if len(items) >= 50 {
				break
			}
		}
		return &FeedPreview{
			Title:       strings.TrimSpace(html.UnescapeString(atom.Title)),
			Description: truncateSummary(stripTags(atom.Subtitle), 240),
			Link:        feedLink,
			Items:       items,
		}, nil
	}

	return nil, errors.New("unsupported or invalid RSS/Atom feed XML")
}

func pickAtomLink(links []struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}) string {
	for _, l := range links {
		if l.Rel == "" || l.Rel == "alternate" {
			if s := strings.TrimSpace(l.Href); s != "" {
				return s
			}
		}
	}
	if len(links) > 0 {
		return strings.TrimSpace(links[0].Href)
	}
	return ""
}

// ---- URL 校验与安全抓取（SSRF 防护） ----

func validateURL(raw string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("only http and https URLs are supported")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("url host is required")
	}
	if !allowPrivate {
		if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
			return nil, errors.New("private or loopback host is not allowed")
		}
		if ip := net.ParseIP(host); ip != nil && isPrivateIP(ip) {
			return nil, errors.New("private or loopback IP is not allowed")
		}
	}
	return u, nil
}

func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func httpClient(opts Options) *http.Client {
	if opts.Client != nil {
		return opts.Client
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if !opts.AllowPrivate {
				host, _, err := net.SplitHostPort(addr)
				if err == nil {
					ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
					if err != nil {
						return nil, err
					}
					for _, ip := range ips {
						if isPrivateIP(ip) {
							return nil, errors.New("resolved to private or loopback IP")
						}
					}
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func fetchBytes(ctx context.Context, targetURL string, maxBytes int64, opts Options) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

	resp, err := httpClient(opts).Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("response exceeds %d byte limit", maxBytes)
	}
	finalURL := targetURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return data, finalURL, nil
}

// ---- HTML Readability 清洗与图片内嵌 ----

var (
	reComment    = regexp.MustCompile(`(?s)<!--.*?-->`)
	reNoiseBlock = regexp.MustCompile(`(?is)<(script|style|noscript|iframe|svg|nav|footer|aside|form|button)\b[^>]*>.*?</(script|style|noscript|iframe|svg|nav|footer|aside|form|button)>`)
	reTitleTag   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reH1Tag      = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	reMetaTag    = regexp.MustCompile(`(?is)<meta\b[^>]+>`)
	reArticleTag = regexp.MustCompile(`(?is)<article\b[^>]*>(.*?)</article>`)
	reMainTag    = regexp.MustCompile(`(?is)<main\b[^>]*>(.*?)</main>`)
	reBodyTag    = regexp.MustCompile(`(?is)<body\b[^>]*>(.*?)</body>`)
	reAttr       = regexp.MustCompile(`(?is)([a-zA-Z0-9:_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	reAnyTag     = regexp.MustCompile(`(?is)<[^>]+>`)
	reWhitespace = regexp.MustCompile(`\s+`)
	reBlockToken = regexp.MustCompile(`(?is)<(h[1-6]|p|blockquote|pre|li|img|hr)\b([^>]*)>(.*?)</(h[1-6]|p|blockquote|pre|li)>|<img\b([^>]*)>|<hr\b[^>]*>`)
)

func extractTitle(raw string) string {
	if og := extractMeta(raw, "og:title", "twitter:title"); og != "" {
		return og
	}
	if m := reH1Tag.FindStringSubmatch(raw); len(m) > 1 {
		if t := cleanInlineText(m[1]); t != "" && len([]rune(t)) <= 180 {
			return t
		}
	}
	if m := reTitleTag.FindStringSubmatch(raw); len(m) > 1 {
		return cleanInlineText(m[1])
	}
	return ""
}

func extractMeta(raw string, names ...string) string {
	want := map[string]bool{}
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}
	for _, tag := range reMetaTag.FindAllString(raw, -1) {
		attrs := parseAttrs(tag)
		key := strings.ToLower(attrs["property"])
		if key == "" {
			key = strings.ToLower(attrs["name"])
		}
		if want[key] {
			if c := strings.TrimSpace(html.UnescapeString(attrs["content"])); c != "" {
				return c
			}
		}
	}
	return ""
}

func parseAttrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range reAttr.FindAllStringSubmatch(tag, -1) {
		k := strings.ToLower(m[1])
		v := m[2]
		if v == "" {
			v = m[3]
		}
		if v == "" {
			v = m[4]
		}
		out[k] = v
	}
	return out
}

func stripNoise(raw string) string {
	s := reComment.ReplaceAllString(raw, "")
	// 多轮剥离防止嵌套标签残留
	for i := 0; i < 3; i++ {
		next := reNoiseBlock.ReplaceAllString(s, "")
		if next == s {
			break
		}
		s = next
	}
	return s
}

func pickMainContent(cleaned string) string {
	if m := reArticleTag.FindStringSubmatch(cleaned); len(m) > 1 && len(strings.TrimSpace(stripTags(m[1]))) > 120 {
		return m[1]
	}
	if m := reMainTag.FindStringSubmatch(cleaned); len(m) > 1 && len(strings.TrimSpace(stripTags(m[1]))) > 120 {
		return m[1]
	}
	if m := reBodyTag.FindStringSubmatch(cleaned); len(m) > 1 {
		return m[1]
	}
	return cleaned
}

func sanitizeAndEmbedImages(ctx context.Context, contentHTML string, baseURL *url.URL, opts Options) (string, []EmbeddedImage) {
	maxImages := opts.MaxImages
	if maxImages <= 0 {
		maxImages = defaultMaxImages
	}

	var buf strings.Builder
	var images []EmbeddedImage
	var totalImgBytes int64
	seenImg := map[string]string{} // resolvedURL -> filename

	matches := reBlockToken.FindAllStringSubmatch(contentHTML, -1)
	if len(matches) == 0 {
		// 纯文本或无标准块标签的兜底分段
		for _, line := range strings.Split(stripTags(contentHTML), "\n") {
			t := strings.TrimSpace(line)
			if t != "" {
				buf.WriteString("<p>")
				buf.WriteString(html.EscapeString(t))
				buf.WriteString("</p>\n")
			}
		}
		return buf.String(), images
	}

	for _, m := range matches {
		full := m[0]
		lowFull := strings.ToLower(full)
		if strings.HasPrefix(lowFull, "<hr") {
			buf.WriteString("<hr/>\n")
			continue
		}
		if strings.HasPrefix(lowFull, "<img") {
			attrs := parseAttrs(m[5])
			if attrs["src"] == "" {
				attrs = parseAttrs(m[2])
			}
			src := strings.TrimSpace(attrs["src"])
			if src == "" {
				src = strings.TrimSpace(attrs["data-src"])
			}
			if src == "" || strings.HasPrefix(strings.ToLower(src), "data:") {
				continue
			}
			resolved := resolveRelativeURL(baseURL, src)
			if resolved == "" {
				continue
			}
			filename, ok := seenImg[resolved]
			if !ok && len(images) < maxImages && totalImgBytes < defaultMaxTotalImg {
				if _, vErr := validateURL(resolved, opts.AllowPrivate); vErr == nil {
					if data, _, fErr := fetchBytes(ctx, resolved, defaultMaxImageBytes, opts); fErr == nil && len(data) > 0 {
						mediaType, ext := detectImageType(data)
						if mediaType != "" {
							idx := len(images) + 1
							filename = fmt.Sprintf("images/img-%d.%s", idx, ext)
							images = append(images, EmbeddedImage{
								ID:        fmt.Sprintf("img-%d", idx),
								Filename:  filename,
								MediaType: mediaType,
								Data:      data,
							})
							totalImgBytes += int64(len(data))
							seenImg[resolved] = filename
							ok = true
						}
					}
				}
			}
			if ok {
				alt := html.EscapeString(strings.TrimSpace(html.UnescapeString(attrs["alt"])))
				buf.WriteString(fmt.Sprintf(`<figure class="clip-figure"><img src="%s" alt="%s"/></figure>`+"\n", filename, alt))
			}
			continue
		}

		tag := strings.ToLower(m[1])
		inner := m[3]
		if tag == "pre" {
			code := strings.TrimSpace(html.UnescapeString(reAnyTag.ReplaceAllString(inner, "")))
			if code != "" {
				buf.WriteString("<pre><code>")
				buf.WriteString(html.EscapeString(code))
				buf.WriteString("</code></pre>\n")
			}
			continue
		}

		text := cleanInlineText(inner)
		if text == "" {
			continue
		}
		switch tag {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			// 章节内标题统一降一级起，避免与封面/章标题冲突
			outTag := tag
			if tag == "h1" {
				outTag = "h2"
			}
			buf.WriteString("<" + outTag + ">")
			buf.WriteString(html.EscapeString(text))
			buf.WriteString("</" + outTag + ">\n")
		case "blockquote":
			buf.WriteString("<blockquote><p>")
			buf.WriteString(html.EscapeString(text))
			buf.WriteString("</p></blockquote>\n")
		case "li":
			buf.WriteString("<p>• ")
			buf.WriteString(html.EscapeString(text))
			buf.WriteString("</p>\n")
		default:
			buf.WriteString("<p>")
			buf.WriteString(html.EscapeString(text))
			buf.WriteString("</p>\n")
		}
	}

	return buf.String(), images
}

func resolveRelativeURL(base *url.URL, raw string) string {
	ref, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if base != nil {
		return base.ResolveReference(ref).String()
	}
	return ref.String()
}

func detectImageType(data []byte) (mediaType, ext string) {
	ct := http.DetectContentType(data)
	switch ct {
	case "image/jpeg":
		return "image/jpeg", "jpg"
	case "image/png":
		return "image/png", "png"
	case "image/gif":
		return "image/gif", "gif"
	case "image/webp":
		return "image/webp", "webp"
	default:
		return "", ""
	}
}

func stripTags(s string) string {
	return html.UnescapeString(reAnyTag.ReplaceAllString(s, " "))
}

func cleanInlineText(s string) string {
	return strings.TrimSpace(reWhitespace.ReplaceAllString(stripTags(s), " "))
}

func truncateSummary(s string, maxRunes int) string {
	clean := strings.TrimSpace(reWhitespace.ReplaceAllString(s, " "))
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return string(runes[:maxRunes]) + "…"
}
