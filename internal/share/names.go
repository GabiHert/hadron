package share

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// HiddenWord takes the place of a hidden workspace's name.
const HiddenWord = "um workspace oculto"

// Redactor returns a function that replaces the names of hidden workspaces, archived ones too, with
// HiddenWord. It holds the names as they are now, so take a new one for each send. When the names
// cannot be read there is no function, and the caller must send nothing.
//
// A name matches as whole words, in any case, with any run of white space between its words. A match
// that lies wholly inside the name of a shared workspace is kept, which includes a name a shared
// workspace also has. Nicknames and old names are not known and not caught.
func (s *Service) Redactor() (func(string) string, error) {
	all, err := s.Store.Workspaces.List(true)
	if err != nil {
		return nil, err
	}
	ids, err := s.Store.Workspaces.HiddenIDs()
	if err != nil {
		return nil, err
	}
	var hidden, shared [][][]rune
	for _, w := range all {
		var words [][]rune
		for _, f := range strings.Fields(norm.NFC.String(w.Name)) {
			words = append(words, []rune(f))
		}
		switch {
		case len(words) == 0:
		case ids[w.ID]:
			hidden = append(hidden, words)
		case !w.Archived:
			shared = append(shared, words)
		}
	}
	return func(text string) string { return replace(text, hidden, shared) }, nil
}

// replace returns text as it came when nothing matches.
func replace(text string, hidden, shared [][][]rune) string {
	if len(hidden) == 0 {
		return text
	}
	r := []rune(norm.NFC.String(text))
	// keep[i] is the furthest end of a shared name that covers position i.
	keep := make([]int, len(r))
	for i := range r {
		for _, name := range shared {
			if end, ok := match(r, i, name); ok {
				for j := i; j < end; j++ {
					keep[j] = max(keep[j], end)
				}
			}
		}
	}
	// until[i] is where the longest hidden match that starts at i ends. Every start is tried, so
	// names that overlap are all covered, whichever is longer.
	until := make([]int, len(r))
	found := false
	for i := range r {
		for _, name := range hidden {
			if end, ok := match(r, i, name); ok && end > keep[i] {
				until[i], found = max(until[i], end), true
			}
		}
	}
	if !found {
		return text
	}
	var out strings.Builder
	for i := 0; i < len(r); {
		if until[i] == 0 {
			out.WriteRune(r[i])
			i++
			continue
		}
		end := until[i]
		for j := i + 1; j < end; j++ {
			end = max(end, until[j])
		}
		out.WriteString(HiddenWord)
		i = end
	}
	return out.String()
}

// match says whether the words stand at r[i] as whole words, and where they end.
func match(r []rune, i int, words [][]rune) (int, bool) {
	if isWord(words[0][0]) && i > 0 && isWord(r[i-1]) {
		return 0, false
	}
	j := i
	for k, word := range words {
		if k > 0 {
			start := j
			for j < len(r) && unicode.IsSpace(r[j]) {
				j++
			}
			if j == start {
				return 0, false
			}
		}
		for _, c := range word {
			if j >= len(r) || !sameLetter(r[j], c) {
				return 0, false
			}
			j++
		}
	}
	last := words[len(words)-1]
	if isWord(last[len(last)-1]) && j < len(r) && isWord(r[j]) {
		return 0, false
	}
	return j, true
}

// isWord says whether c is part of a word: a letter, a digit or an accent.
func isWord(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsMark(c) }

// sameLetter compares two characters without regard to case.
func sameLetter(a, b rune) bool {
	if a == b {
		return true
	}
	for c := unicode.SimpleFold(a); c != a; c = unicode.SimpleFold(c) {
		if c == b {
			return true
		}
	}
	return false
}
