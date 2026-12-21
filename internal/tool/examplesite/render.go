package main

import (
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func codeLanguage(rel string) string {
	switch filepath.Ext(rel) {
	case ".go":
		return "go"
	case ".jsonl":
		return "jsonl"
	default:
		if strings.HasPrefix(filepath.Base(rel), "expected") {
			return "output"
		}
		return "text"
	}
}

func renderCodeBlock(src, lang string, start int) string {
	if start < 1 {
		start = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<figure class=\"codewrap lang-%s\"><figcaption>%s</figcaption><pre class=\"code\" tabindex=\"0\"><code style=\"counter-reset: code-line %d\">", html.EscapeString(lang), html.EscapeString(strings.ToUpper(lang)), start-1)
	for _, line := range strings.Split(src, "\n") {
		b.WriteString(`<span class="line">`)
		b.WriteString(html.EscapeString(line))
		b.WriteString(`</span>`)
	}
	b.WriteString("</code></pre></figure>\n")
	return b.String()
}

func codeThemeScript() string {
	return `<script>
(() => {
  const theme = new URLSearchParams(location.search).get("code-theme");
  if (["paper", "mono"].includes(theme)) {
    document.documentElement.dataset.codeTheme = theme;
  }
})();
</script>
`
}

func renderMarkdown(src string) string {
	return renderMarkdownBlocks(src, false)
}

// renderRepoMarkdown renders a Markdown file that lives in the repository
// but is embedded outside the repository browser. Repository-relative links
// must become absolute GitHub links or they escape the generated site.
func renderRepoMarkdown(src string) string {
	return renderMarkdownBlocks(src, true)
}

func renderMarkdownBlocks(src string, repoLinks bool) string {
	lines := strings.Split(strings.TrimSpace(src), "\n")
	var out strings.Builder
	for i := 0; i < len(lines); {
		line := lines[i]
		trim := strings.TrimSpace(line)
		if trim == "" {
			i++
			continue
		}
		if strings.HasPrefix(trim, "```") {
			lang := strings.TrimSpace(strings.TrimPrefix(trim, "```"))
			if lang == "" {
				lang = "text"
			}
			i++
			var code []string
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				code = append(code, lines[i])
				i++
			}
			if i < len(lines) {
				i++
			}
			out.WriteString(renderCodeBlock(strings.Join(code, "\n"), lang, 1))
			continue
		}
		if level, text, ok := markdownHeading(line); ok {
			// The generated shells already own the page H1. Markdown H1s are
			// section titles when embedded in a shell page.
			tag := "h2"
			if level > 2 {
				tag = "h3"
			}
			out.WriteString("<" + tag + ">")
			out.WriteString(renderInlineLinks(text, repoLinks))
			out.WriteString("</" + tag + ">\n")
			i++
			continue
		}
		if isTableStart(lines, i) {
			var rows [][]string
			for i < len(lines) && isTableRow(lines[i]) {
				rows = append(rows, splitTableRow(lines[i]))
				i++
			}
			out.WriteString("<table><thead><tr>")
			for _, cell := range rows[0] {
				out.WriteString("<th>")
				out.WriteString(renderInlineLinks(cell, repoLinks))
				out.WriteString("</th>")
			}
			out.WriteString("</tr></thead><tbody>")
			for _, row := range rows[2:] {
				out.WriteString("<tr>")
				for _, cell := range row {
					out.WriteString("<td>")
					out.WriteString(renderInlineLinks(cell, repoLinks))
					out.WriteString("</td>")
				}
				out.WriteString("</tr>")
			}
			out.WriteString("</tbody></table>\n")
			continue
		}
		if kind, _, ok := markdownListMarker(line); ok {
			var items []string
			var current strings.Builder
			flush := func() {
				if strings.TrimSpace(current.String()) != "" {
					items = append(items, strings.TrimSpace(current.String()))
				}
				current.Reset()
			}
			for i < len(lines) {
				itemKind, itemText, itemStart := markdownListMarker(lines[i])
				if itemStart {
					if itemKind != kind {
						break
					}
					flush()
					current.WriteString(itemText)
					i++
					continue
				}
				if strings.TrimSpace(lines[i]) == "" {
					next := i
					for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
						next++
					}
					if next >= len(lines) {
						break
					}
					nextKind, _, nextItem := markdownListMarker(lines[next])
					if !nextItem || nextKind != kind {
						break
					}
					i = next
					continue
				}
				if strings.HasPrefix(lines[i], "  ") {
					if current.Len() > 0 {
						current.WriteByte(' ')
					}
					current.WriteString(strings.TrimSpace(lines[i]))
					i++
					continue
				}
				break
			}
			flush()
			if len(items) > 0 {
				out.WriteString("<" + kind + ">")
				for _, item := range items {
					out.WriteString("<li>")
					out.WriteString(renderInlineLinks(item, repoLinks))
					out.WriteString("</li>")
				}
				out.WriteString("</" + kind + ">\n")
				continue
			}
		}
		if strings.HasPrefix(line, "    ") {
			var code []string
			for i < len(lines) && (strings.HasPrefix(lines[i], "    ") || strings.TrimSpace(lines[i]) == "") {
				if strings.TrimSpace(lines[i]) != "" {
					code = append(code, strings.TrimPrefix(lines[i], "    "))
				}
				i++
			}
			out.WriteString(renderCodeBlock(strings.Join(code, "\n"), "text", 1))
			continue
		}

		var part []string
		for i < len(lines) {
			if strings.TrimSpace(lines[i]) == "" || startsMarkdownBlock(lines, i) {
				break
			}
			part = append(part, strings.TrimSpace(lines[i]))
			i++
		}
		if len(part) == 0 {
			i++
			continue
		}
		out.WriteString("<p>")
		out.WriteString(renderInlineLinks(strings.Join(part, " "), repoLinks))
		out.WriteString("</p>\n")
	}
	return out.String()
}

func markdownHeading(line string) (int, string, bool) {
	trim := strings.TrimSpace(line)
	for level := 3; level >= 1; level-- {
		prefix := strings.Repeat("#", level) + " "
		if strings.HasPrefix(trim, prefix) {
			return level, strings.TrimPrefix(trim, prefix), true
		}
	}
	return 0, "", false
}

func markdownListMarker(line string) (string, string, bool) {
	trim := strings.TrimSpace(line)
	if strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") {
		return "ul", strings.TrimSpace(trim[2:]), true
	}
	if dot := strings.Index(trim, ". "); dot > 0 {
		if _, err := strconv.Atoi(trim[:dot]); err == nil {
			return "ol", strings.TrimSpace(trim[dot+2:]), true
		}
	}
	return "", "", false
}

func isTableRow(line string) bool {
	trim := strings.TrimSpace(line)
	return strings.HasPrefix(trim, "|") && strings.HasSuffix(trim, "|")
}

func splitTableRow(line string) []string {
	trim := strings.TrimSpace(line)
	trim = strings.TrimPrefix(trim, "|")
	trim = strings.TrimSuffix(trim, "|")
	parts := strings.Split(trim, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isTableSeparator(line string) bool {
	if !isTableRow(line) {
		return false
	}
	for _, cell := range splitTableRow(line) {
		if strings.Trim(cell, "-: ") != "" {
			return false
		}
	}
	return true
}

func isTableStart(lines []string, i int) bool {
	return i+1 < len(lines) && isTableRow(lines[i]) && isTableSeparator(lines[i+1])
}

func startsMarkdownBlock(lines []string, i int) bool {
	line := lines[i]
	trim := strings.TrimSpace(line)
	if strings.HasPrefix(trim, "```") || strings.HasPrefix(line, "    ") {
		return true
	}
	if _, _, ok := markdownHeading(line); ok {
		return true
	}
	if _, _, ok := markdownListMarker(line); ok {
		return true
	}
	return isTableStart(lines, i)
}

var (
	inlineCodeRE = regexp.MustCompile("`([^`]+)`")
	linkRE       = regexp.MustCompile(`\[([^]]+)\]\(([^)]+)\)`)
)

func renderInline(s string) string {
	return renderInlineLinks(s, false)
}

func renderInlineLinks(s string, repoLinks bool) string {
	esc := html.EscapeString(s)
	esc = linkRE.ReplaceAllStringFunc(esc, func(m string) string {
		parts := linkRE.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		target := parts[2]
		if repoLinks {
			rel := target
			for strings.HasPrefix(rel, "../") {
				rel = strings.TrimPrefix(rel, "../")
			}
			if rel != target {
				target = "https://github.com/podhmo/zuru/blob/main/" + rel
			}
		}
		return `<a href="` + html.EscapeString(target) + `">` + parts[1] + `</a>`
	})
	esc = inlineCodeRE.ReplaceAllString(esc, `<code>$1</code>`)
	return esc
}

const styleCSS = `:root {
  color-scheme: dark;
  --bg: #0d1117;
  --panel: #161b22;
  --panel2: #1f2630;
  --text: #e6edf3;
  --muted: #9da7b3;
  --link: #79c0ff;
  --border: #30363d;
  --accent: #d2a8ff;
}
* { box-sizing: border-box; }
html { background: var(--bg); }
body {
  margin: 0 auto;
  max-width: 980px;
  padding: 0 22px 32px;
  color: var(--text);
  background: var(--bg);
  font: 16px/1.65 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
}
.hero {
  margin: 28px 0 14px;
  padding: 24px;
  border: 1px solid var(--border);
  border-radius: 18px;
  background: linear-gradient(135deg, var(--panel), #10151d);
}
.hero h1 { margin: 0; font-size: clamp(2rem, 6vw, 4rem); line-height: 1.05; }
.hero.step h1 { font-size: clamp(1.8rem, 5vw, 3.2rem); font-family: ui-monospace, SFMono-Regular, Consolas, monospace; }
.kicker { margin: 0 0 8px; color: var(--accent); font: 700 0.78rem/1 ui-monospace, SFMono-Regular, Consolas, monospace; letter-spacing: .12em; text-transform: uppercase; }
.position { margin: 12px 0 0; color: var(--muted); }
.topnav {
  position: sticky;
  top: 0;
  z-index: 2;
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  gap: 10px;
  align-items: center;
  margin: 12px 0 24px;
  padding: 10px 0;
  background: color-mix(in srgb, var(--bg) 92%, transparent);
  backdrop-filter: blur(8px);
}
.topnav.bottom { position: static; margin-top: 28px; }
.navhit {
  display: block;
  min-height: 44px;
  padding: 10px 14px;
  border: 1px solid var(--border);
  border-radius: 12px;
  color: var(--link);
  background: var(--panel);
  text-decoration: none;
  font-weight: 650;
}
.navhit.next { text-align: right; }
.navhit.index { white-space: nowrap; color: var(--muted); }
.navhit.disabled { color: #596270; background: transparent; }
a { color: var(--link); }
a:focus-visible, .navhit:focus-visible, pre.code:focus-visible { outline: 3px solid var(--accent); outline-offset: 2px; }
main { min-width: 0; }
.prose {
  margin: 18px 0;
  padding: 0 2px;
  max-width: 74ch;
}
.prose p { margin: 0.7em 0; }
.prose ul, .prose ol { margin: 0.5em 0 0.5em 1.2em; padding: 0; }
.prose table { width: 100%; margin: 0.9em 0; border-collapse: collapse; font-size: 0.95em; }
.prose th, .prose td { padding: 0.45em 0.6em; border: 1px solid var(--border); text-align: left; vertical-align: top; }
.prose th { background: var(--panel2); }
.intro {
  padding: 18px 20px;
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--panel);
}
.sourcefile { margin: 28px 0 36px; }
.sourcefile > h2 {
  margin: 0 0 8px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
  color: var(--muted);
  font-size: 1rem;
}
.codewrap {
  --code-bg: #050608;
  --code-chrome: #050608;
  --code-text: #f4f7fb;
  --code-muted: #8b95a3;
  --code-border: #f4f7fb;
  --code-accent: #f4f7fb;
  position: relative;
  margin: 12px 0 22px;
  overflow: hidden;
  border-width: 0;
  border-style: solid;
  border-color: var(--code-border);
  border-radius: 8px;
  background: var(--code-bg);
  box-shadow: none;
}
.codewrap::before {
  position: absolute;
  top: 8px;
  bottom: 8px;
  left: 0;
  width: 4px;
  border-radius: 999px;
  background: rgb(244 247 251 / 0.32);
  content: "";
}
.codewrap figcaption {
  display: flex;
  align-items: center;
  min-height: 22px;
  padding: 8px 12px 7px;
  border-bottom: 0;
  color: var(--code-accent);
  background: var(--code-chrome);
  font: 700 0.69rem/1 ui-monospace, SFMono-Regular, Consolas, monospace;
  letter-spacing: 0.14em;
}
pre.code {
  overflow-x: auto;
  margin: 0;
  padding: 0 0 12px;
  border: 0;
  border-radius: 0;
  background: var(--code-bg);
  color: var(--code-text);
  font: 15px/1.55 ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
  tab-size: 2;
  counter-reset: code-line;
}
pre.code .line {
  position: relative;
  display: block;
  min-height: 1.55em;
  padding: 0 16px;
  white-space: pre;
}
pre.code .line::before {
  position: absolute;
  left: 0;
  width: 42px;
  padding-right: 10px;
  color: var(--code-muted);
  border-right: 1px solid color-mix(in srgb, var(--code-border) 62%, transparent);
  content: none;
  counter-increment: code-line;
  font-size: 0.78em;
  text-align: right;
  user-select: none;
}
html[data-code-theme="paper"] .codewrap {
  --code-bg: #f8f5ed;
  --code-chrome: #ece5d8;
  --code-text: #1f2937;
  --code-muted: #9a917f;
  --code-border: #d8cfbd;
  --code-accent: #8250df;
  border-width: 2px;
  border-radius: 12px;
  box-shadow: 0 10px 26px rgb(0 0 0 / 0.18);
}
html[data-code-theme="paper"] .codewrap::before { content: none; }
html[data-code-theme="paper"] .codewrap figcaption {
  min-height: 34px;
  padding: 7px 12px;
  border-bottom: 1px solid color-mix(in srgb, var(--code-border) 76%, transparent);
}
html[data-code-theme="paper"] pre.code {
  padding: 10px 0 12px;
  font-size: 14px;
}
html[data-code-theme="paper"] pre.code .line { padding-left: 58px; }
html[data-code-theme="paper"] pre.code .line::before { content: counter(code-line); }
html[data-code-theme="paper"] pre.code .line:hover { background: rgb(80 55 0 / 0.045); }
code { font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace; }
p code, li code, h2 code { color: #a5d6ff; }
.stepindex {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin: 0;
  padding: 0;
  list-style: none;
  counter-reset: step;
}
.stepindex a {
  display: flex;
  gap: 12px;
  min-height: 56px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--panel);
  color: var(--text);
  text-decoration: none;
}
.stepindex a:hover { border-color: var(--link); }
.stepnum { color: var(--accent); font: 700 1rem/1.4 ui-monospace, SFMono-Regular, Consolas, monospace; }
.stepindex small { display: block; margin-top: 4px; color: var(--muted); line-height: 1.35; }
.stepindex strong { line-height: 1.25; }
@media (max-width: 680px) {
  body { padding: 0 12px 24px; font-size: 15.5px; }
  .hero { padding: 18px; border-radius: 14px; }
  .topnav { grid-template-columns: 1fr 1fr; }
  .topnav .index { grid-column: 1 / -1; grid-row: 1; text-align: center; }
  .topnav .prev { grid-column: 1; grid-row: 2; }
  .topnav .next { grid-column: 2; grid-row: 2; }
  .topnav .disabled:first-child { grid-column: 1; grid-row: 2; }
  .topnav .disabled:last-child { grid-column: 2; grid-row: 2; }
  .navhit { min-height: 48px; padding: 12px; }
  .stepindex { grid-template-columns: 1fr; }
  .codewrap::before { width: 3px; }
  .codewrap figcaption { padding-right: 10px; padding-left: 10px; }
  pre.code { padding: 8px 0 10px; font-size: 12.5px; }
  pre.code .line { padding-right: 8px; padding-left: 10px; white-space: pre-wrap; overflow-wrap: anywhere; }
  html[data-code-theme="paper"] pre.code .line { padding-left: 46px; }
  html[data-code-theme="paper"] pre.code .line::before { width: 32px; padding-right: 8px; }
}
`
