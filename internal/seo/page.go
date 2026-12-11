package seo

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

type Issue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Text     string `json:"text"`
}

type Page struct {
	URL         string   `json:"url"`
	FinalURL    string   `json:"final_url,omitempty"`
	Status      int      `json:"status"`
	Err         string   `json:"err,omitempty"`
	TTFB        int      `json:"ttfb"`
	Bytes       int      `json:"bytes"`
	ContentType string   `json:"content_type,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Canonical   string   `json:"canonical"`
	Robots      string   `json:"robots"`
	XRobots     string   `json:"x_robots"`
	Lang        string   `json:"lang"`
	H1          string   `json:"h1"`
	H1Count     int      `json:"h1_count"`
	Hreflang    int      `json:"hreflang"`
	OGTitle     string   `json:"og_title"`
	OGImage     string   `json:"og_image"`
	JSONLD      int      `json:"jsonld"`
	JSONLDBad   int      `json:"jsonld_bad"`
	JSONLDTypes []string `json:"jsonld_types,omitempty"`
	Words       int      `json:"words"`
	ImgNoAlt    int      `json:"img_noalt"`
	InSitemap   bool     `json:"in_sitemap"`
	Blocked     bool     `json:"blocked"`
	Links       []string `json:"-"`
	Issues      []Issue  `json:"issues"`
}

func Analyze(pageURL *url.URL, header http.Header, body []byte) Page {
	p := Page{URL: pageURL.String(), XRobots: header.Get("X-Robots-Tag"), ContentType: header.Get("Content-Type"), Bytes: len(body)}
	if !strings.Contains(p.ContentType, "html") {
		return p
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return p
	}
	links := map[string]bool{}
	var text strings.Builder
	var walk func(n *html.Node, inBody, skip bool)
	walk = func(n *html.Node, inBody, skip bool) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "html":
				p.Lang = attr(n, "lang")
			case "body":
				inBody = true
			case "script":
				if strings.EqualFold(attr(n, "type"), "application/ld+json") {
					p.JSONLD++
					raw := nodeText(n)
					var v any
					if json.Unmarshal([]byte(raw), &v) != nil {
						p.JSONLDBad++
					} else {
						p.JSONLDTypes = append(p.JSONLDTypes, ldTypes(v)...)
					}
				}
				skip = true
			case "style", "noscript", "template", "svg":
				skip = true
			case "title":
				if p.Title == "" && !inSVG(n) {
					p.Title = clean(nodeText(n))
				}
			case "meta":
				name := strings.ToLower(attr(n, "name"))
				prop := strings.ToLower(attr(n, "property"))
				content := attr(n, "content")
				switch {
				case name == "description" && p.Description == "":
					p.Description = clean(content)
				case name == "robots" || name == "googlebot" || name == "yandex":
					if p.Robots != "" {
						p.Robots += ", "
					}
					p.Robots += strings.ToLower(content)
				case prop == "og:title":
					p.OGTitle = clean(content)
				case prop == "og:image":
					p.OGImage = content
				}
			case "link":
				rel := strings.ToLower(attr(n, "rel"))
				switch {
				case rel == "canonical":
					if h := attr(n, "href"); h != "" {
						if u, err := pageURL.Parse(h); err == nil {
							p.Canonical = u.String()
						}
					}
				case rel == "alternate" && attr(n, "hreflang") != "":
					p.Hreflang++
				}
			case "h1":
				p.H1Count++
				if p.H1 == "" {
					p.H1 = clean(nodeText(n))
				}
			case "img":
				if _, ok := attrOK(n, "alt"); !ok {
					p.ImgNoAlt++
				}
			case "a":
				if h := attr(n, "href"); h != "" && !strings.HasPrefix(h, "#") && !strings.HasPrefix(h, "mailto:") && !strings.HasPrefix(h, "tel:") && !strings.HasPrefix(h, "javascript:") {
					if u, err := pageURL.Parse(h); err == nil && u.Host == pageURL.Host && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(attr(n, "rel"), "nofollow") == false {
						u.Fragment = ""
						links[u.String()] = true
					}
				}
			}
		}
		if n.Type == html.TextNode && inBody && !skip {
			text.WriteString(n.Data)
			text.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inBody, skip)
		}
	}
	walk(doc, false, false)
	p.Words = countWords(text.String())
	for l := range links {
		p.Links = append(p.Links, l)
	}
	return p
}

func inSVG(n *html.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "svg" {
			return true
		}
	}
	return false
}

func ldTypes(v any) []string {
	var out []string
	switch t := v.(type) {
	case map[string]any:
		if s, ok := t["@type"].(string); ok {
			out = append(out, s)
		}
		if g, ok := t["@graph"].([]any); ok {
			for _, x := range g {
				out = append(out, ldTypes(x)...)
			}
		}
	case []any:
		for _, x := range t {
			out = append(out, ldTypes(x)...)
		}
	}
	return out
}

func attr(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

func attrOK(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f(c)
		}
	}
	f(n)
	return b.String()
}

func clean(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func countWords(s string) int {
	n := 0
	in := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if !in {
				n++
				in = true
			}
		} else {
			in = false
		}
	}
	return n
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func Noindex(p Page) bool {
	return strings.Contains(p.Robots, "noindex") || strings.Contains(strings.ToLower(p.XRobots), "noindex")
}

func normalize(u string) string {
	pu, err := url.Parse(u)
	if err != nil {
		return u
	}
	pu.Fragment = ""
	if pu.Path == "" {
		pu.Path = "/"
	}
	pu.Host = strings.ToLower(pu.Host)
	return pu.String()
}

func (p *Page) Evaluate() {
	add := func(code, sev, text string) { p.Issues = append(p.Issues, Issue{code, sev, text}) }
	if p.Err != "" {
		add("fetch", "error", "страница не загрузилась: "+p.Err)
		return
	}
	if p.Status >= 300 && p.Status < 400 {
		if p.InSitemap {
			add("sitemap-redirect", "warning", "в sitemap адрес с редиректом")
		}
		return
	}
	if p.Status != 200 {
		sev := "warning"
		if p.InSitemap {
			sev = "error"
		}
		add("status", sev, "отвечает HTTP "+itoa(p.Status))
		return
	}
	if p.Blocked && p.InSitemap {
		add("robots-blocked", "error", "в sitemap, но закрыта в robots.txt")
	}
	if Noindex(*p) {
		sev := "notice"
		if p.InSitemap {
			sev = "error"
		}
		add("noindex", sev, "стоит noindex")
	}
	if !strings.Contains(p.ContentType, "html") {
		return
	}
	switch {
	case p.Title == "":
		add("title-missing", "error", "нет title")
	case runeLen(p.Title) > 70:
		add("title-long", "notice", "title длиннее 70 символов")
	case runeLen(p.Title) < 10:
		add("title-short", "notice", "title короче 10 символов")
	}
	switch {
	case p.Description == "":
		add("desc-missing", "warning", "нет meta description")
	case runeLen(p.Description) > 170:
		add("desc-long", "notice", "description длиннее 170 символов")
	case runeLen(p.Description) < 50:
		add("desc-short", "notice", "description короче 50 символов")
	}
	switch {
	case p.Canonical == "":
		add("canonical-missing", "notice", "нет canonical")
	default:
		cu, err := url.Parse(p.Canonical)
		pu, _ := url.Parse(p.URL)
		if err == nil && pu != nil && !strings.EqualFold(cu.Host, pu.Host) {
			add("canonical-host", "error", "canonical ведёт на другой домен: "+p.Canonical)
		} else if normalize(p.Canonical) != normalize(p.URL) && normalize(p.Canonical) != normalize(p.FinalURL) {
			sev := "notice"
			if p.InSitemap {
				sev = "warning"
			}
			add("canonical-other", sev, "canonical указывает на другую страницу: "+p.Canonical)
		}
	}
	switch {
	case p.H1Count == 0:
		add("h1-missing", "warning", "нет h1")
	case p.H1Count > 1:
		add("h1-many", "notice", "несколько h1")
	}
	if p.Lang == "" {
		add("lang-missing", "notice", "нет lang у html")
	}
	if p.OGImage == "" {
		add("og-image", "notice", "нет og:image")
	}
	if p.JSONLDBad > 0 {
		add("jsonld-bad", "warning", "битый JSON-LD")
	}
	if p.TTFB > 1500 {
		add("slow", "warning", "сервер отвечает дольше 1.5 с ("+itoa(p.TTFB)+" мс)")
	}
	if p.Bytes > 1500*1024 {
		add("heavy", "notice", "HTML тяжелее 1.5 МБ")
	}
	if p.Words < 80 {
		add("thin", "notice", "мало текста в HTML ("+itoa(p.Words)+" слов)")
	}
	if p.ImgNoAlt > 0 {
		add("img-alt", "notice", itoa(p.ImgNoAlt)+" картинок без alt")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
