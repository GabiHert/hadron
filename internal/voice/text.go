package voice

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	fenceRe    = regexp.MustCompile("(?s)```.*?(```|$)")
	inlineCode = regexp.MustCompile("`([^`\n]*)`")
	imageRe    = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkRe     = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	urlRe      = regexp.MustCompile(`https?://[^\s)>\]]+`)
	headingRe  = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s+`)
	quoteRe    = regexp.MustCompile(`(?m)^\s{0,3}>\s?`)
	bulletRe   = regexp.MustCompile(`(?m)^\s*(?:[-*+]|\d+[.)])\s+`)
	ruleRe     = regexp.MustCompile(`(?m)^\s*(?:-{3,}|\*{3,}|_{3,})\s*$`)
	emphRe     = regexp.MustCompile(`(\*\*|__|\*|_|~~)([^\s*_~](?:[^*_~\n]*[^\s*_~])?)(\*\*|__|\*|_|~~)`)
	tableRow   = regexp.MustCompile(`^\s*\|.*\|\s*$`)
	pathRe     = regexp.MustCompile(`(?:~|\.{1,2})?(?:/[\w.@+-]+){2,}/?`)
	spacesRe   = regexp.MustCompile(`[ \t]+`)
	blankRe    = regexp.MustCompile(`\n{3,}`)
)

// Clean turns a chat message, written in Markdown, into text worth hearing: code blocks and
// tables are named rather than read, links keep their words, a bare URL becomes "a link", and a
// file path becomes its last element. Paragraphs stay apart with a blank line.
func Clean(md string) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	s = fenceRe.ReplaceAllString(s, "(code in the chat)")
	s = dropTables(s)
	s = imageRe.ReplaceAllString(s, "$1")
	s = linkRe.ReplaceAllString(s, "$1")
	s = urlRe.ReplaceAllString(s, "a link")
	s = inlineCode.ReplaceAllString(s, "$1")
	s = pathRe.ReplaceAllStringFunc(s, func(p string) string { return filepath.Base(strings.TrimSuffix(p, "/")) })
	s = ruleRe.ReplaceAllString(s, "")
	s = headingRe.ReplaceAllString(s, "")
	s = quoteRe.ReplaceAllString(s, "")
	s = bulletRe.ReplaceAllString(s, "")
	for i := 0; i < 3; i++ { // nested emphasis such as ***word***
		s = emphRe.ReplaceAllString(s, "$2")
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spacesRe.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	s = blankRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// dropTables replaces each run of Markdown table rows with one mention of a table.
func dropTables(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	inTable := false
	for _, l := range lines {
		if tableRow.MatchString(l) {
			if !inTable {
				out = append(out, "(a table in the chat)")
				inTable = true
			}
			continue
		}
		inTable = false
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// maxChunk is the longest piece spoken as one synthesis request. Shorter pieces start sooner.
const maxChunk = 400

// Split cuts text into sentence-sized pieces, each at most maxChunk characters, in order. A
// sentence keeps its terminator, a decimal such as 3.5 is not a sentence end, and a sentence
// longer than maxChunk is cut at a word boundary, never inside a word. Paragraph breaks always
// end a piece. Short sentences are joined until a piece would pass maxChunk.
func Split(text string) []string {
	var pieces []string
	for _, para := range strings.Split(text, "\n\n") {
		para = strings.Join(strings.Fields(para), " ")
		if para == "" {
			continue
		}
		cur := ""
		for _, sent := range sentences(para) {
			for _, part := range hardSplit(sent, maxChunk) {
				switch {
				case cur == "":
					cur = part
				case len(cur)+1+len(part) <= maxChunk:
					cur += " " + part
				default:
					pieces = append(pieces, cur)
					cur = part
				}
			}
		}
		if cur != "" {
			pieces = append(pieces, cur)
		}
	}
	return pieces
}

// sentences splits one paragraph after ., ! or ? (with closing quotes or brackets) when a space
// follows, unless the dot sits between digits.
func sentences(p string) []string {
	var out []string
	r := []rune(p)
	start := 0
	for i := 0; i < len(r); i++ {
		if r[i] != '.' && r[i] != '!' && r[i] != '?' {
			continue
		}
		if r[i] == '.' && i > 0 && i+1 < len(r) && unicode.IsDigit(r[i-1]) && unicode.IsDigit(r[i+1]) {
			continue
		}
		j := i + 1
		for j < len(r) && strings.ContainsRune(`"')]”’`, r[j]) {
			j++
		}
		if j < len(r) && r[j] != ' ' {
			continue
		}
		if s := strings.TrimSpace(string(r[start:j])); s != "" {
			out = append(out, s)
		}
		start = j
		i = j - 1
	}
	if s := strings.TrimSpace(string(r[start:])); s != "" {
		out = append(out, s)
	}
	return out
}

// hardSplit cuts s into pieces of at most n bytes at spaces. A single word longer than n stays
// whole.
func hardSplit(s string, n int) []string {
	if len(s) <= n {
		return []string{s}
	}
	var out []string
	cur := ""
	for _, w := range strings.Fields(s) {
		switch {
		case cur == "":
			cur = w
		case len(cur)+1+len(w) <= n:
			cur += " " + w
		default:
			out = append(out, cur)
			cur = w
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
