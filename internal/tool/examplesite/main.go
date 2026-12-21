package main

// examplesite renders the executable examples into a static HTML site.
// It has no Markdown or static-site dependency: the input contract is the
// examples README table, per-example README files, source files, and the
// curated command captures below.

import (
	"context"
	"flag"
	"fmt"
	"html"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type exampleInfo struct {
	N            int
	Dir          string
	Theme        string
	Demonstrates string
	Events       string
}

type commandSpec struct {
	Command    string
	WantStatus int
}

type capturedCommand struct {
	Command string
	Output  string
	Status  int
}

type sourceFile struct {
	Rel  string
	Text string
}

var commandSpecs = map[string][]commandSpec{
	"01-taskfile-basics": {
		{Command: "zuru doctor"},
		{Command: "zuru list"},
		{Command: "zuru run"},
		{Command: "zuru run 'Greet:podhmo,2,true'"},
		{Command: `zuru run --task-json '{"name":"Tags","params":{"values":["alpha","beta"]}}'`},
		{Command: "zuru run 'Join:alpha,beta'"},
		{Command: "ZURU_EXAMPLE_NAME=podhmo zuru run Whoami"},
	},
	"02-dependencies": {
		{Command: "zuru run"},
		{Command: "zuru run Serial"},
		{Command: "zuru run Dedup"},
	},
	"03-commands-events": {
		{Command: "zuru run"},
		{Command: "zuru run Capture"},
		{Command: "zuru run FailCommand", WantStatus: 1},
	},
	"04-files-dry-run": {
		{Command: "zuru run --dry-run"},
		{Command: "zuru run --trace-effects"},
		{Command: "zuru run"},
	},
	"05-record-replay-testing": {
		{Command: "go test -tags task ."},
		{Command: "zuru run --replay-commands testdata/zuru/default.trace.jsonl"},
	},
	"06-project-layout": {
		{Command: "zuru run -f Taskfile.go -f task_helpers.go"},
		{Command: "zuru run -f Taskfile.go", WantStatus: 1},
		{Command: "zuru run -f worker/Taskfile.go Build"},
		{Command: "zuru run -f Taskfile.go -f task_helpers.go WorkerIn"},
	},
	"07-error-taxonomy": {
		{Command: "zuru run TaskError", WantStatus: 1},
		{Command: "zuru run CommandError", WantStatus: 1},
		{Command: "zuru run DependencyError", WantStatus: 1},
		{Command: "zuru run ExitError", WantStatus: 1},
		{Command: "zuru run CycleA", WantStatus: 1},
		{Command: "zuru run MissingTask", WantStatus: 2},
	},
	"08-output-formats": {
		{Command: "zuru --format text run"},
		{Command: "zuru run --quiet"},
		{Command: "zuru run --quiet Fail", WantStatus: 1},
	},
}

func main() {
	root := flag.String("root", ".", "repository root")
	out := flag.String("out", filepath.Join("examples", "_site"), "output directory")
	zuru := flag.String("zuru", "", "zuru binary used for command captures")
	flag.Parse()
	if *zuru == "" {
		fmt.Fprintln(os.Stderr, "examplesite: -zuru is required")
		os.Exit(2)
	}
	if err := generate(*root, *out, *zuru); err != nil {
		fmt.Fprintf(os.Stderr, "examplesite: %v\n", err)
		os.Exit(1)
	}
}

func generate(root, out, zuru string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	zuru, err = filepath.Abs(zuru)
	if err != nil {
		return err
	}
	examples, intro, err := readExamplesIndex(filepath.Join(root, "examples", "README.md"))
	if err != nil {
		return err
	}
	if len(examples) == 0 {
		return fmt.Errorf("no examples found")
	}
	for i, ex := range examples {
		if ex.N != i+1 {
			return fmt.Errorf("examples are not contiguous: row %d is example %d", i+1, ex.N)
		}
		if st, err := os.Stat(filepath.Join(root, "examples", ex.Dir)); err != nil || !st.IsDir() {
			return fmt.Errorf("example directory %s: %w", ex.Dir, err)
		}
	}

	work, err := os.MkdirTemp("", "zuru-examplesite-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	workRepo := filepath.Join(work, "repo")
	if err := copyRepo(root, workRepo); err != nil {
		return fmt.Errorf("copy repository for captures: %w", err)
	}
	captures, err := runCaptures(workRepo, zuru, examples)
	if err != nil {
		return err
	}

	if err := prepareOutputDir(out); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(out, "examples"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "index.html"), []byte(renderLanding(len(examples))), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "examples", "style.css"), []byte(styleCSS+outputCSS), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "examples", "index.html"), []byte(renderExamplesIndex(examples, intro)), 0o644); err != nil {
		return err
	}
	for i, ex := range examples {
		readme, err := os.ReadFile(filepath.Join(root, "examples", ex.Dir, "README.md"))
		if err != nil {
			return err
		}
		files, err := readSourceFiles(filepath.Join(root, "examples", ex.Dir))
		if err != nil {
			return err
		}
		var prev, next *exampleInfo
		if i > 0 {
			p := examples[i-1]
			prev = &p
		}
		if i+1 < len(examples) {
			n := examples[i+1]
			next = &n
		}
		page := renderExample(ex, string(readme), files, captures[ex.Dir], prev, next, len(examples))
		dir := filepath.Join(out, "examples", ex.Dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func readExamplesIndex(path string) ([]exampleInfo, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	text := string(b)
	var examples []exampleInfo
	for _, line := range strings.Split(text, "\n") {
		if !isTableRow(line) || !strings.Contains(line, "](") {
			continue
		}
		cells := splitTableRow(line)
		if len(cells) < 4 {
			continue
		}
		link := cells[0]
		start := strings.Index(link, "](")
		end := strings.Index(link[start+2:], ")")
		if start < 0 || end < 0 {
			continue
		}
		dir := strings.TrimSuffix(link[start+2:start+2+end], "/")
		if dir == "" {
			continue
		}
		prefix := dir
		if i := strings.Index(prefix, "-"); i >= 0 {
			prefix = prefix[:i]
		}
		n, err := strconv.Atoi(prefix)
		if err != nil {
			continue
		}
		examples = append(examples, exampleInfo{N: n, Dir: dir, Theme: cells[1], Demonstrates: cells[2], Events: cells[3]})
	}
	intro := text
	if i := strings.Index(text, "\n## Examples"); i >= 0 {
		intro = text[:i]
	}
	if i := strings.Index(text, "\n## HTML rendering"); i >= 0 {
		intro += "\n" + strings.TrimSpace(text[i:])
	}
	lines := strings.Split(intro, "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "# ") {
		lines = lines[1:]
	}
	intro = strings.TrimSpace(strings.Join(lines, "\n"))
	return examples, intro, nil
}

func copyRepo(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if parts[0] == ".git" || (len(parts) >= 2 && parts[0] == "examples" && parts[len(parts)-1] == "_site") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if len(parts) >= 3 && parts[0] == "examples" && parts[2] == "out" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode())
	})
}

const outputMarker = ".examplesite-generated"

func prepareOutputDir(out string) error {
	st, err := os.Stat(out)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		return writeOutputMarker(out)
	}
	if !st.IsDir() {
		return fmt.Errorf("output path %s is not a directory", out)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return writeOutputMarker(out)
	}
	if _, err := os.Stat(filepath.Join(out, outputMarker)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("refusing to overwrite non-empty output directory %s without %s", out, outputMarker)
		}
		return err
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	return writeOutputMarker(out)
}

func writeOutputMarker(out string) error {
	return os.WriteFile(filepath.Join(out, outputMarker), []byte("generated by examplesite; safe to replace\n"), 0o644)
}

func runCaptures(workRepo, zuru string, examples []exampleInfo) (map[string][]capturedCommand, error) {
	out := map[string][]capturedCommand{}
	for _, ex := range examples {
		specs := commandSpecs[ex.Dir]
		if len(specs) == 0 {
			return nil, fmt.Errorf("example %s has no command capture spec", ex.Dir)
		}
		dir := filepath.Join(workRepo, "examples", ex.Dir)
		for _, spec := range specs {
			capture, err := runCapture(dir, zuru, spec, workRepo)
			if err != nil {
				return nil, fmt.Errorf("%s: %s: %w", ex.Dir, spec.Command, err)
			}
			out[ex.Dir] = append(out[ex.Dir], capture)
		}
	}
	return out, nil
}

func runCapture(dir, zuru string, spec commandSpec, workRepo string) (capturedCommand, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", spec.Command)
	cmd.Dir = dir
	env := os.Environ()
	env = replaceEnv(env, "ZURU_REPORT_FORMAT", "text")
	env = replaceEnv(env, "PATH", filepath.Dir(zuru)+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Env = env
	b, err := cmd.CombinedOutput()
	status := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			status = exit.ExitCode()
		} else {
			status = -1
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return capturedCommand{}, fmt.Errorf("timed out")
	}
	if status != spec.WantStatus {
		return capturedCommand{}, fmt.Errorf("exit status %d, want %d\n%s", status, spec.WantStatus, b)
	}
	return capturedCommand{Command: spec.Command, Output: normalizeOutput(string(b), workRepo), Status: status}, nil
}

func replaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, item := range env {
		if strings.HasPrefix(item, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

var transientPatterns = []struct {
	re  *regexp.Regexp
	rep string
}{
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z`), "<timestamp>"},
	{regexp.MustCompile(`run-[0-9a-f]{32}`), "<run-id>"},
	{regexp.MustCompile(`zuru-diagnostic-[0-9]+\.jsonl`), "zuru-diagnostic-<random>.jsonl"},
}

func normalizeOutput(s, workRepo string) string {
	s = strings.ReplaceAll(s, workRepo, "$REPO")
	for _, p := range transientPatterns {
		s = p.re.ReplaceAllString(s, p.rep)
	}
	return strings.TrimRight(s, "\n")
}

func readSourceFiles(base string) ([]sourceFile, error) {
	var paths []string
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "out" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if name == "README.md" || strings.HasSuffix(name, ".trace.jsonl") || filepath.Ext(name) == ".go" {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(paths, func(i, j int) bool {
		ri, rj := sourceRank(base, paths[i]), sourceRank(base, paths[j])
		if ri.rank != rj.rank {
			return ri.rank < rj.rank
		}
		return ri.rel < rj.rel
	})
	var files []sourceFile
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return nil, err
		}
		files = append(files, sourceFile{Rel: filepath.ToSlash(rel), Text: strings.TrimRight(string(b), "\n")})
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s has no source files", base)
	}
	return files, nil
}

type rankRel struct {
	rank int
	rel  string
}

func sourceRank(base, path string) rankRel {
	rel, _ := filepath.Rel(base, path)
	rel = filepath.ToSlash(rel)
	rank := 3
	switch {
	case rel == "Taskfile.go":
		rank = 0
	case strings.HasSuffix(rel, "_test.go"):
		rank = 2
	case filepath.Ext(rel) == ".go":
		rank = 1
	default:
		rank = 4
	}
	return rankRel{rank: rank, rel: rel}
}

func renderLanding(count int) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>zuru examples</title>
<link rel="stylesheet" href="examples/style.css">
</head>
<body>
<header class="hero"><p class="kicker">executable examples</p><h1>zuru examples</h1><p class="position">latest main · %d examples · captured with text output</p></header>
<main>
<section class="prose intro">
<p>zuru is a JSONL-first task runner that executes real Go Taskfiles. These pages render the executable examples as a static site and capture representative runs with <code>ZURU_REPORT_FORMAT=text</code> so the output is readable without losing sight of the underlying event behavior.</p>
<p><strong><a href="examples/">Browse the examples</a></strong> · <a href="https://github.com/podhmo/zuru">Repository</a> · <a href="https://pkg.go.dev/github.com/podhmo/zuru/task">Taskfile API</a></p>
</section>
</main>
</body>
</html>
`, count)
}

func renderExamplesIndex(examples []exampleInfo, intro string) string {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>zuru examples</title>\n<link rel=\"stylesheet\" href=\"style.css\">\n</head>\n<body>\n")
	fmt.Fprintf(&b, "<header class=\"hero\"><p class=\"kicker\">executable examples</p><h1>zuru examples</h1><p class=\"position\">%d examples · index</p></header>\n", len(examples))
	b.WriteString("<main>\n")
	if intro != "" {
		b.WriteString("<section class=\"prose intro\">")
		b.WriteString(renderMarkdown(intro))
		b.WriteString("</section>\n")
	}
	b.WriteString("<section><h2>Examples</h2><ol class=\"stepindex\">\n")
	for _, ex := range examples {
		fmt.Fprintf(&b, "<li><a href=\"%s/\"><span class=\"stepnum\">%02d</span><span><strong>%s</strong><small>%s</small></span></a></li>\n", ex.Dir, ex.N, html.EscapeString(ex.Dir), renderInline(ex.Theme))
	}
	b.WriteString("</ol></section>\n</main>\n")
	b.WriteString(codeThemeScript())
	b.WriteString("</body>\n</html>\n")
	return b.String()
}

func renderExample(ex exampleInfo, readme string, files []sourceFile, captures []capturedCommand, prev, next *exampleInfo, total int) string {
	var b strings.Builder
	title := fmt.Sprintf("%02d: %s", ex.N, ex.Dir)
	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>%s · zuru examples</title>\n<link rel=\"stylesheet\" href=\"../style.css\">\n</head>\n<body>\n", html.EscapeString(title))
	fmt.Fprintf(&b, "<header class=\"hero step\"><p class=\"kicker\">example %d of %d</p><h1>%s</h1><p class=\"position\">%s</p></header>\n", ex.N, total, html.EscapeString(ex.Dir), renderInline(ex.Theme))
	writeExampleNav(&b, ex, prev, next, "top")
	b.WriteString("<main>\n")
	body := strings.TrimSpace(readme)
	if strings.HasPrefix(body, "# ") {
		if i := strings.Index(body, "\n"); i >= 0 {
			body = strings.TrimSpace(body[i+1:])
		}
	}
	b.WriteString("<section class=\"prose\">")
	b.WriteString(renderMarkdown(body))
	b.WriteString("</section>\n")
	b.WriteString("<section class=\"runresults\"><h2>Captured output</h2><p class=\"capturenote\">Captured while generating this site with <code>ZURU_REPORT_FORMAT=text</code>. Parallel ordering can vary; transient timestamps, run IDs, and temporary paths are normalized.</p>\n")
	for _, capture := range captures {
		fmt.Fprintf(&b, "<article class=\"runresult\"><h3><code>%s</code></h3><p class=\"status\">exit status %d</p>", html.EscapeString(capture.Command), capture.Status)
		output := capture.Output
		if output == "" {
			output = "(no output)"
		}
		fmt.Fprintf(&b, "<pre class=\"output\" tabindex=\"0\"><code>%s</code></pre></article>\n", html.EscapeString(output))
	}
	b.WriteString("</section>\n")
	for _, file := range files {
		fmt.Fprintf(&b, "<section class=\"sourcefile\" id=\"%s\"><h2><code>%s</code></h2>\n", html.EscapeString(anchor(file.Rel)), html.EscapeString(file.Rel))
		b.WriteString(renderCodeBlock(file.Text, codeLanguage(file.Rel), 1))
		b.WriteString("</section>\n")
	}
	b.WriteString("</main>\n")
	writeExampleNav(&b, ex, prev, next, "bottom")
	b.WriteString(codeThemeScript())
	b.WriteString("</body>\n</html>\n")
	return b.String()
}

func writeExampleNav(b *strings.Builder, ex exampleInfo, prev, next *exampleInfo, where string) {
	fmt.Fprintf(b, "<nav class=\"topnav %s\" aria-label=\"Example navigation\">", where)
	if prev != nil {
		fmt.Fprintf(b, "<a class=\"navhit prev\" rel=\"prev\" href=\"../%s/\">← example %02d</a>", prev.Dir, prev.N)
	} else {
		b.WriteString("<span class=\"navhit disabled\" aria-disabled=\"true\">← previous</span>")
	}
	fmt.Fprintf(b, "<a class=\"navhit index\" href=\"../index.html\">index · example %d</a>", ex.N)
	if next != nil {
		fmt.Fprintf(b, "<a class=\"navhit next\" rel=\"next\" href=\"../%s/\">example %02d →</a>", next.Dir, next.N)
	} else {
		b.WriteString("<span class=\"navhit disabled\" aria-disabled=\"true\">next →</span>")
	}
	b.WriteString("</nav>\n")
}

func anchor(rel string) string {
	var b strings.Builder
	for _, r := range rel {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

const outputCSS = `
.runresults { margin: 30px 0 36px; }
.runresults > h2 { margin-bottom: 6px; }
.capturenote { color: var(--muted); max-width: 74ch; }
.runresult { margin: 16px 0 24px; }
.runresult h3 { margin: 0 0 4px; font-size: 0.98rem; }
.status { margin: 0 0 6px; color: var(--muted); font-size: 0.88rem; }
pre.output {
  overflow: auto;
  max-height: 520px;
  margin: 0;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: #050608;
  color: #f4f7fb;
  font: 13px/1.5 ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
  white-space: pre;
}
`
