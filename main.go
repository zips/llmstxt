// llmstxt checks and generates llms.txt files: the Markdown file a website
// publishes to tell AI models which of its pages matter (https://llmstxt.org).
// Standard library only.
package main

import (
	"encoding/xml"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	version   = "0.1.0"
	userAgent = "llmstxt/" + version + " (+https://github.com/zips/llmstxt)"
	maxBody   = 2 << 20
	usage     = `usage:
  llmstxt check <file or URL>
  llmstxt gen --title NAME [--summary TEXT] [--limit N] <sitemap file or URL>`
)

// Finding is one problem in an llms.txt file.
type Finding struct {
	Line    int
	Error   bool // false means a warning
	Message string
}

func (f Finding) String() string {
	level := "warning"
	if f.Error {
		level = "error"
	}
	return fmt.Sprintf("line %d: %s: %s", f.Line, level, f.Message)
}

var (
	listItem = regexp.MustCompile(`^\s*[-*+]\s+(.*)$`)
	linkItem = regexp.MustCompile(`^\[([^\]]*)\]\(([^)\s]*)\)(.*)$`)
	baseLine = regexp.MustCompile(`^Base URL:\s*(\S*)\s*$`)
)

// Check reads an llms.txt file and reports where it departs from the format.
func Check(text string) []Finding {
	var out []Finding
	add := func(line int, isError bool, format string, args ...any) {
		out = append(out, Finding{line, isError, fmt.Sprintf(format, args...)})
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\xEF\xBB\xBF"), "\r\n", "\n"), "\n")

	var (
		inFence, seenTitle, seenSummary bool
		section                         string // the current H2, empty before the first one
		sectionLine, sectionLinks       int
		seenURL                         = map[string]int{}
	)
	closeSection := func() {
		if section != "" && sectionLinks == 0 {
			add(sectionLine, false, "section %q lists no links", section)
		}
	}
	for i, raw := range lines {
		n := i + 1
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" {
			continue
		}
		if !seenTitle {
			if !strings.HasPrefix(line, "# ") || strings.TrimSpace(line[2:]) == "" {
				add(n, true, "the file must start with a title line: # Name of the site")
			}
			seenTitle = true
			continue
		}
		switch {
		case strings.HasPrefix(line, "# "):
			add(n, true, "a second # title; only one is allowed, use ## for sections")
		case strings.HasPrefix(line, "## "):
			closeSection()
			section, sectionLine, sectionLinks = strings.TrimSpace(line[3:]), n, 0
			if section == "" {
				add(n, true, "a section heading with no name")
			}
		case strings.HasPrefix(line, ">") && section == "":
			seenSummary = true
		case baseLine.MatchString(line) && section == "":
			if u, err := url.Parse(baseLine.FindStringSubmatch(line)[1]); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				add(n, true, "Base URL must be a full http or https address")
			}
		case section != "" && listItem.MatchString(line):
			item := listItem.FindStringSubmatch(line)[1]
			m := linkItem.FindStringSubmatch(item)
			if m == nil {
				add(n, true, "a list item in a section must start with a link: - [name](url)")
				continue
			}
			sectionLinks++
			name, target, rest := strings.TrimSpace(m[1]), m[2], strings.TrimSpace(m[3])
			if name == "" {
				add(n, true, "the link has no name")
			}
			if target == "" {
				add(n, true, "the link has no URL")
			} else if first, dup := seenURL[target]; dup {
				add(n, false, "%s is already listed on line %d", target, first)
			} else {
				seenURL[target] = n
			}
			if rest != "" && !strings.HasPrefix(rest, ":") {
				add(n, true, "notes after a link must start with a colon: - [name](url): notes")
			}
		}
	}
	closeSection()
	if !seenTitle {
		add(1, true, "the file is empty")
	} else if !seenSummary {
		add(1, false, "no summary; add a line starting with > under the title")
	}
	if seenTitle && section == "" {
		add(1, false, "no ## sections, so the file points to no pages")
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Line < out[b].Line })
	return out
}

// Page is what gen learns about one URL in the sitemap.
type Page struct {
	URL, Title, Description string
}

var (
	titleTag = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)
	metaTag  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	attr     = regexp.MustCompile(`(?is)([a-z:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	spaces   = regexp.MustCompile(`\s+`)
)

func tidy(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(html.UnescapeString(s), " "))
}

// Describe pulls the title and meta description out of a page's HTML.
func Describe(pageURL, body string) Page {
	page := Page{URL: pageURL}
	if m := titleTag.FindStringSubmatch(body); m != nil {
		page.Title = tidy(m[1])
	}
	for _, tag := range metaTag.FindAllString(body, -1) {
		attrs := map[string]string{}
		for _, m := range attr.FindAllStringSubmatch(tag, -1) {
			attrs[strings.ToLower(m[1])] = m[2] + m[3] + m[4]
		}
		if strings.EqualFold(attrs["name"], "description") && page.Description == "" {
			page.Description = tidy(attrs["content"])
		}
	}
	return page
}

// SitemapURLs returns the page addresses in a sitemap, in file order.
func SitemapURLs(data []byte) ([]string, error) {
	var doc struct {
		XMLName xml.Name
		URLs    []string `xml:"url>loc"`
		Nested  []string `xml:"sitemap>loc"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("not a sitemap: %w", err)
	}
	if len(doc.URLs) == 0 && len(doc.Nested) > 0 {
		return nil, fmt.Errorf("this is a sitemap index; pass one of the sitemaps it lists, such as %s", strings.TrimSpace(doc.Nested[0]))
	}
	var out []string
	for _, loc := range doc.URLs {
		if loc = strings.TrimSpace(loc); loc != "" {
			out = append(out, loc)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the sitemap lists no pages")
	}
	return out, nil
}

func sectionFor(pageURL string) string {
	u, err := url.Parse(pageURL)
	if err != nil {
		return "Pages"
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" {
		return "Pages"
	}
	name := strings.NewReplacer("-", " ", "_", " ").Replace(parts[0])
	return strings.ToUpper(name[:1]) + name[1:]
}

// Render writes the llms.txt text for a set of pages, grouped by the first part of their path.
func Render(title, summary string, pages []Page) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", title)
	if summary != "" {
		fmt.Fprintf(&b, "\n> %s\n", summary)
	}
	var order []string
	groups := map[string][]Page{}
	for _, p := range pages {
		s := sectionFor(p.URL)
		if _, ok := groups[s]; !ok {
			order = append(order, s)
		}
		groups[s] = append(groups[s], p)
	}
	for _, s := range order {
		fmt.Fprintf(&b, "\n## %s\n\n", s)
		for _, p := range groups[s] {
			name := strings.NewReplacer("[", "(", "]", ")").Replace(p.Title)
			if name == "" {
				name = p.URL
			}
			fmt.Fprintf(&b, "- [%s](%s)", name, p.URL)
			if p.Description != "" {
				fmt.Fprintf(&b, ": %s", p.Description)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

var client = &http.Client{Timeout: 15 * time.Second}

// read returns the contents of a local file or, for an http(s) address, of that URL.
func read(source string) ([]byte, error) {
	if !strings.HasPrefix(source, "http://") && !strings.HasPrefix(source, "https://") {
		return os.ReadFile(source)
	}
	req, err := http.NewRequest(http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", source, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func runCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	data, err := read(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "llmstxt:", err)
		return 2
	}
	findings := Check(string(data))
	errors := 0
	for _, f := range findings {
		fmt.Fprintln(stdout, f)
		if f.Error {
			errors++
		}
	}
	fmt.Fprintf(stdout, "%s, %s\n", count(errors, "error"), count(len(findings)-errors, "warning"))
	if errors > 0 {
		return 1
	}
	return 0
}

func runGen(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gen", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	title := flags.String("title", "", "")
	summary := flags.String("summary", "", "")
	limit := flags.Int("limit", 50, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 1 || *title == "" || *limit < 1 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	data, err := read(flags.Arg(0))
	if err == nil {
		var urls []string
		if urls, err = SitemapURLs(data); err == nil {
			if len(urls) > *limit {
				fmt.Fprintf(stderr, "llmstxt: the sitemap has %d pages; using the first %d (raise --limit for more)\n", len(urls), *limit)
				urls = urls[:*limit]
			}
			pages := make([]Page, 0, len(urls))
			for _, u := range urls {
				body, readErr := read(u)
				if readErr != nil {
					fmt.Fprintln(stderr, "llmstxt: skipped:", readErr)
					continue
				}
				pages = append(pages, Describe(u, string(body)))
			}
			fmt.Fprint(stdout, Render(*title, *summary, pages))
			return 0
		}
	}
	fmt.Fprintln(stderr, "llmstxt:", err)
	return 2
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "check":
		return runCheck(args[1:], stdout, stderr)
	case "gen":
		return runGen(args[1:], stdout, stderr)
	case "--version", "version":
		fmt.Fprintln(stdout, "llmstxt", version)
		return 0
	}
	fmt.Fprintln(stderr, usage)
	return 2
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
