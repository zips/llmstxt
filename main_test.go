package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const good = "# Oak & Ash\n\n> Handmade furniture, built to order.\n\nBase URL: https://shop.test/\n\nWe ship across Europe.\n\n## Docs\n\nGuides for buyers.\n\n- [Care guide](care.md): How to oil a table\n- [Delivery](https://shop.test/delivery)\n\n## Blog\n\n- [Why oak](/blog/why-oak)\n"

func messages(text string) string {
	var lines []string
	for _, f := range Check(text) {
		lines = append(lines, f.String())
	}
	return strings.Join(lines, "\n")
}

func TestAGoodFileHasNoFindings(t *testing.T) {
	if got := messages(good); got != "" {
		t.Fatalf("expected no findings, got:\n%s", got)
	}
	if got := messages("\xEF\xBB\xBF" + strings.ReplaceAll(good, "\n", "\r\n")); got != "" {
		t.Fatalf("a byte-order mark and Windows line endings should be fine, got:\n%s", got)
	}
}

func TestCheckFindsProblems(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"empty", "", "line 1: error: the file is empty"},
		{"no title", "Welcome\n\n## Docs\n\n- [a](a.md)\n", "line 1: error: the file must start with a title line"},
		{"two titles", "# A\n\n> s\n\n# B\n\n## D\n\n- [a](a.md)\n", "line 5: error: a second # title"},
		{"no summary", "# A\n\n## D\n\n- [a](a.md)\n", "line 1: warning: no summary"},
		{"no sections", "# A\n\n> s\n", "line 1: warning: no ## sections"},
		{"empty section", "# A\n\n> s\n\n## Docs\n\n## Blog\n\n- [a](a.md)\n", `line 5: warning: section "Docs" lists no links`},
		{"bare item", "# A\n\n> s\n\n## D\n\n- just text\n- [a](a.md)\n", "line 7: error: a list item in a section must start with a link"},
		{"no name", "# A\n\n> s\n\n## D\n\n- [](a.md)\n", "line 7: error: the link has no name"},
		{"no url", "# A\n\n> s\n\n## D\n\n- [a]()\n", "line 7: error: the link has no URL"},
		{"no colon", "# A\n\n> s\n\n## D\n\n- [a](a.md) the guide\n", "line 7: error: notes after a link must start with a colon"},
		{"duplicate", "# A\n\n> s\n\n## D\n\n- [a](a.md)\n- [again](a.md)\n", "line 8: warning: a.md is already listed on line 7"},
		{"bad base", "# A\n\n> s\n\nBase URL: shop.test\n\n## D\n\n- [a](a.md)\n", "line 5: error: Base URL must be a full http or https address"},
	}
	for _, c := range cases {
		if got := messages(c.text); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %q in:\n%s", c.name, c.want, got)
		}
	}
}

func TestCodeBlocksAndDetailListsAreLeftAlone(t *testing.T) {
	text := "# A\n\n> s\n\n- a plain list before any section is fine\n\n```\n# not a title\n- not a link\n```\n\n## D\n\n- [a](a.md)\n"
	if got := messages(text); got != "" {
		t.Fatalf("expected no findings, got:\n%s", got)
	}
}

func TestDescribeReadsTitleAndDescription(t *testing.T) {
	page := Describe("https://shop.test/a", "<html><head><TITLE>\n Oak &amp; Ash \n</TITLE><meta content='Tables,  made by hand.' name=\"description\"></head></html>")
	want := Page{"https://shop.test/a", "Oak & Ash", "Tables, made by hand."}
	if page != want {
		t.Fatalf("got %+v, want %+v", page, want)
	}
}

func TestSitemapURLs(t *testing.T) {
	urls, err := SitemapURLs([]byte(`<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc> https://shop.test/ </loc></url><url><loc>https://shop.test/docs/care</loc></url></urlset>`))
	if err != nil || fmt.Sprint(urls) != "[https://shop.test/ https://shop.test/docs/care]" {
		t.Fatalf("got %v, %v", urls, err)
	}
	if _, err := SitemapURLs([]byte(`<sitemapindex><sitemap><loc>https://shop.test/s1.xml</loc></sitemap></sitemapindex>`)); err == nil || !strings.Contains(err.Error(), "sitemap index") {
		t.Fatalf("a sitemap index should be explained, got %v", err)
	}
	if _, err := SitemapURLs([]byte("hello")); err == nil {
		t.Fatal("text that is not XML should be refused")
	}
}

func TestRenderGroupsPagesAndPassesItsOwnCheck(t *testing.T) {
	out := Render("Oak & Ash", "Handmade furniture.", []Page{
		{"https://shop.test/", "Home", "Tables and chairs."},
		{"https://shop.test/docs/care", "Care [guide]", ""},
		{"https://shop.test/about", "", ""},
		{"https://shop.test/docs/delivery", "Delivery", "Times and costs."},
	})
	want := "# Oak & Ash\n\n> Handmade furniture.\n\n## Pages\n\n- [Home](https://shop.test/): Tables and chairs.\n- [https://shop.test/about](https://shop.test/about)\n\n## Docs\n\n- [Care (guide)](https://shop.test/docs/care)\n- [Delivery](https://shop.test/docs/delivery): Times and costs.\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	if got := messages(out); got != "" {
		t.Fatalf("generated output should pass check, got:\n%s", got)
	}
}

func TestCommandsEndToEnd(t *testing.T) {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "<urlset><url><loc>%[1]s/</loc></url><url><loc>%[1]s/blog/why-oak</loc></url><url><loc>%[1]s/gone</loc></url></urlset>", server.URL)
	})
	mux.HandleFunc("/blog/why-oak", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<title>Why oak</title><meta name=description content=\"It lasts.\">")
	})
	mux.HandleFunc("/gone", http.NotFound)
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "llmstxt/") {
			t.Errorf("unexpected user agent %q", r.UserAgent())
		}
		fmt.Fprint(w, "<title>Home</title>")
	})

	var stdout, stderr bytes.Buffer
	if code := run([]string{"gen", "--title", "Shop", "--summary", "A shop.", server.URL + "/sitemap.xml"}, &stdout, &stderr); code != 0 {
		t.Fatalf("gen exited %d: %s", code, stderr.String())
	}
	want := fmt.Sprintf("# Shop\n\n> A shop.\n\n## Pages\n\n- [Home](%[1]s/)\n\n## Blog\n\n- [Why oak](%[1]s/blog/why-oak): It lasts.\n", server.URL)
	if stdout.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", stdout.String(), want)
	}
	if !strings.Contains(stderr.String(), "skipped") {
		t.Errorf("the missing page should be reported, got %q", stderr.String())
	}

	file := filepath.Join(t.TempDir(), "llms.txt")
	if err := os.WriteFile(file, stdout.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := run([]string{"check", file}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "0 errors, 0 warnings") {
		t.Fatalf("check exited %d: %s", code, stdout.String())
	}
	if err := os.WriteFile(file, []byte("no title here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"check", file}, &stdout, &stderr); code != 1 {
		t.Fatalf("a broken file should exit 1, got %d", code)
	}
	for _, args := range [][]string{{}, {"check"}, {"gen", "sitemap.xml"}, {"nope"}, {"check", filepath.Join(t.TempDir(), "missing.txt")}} {
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("%v should exit 2, got %d", args, code)
		}
	}
}
