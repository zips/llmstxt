# llmstxt

[![CI](https://github.com/zips/llmstxt/actions/workflows/ci.yml/badge.svg)](https://github.com/zips/llmstxt/actions/workflows/ci.yml)

Check an `llms.txt` file, or generate one from your sitemap.

[`llms.txt`](https://llmstxt.org) is a Markdown file a website publishes to tell AI models which of its pages matter and what each one is about. It is read by programs, so small format mistakes (a missing title, a list item that is not a link) mean your pages are skipped. llmstxt finds those mistakes, and writes a first draft of the file for a site that does not have one. Go, standard library only, one binary.

```console
$ llmstxt check llms.txt
line 1: warning: no summary; add a line starting with > under the title
line 5: error: notes after a link must start with a colon: - [name](url): notes
line 6: error: a list item in a section must start with a link: - [name](url)
2 errors, 1 warning
```

## Install

```bash
go install github.com/zips/llmstxt@latest
```

## Check a file

```bash
llmstxt check llms.txt
llmstxt check https://example.com/llms.txt
```

| Finding | Level |
| --- | --- |
| The file does not start with `# Name` | error |
| More than one `#` title | error |
| A list item in a `##` section that does not start with `[name](url)` | error |
| A link with no name or no URL | error |
| Notes after a link that do not start with `:` | error |
| `Base URL:` that is not a full http or https address | error |
| No `>` summary under the title | warning |
| No `##` sections, or a section with no links | warning |
| The same URL listed twice | warning |

Exit code 0 when there are no errors, 1 when there are, 2 when the file could not be read. Warnings do not fail the check, so it can run in CI.

## Generate a draft

```bash
llmstxt gen --title "Oak & Ash" --summary "Handmade furniture, built to order." https://example.com/sitemap.xml > llms.txt
```

It reads the sitemap, fetches each page for its title and meta description, and groups the pages by the first part of their path (`/docs/...` becomes `## Docs`). Options go before the sitemap.

| Option | Meaning |
| --- | --- |
| `--title` | The site or project name. Required |
| `--summary` | One or two sentences for the `>` line |
| `--limit` | The most pages to fetch. Default 50 |

```markdown
# Oak & Ash

> Handmade furniture, built to order.

## Pages

- [Home](https://example.com/): Tables and chairs.

## Docs

- [Care guide](https://example.com/docs/care): How to oil a table.
```

Treat the output as a draft. A good llms.txt is short and chosen by a person: delete the pages a model does not need and rewrite the notes.

## Limits

- `check` tests the format. It does not fetch the links to see whether they work.
- `gen` reads one sitemap file, not a sitemap index, and does not read compressed (`.gz`) sitemaps.
- `gen` fetches pages one at a time and reads the HTML the server sends, so pages built with JavaScript may have no title.
- The format is young and still changing. This follows llmstxt.org as of December 2026.

## Develop

```bash
go vet ./...
go test -race ./...
```

MIT licensed.
