// Command todo-gc moves completed checkbox entries from a markdown ledger to its archive.
//
// Every archived item becomes one physical line that starts with its
// ancestor chain, so a grep hit on any word names the whole path:
//
//   - [x] Parent > Child > **Grandchild**: text joined from wrapped lines
//
// A completed item is archived together with its children, each on its own
// line, unless one of them is still open; such a subtree is reported and
// left in TODO.md. Notes without a checkbox (e.g. "完了の条件: ...") follow
// their owner and get the chain too, without a checkbox.
//
// By default the pair is TODO.md and TODO-archive.md below the positional
// root. The -input/-archive flags sweep another pair such as an
// open-questions ledger.
//
// Pre-existing archive entries are preserved; the tool does not
// rewrite them or migrate older archive formats. Running twice changes nothing.
//
// Without -w the result is only described and the exit status is 1 when
// any file would change. With -w both files are rewritten.
//
// Usage:
//
//	go run . <repo-root>
//	go run . -w <repo-root>
//	go run . -w -input <repo-root>/docs/open-questions.md -archive <repo-root>/docs/open-questions-archive.md
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

func main() {
	write := flag.Bool("w", false, "rewrite the input and archive files")
	input := flag.String("input", "", "input markdown file (default: <root>/TODO.md)")
	archive := flag.String("archive", "", "archive markdown file (default: <root>/TODO-archive.md)")
	flag.Parse()
	root := "."
	if flag.NArg() > 0 {
		root = flag.Arg(0)
	}
	if (*input == "") != (*archive == "") {
		fmt.Fprintln(os.Stderr, "-input and -archive must be specified together")
		os.Exit(2)
	}
	inputPath := *input
	archivePath := *archive
	if inputPath == "" {
		inputPath = filepath.Join(root, "TODO.md")
		archivePath = filepath.Join(root, "TODO-archive.md")
	}
	if err := runFiles(inputPath, archivePath, *write); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root string, write bool) error {
	return runFiles(filepath.Join(root, "TODO.md"), filepath.Join(root, "TODO-archive.md"), write)
}

func runFiles(todoPath, archivePath string, write bool) error {
	todo, err := os.ReadFile(todoPath)
	if err != nil {
		return err
	}
	archive, err := os.ReadFile(archivePath)
	if errors.Is(err, os.ErrNotExist) {
		archive = nil
	} else if err != nil {
		return err
	}
	res := GC(string(todo), string(archive))
	for _, w := range res.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	changed := res.TODO != string(todo) || res.Archive != string(archive)
	fmt.Fprintf(os.Stderr, "%d item(s) moved to the archive\n", res.Moved)
	if !write {
		if changed {
			return fmt.Errorf("%s or %s would change; rerun with -w", filepath.Base(todoPath), filepath.Base(archivePath))
		}
		return nil
	}
	// The archive goes first: if writing the input then fails, the moved items
	// are duplicated in both files rather than lost from both.
	if err := writeFile(archivePath, []byte(res.Archive), 0o644); err != nil {
		return err
	}
	return writeFile(todoPath, []byte(res.TODO), 0o644)
}

var writeFile = os.WriteFile

// Result is the outcome of one GC pass.
type Result struct {
	TODO     string
	Archive  string
	Moved    int // archived lines that came from TODO.md
	Warnings []string
}

// GC moves the completed items of todo to the end of archive.
func GC(todo, archive string) Result {
	var res Result

	todoDoc := parse(todo)
	var moved []string
	todoDoc.items = sweep(todoDoc.items, &moved, &res.Warnings)
	res.Moved = len(moved)
	res.Archive = archive
	if len(moved) == 0 {
		res.TODO = todo
		return res
	}
	res.TODO = squeezeBlank(todoDoc.render())

	trimmed := strings.TrimRight(archive, "\n")
	if trimmed == "" {
		res.Archive = strings.Join(moved, "\n") + "\n"
	} else {
		res.Archive = trimmed + "\n\n" + strings.Join(moved, "\n") + "\n"
	}
	return res
}

// node is one list item: its marker line, wrapped continuation lines, and
// nested items, all kept raw so untouched items render back unchanged.
type node struct {
	indent   int
	raw      []string // the marker line followed by continuation lines
	children []*node
}

// segment is either a run of passthrough lines or one top-level item.
type segment struct {
	lines []string
	item  *node
}

type document struct {
	items []segment
}

var markerRE = regexp.MustCompile(`^( *)- (.*)$`)

func parse(src string) *document {
	lines := strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	doc := &document{}
	var stack []*node
	// Blank lines are held until the next line shows whether they sit
	// inside an item (an indented marker or continuation follows) or
	// between top-level blocks.
	var blanks []string
	passthrough := func(ls ...string) {
		if k := len(doc.items); k > 0 && doc.items[k-1].item == nil {
			doc.items[k-1].lines = append(doc.items[k-1].lines, ls...)
		} else {
			doc.items = append(doc.items, segment{lines: ls})
		}
	}
	flushBlanks := func(inside bool) {
		if len(blanks) == 0 {
			return
		}
		if inside {
			top := stack[len(stack)-1]
			top.raw = append(top.raw, blanks...)
		} else {
			passthrough(blanks...)
		}
		blanks = nil
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			blanks = append(blanks, line)
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		// An indented marker with nothing open starts a top-level item too:
		// older archive entries were copied with their original indentation.
		if markerRE.MatchString(line) {
			flushBlanks(len(stack) > 0 && stack[0].indent < indent)
			n := &node{indent: indent, raw: []string{line}}
			for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
				stack = stack[:len(stack)-1]
			}
			if len(stack) == 0 {
				doc.items = append(doc.items, segment{item: n})
			} else {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			}
			stack = append(stack, n)
			continue
		}
		if indent > 0 && len(stack) > 0 {
			for len(stack) > 1 && stack[len(stack)-1].indent+2 > indent {
				stack = stack[:len(stack)-1]
			}
			flushBlanks(true)
			top := stack[len(stack)-1]
			top.raw = append(top.raw, line)
			continue
		}
		flushBlanks(false)
		stack = nil
		passthrough(line)
	}
	flushBlanks(false)
	return doc
}

func (d *document) render() string {
	var out []string
	for _, s := range d.items {
		if s.item == nil {
			out = append(out, s.lines...)
			continue
		}
		out = s.item.appendRaw(out)
	}
	return strings.Join(out, "\n") + "\n"
}

func (n *node) appendRaw(out []string) []string {
	out = append(out, n.raw...)
	for _, c := range n.children {
		out = c.appendRaw(out)
	}
	return out
}

type state int

const (
	note state = iota // "- text" without a checkbox
	open              // "- [ ]" or "- [-]"
	done              // "- [x]"
)

var checkboxRE = regexp.MustCompile(`^\[([ x-])\] `)

// split returns the state of n and its text with the wrapped lines joined.
func (n *node) split() (state, string) {
	text := markerRE.FindStringSubmatch(n.raw[0])[2]
	for _, l := range n.raw[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		text = joinWrapped(text, strings.TrimSpace(l))
	}
	st := note
	if m := checkboxRE.FindStringSubmatch(text); m != nil {
		text = text[len(m[0]):]
		st = open
		if m[1] == "x" {
			st = done
		}
	}
	return st, text
}

// joinWrapped joins two halves of a wrapped line. Between two non-ASCII
// characters (Japanese), or next to Japanese punctuation, the line break
// stood for nothing; elsewhere it stood for a space.
func joinWrapped(a, b string) string {
	last, _ := utf8.DecodeLastRuneInString(a)
	first, _ := utf8.DecodeRuneInString(b)
	if (last >= utf8.RuneSelf && first >= utf8.RuneSelf) ||
		strings.ContainsRune(closingPunct, last) || strings.ContainsRune(openingPunct, first) {
		return a + b
	}
	return a + " " + b
}

const (
	closingPunct = "、。，．）」』】"
	openingPunct = "（「『【"
)

var boldRE = regexp.MustCompile(`^\*\*(.+?)\*\*`)

// title is how an item is named in its descendants' chains: the bold
// title, else the text before the first colon, else the whole text.
func title(text string) string {
	if m := boldRE.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	for _, sep := range []string{": ", "："} {
		if i := strings.Index(text, sep); i > 0 {
			return text[:i]
		}
	}
	return text
}

func hasOpen(n *node) bool {
	for _, c := range n.children {
		if st, _ := c.split(); st == open || hasOpen(c) {
			return true
		}
	}
	return false
}

// flatten renders n and its descendants as one line each.
func flatten(n *node, chain []string, out []string) []string {
	st, text := n.split()
	prefix := "- "
	switch st {
	case done:
		prefix = "- [x] "
	case open:
		prefix = "- [ ] "
	}
	line := prefix + text
	if len(chain) > 0 {
		line = prefix + strings.Join(chain, " > ") + " > " + text
	}
	out = append(out, line)
	sub := append(append([]string(nil), chain...), title(text))
	for _, c := range n.children {
		out = flatten(c, sub, out)
	}
	return out
}

// sweep removes the completed subtrees under items and appends their
// flattened lines to moved.
func sweep(items []segment, moved *[]string, warnings *[]string) []segment {
	var kept []segment
	for _, s := range items {
		if s.item != nil && sweepNode(s.item, nil, moved, warnings) {
			continue
		}
		kept = append(kept, s)
	}
	return kept
}

// sweepNode reports whether n itself was archived. A note is never
// archived on its own, but completed items under it are.
func sweepNode(n *node, chain []string, moved *[]string, warnings *[]string) bool {
	st, text := n.split()
	if st == done {
		if hasOpen(n) {
			*warnings = append(*warnings, fmt.Sprintf("%q is [x] but has open children; left in place", title(text)))
			return false
		}
		*moved = flatten(n, chain, *moved)
		return true
	}
	sub := append(append([]string(nil), chain...), title(text))
	var kept []*node
	for _, c := range n.children {
		if !sweepNode(c, sub, moved, warnings) {
			kept = append(kept, c)
		}
	}
	n.children = kept
	return false
}

// squeezeBlank collapses runs of blank lines left behind by removed items.
func squeezeBlank(s string) string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		if l == "" && len(out) > 0 && out[len(out)-1] == "" {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n") + "\n"
}
