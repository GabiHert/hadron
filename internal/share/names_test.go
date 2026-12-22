package share_test

import (
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/share"
)

const hiddenWord = "um workspace oculto"

func redactor(t *testing.T, s *share.Service) func(string) string {
	t.Helper()
	f, err := s.Redactor()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestHiddenNamesAreReplaced(t *testing.T) {
	const X = hiddenWord
	cases := []struct {
		name           string
		hidden, shared []string
		in, want       string
	}{
		{"whole words, any case", []string{"Bravo"}, nil, "BRAVO, bravo. Bravos abravo bravo2 2bravo", X + ", " + X + ". Bravos abravo bravo2 2bravo"},
		{"punctuation around", []string{"Bravo"}, nil, "(Bravo) bravo_x x-bravo/bravo's", "(" + X + ") " + X + "_x x-" + X + "/" + X + "'s"},
		{"accents", []string{"Órbita"}, nil, "ÓRBITA órbita Órbitaé eÓrbita", X + " " + X + " Órbitaé eÓrbita"},
		{"decomposed accents", []string{"Órbita"}, nil, "see O\u0301rbita now", "see " + X + " now"},
		{"digits", []string{"2026"}, nil, "in 2026, not 12026", "in " + X + ", not 12026"},
		{"punctuation at the ends", []string{"(Bravo)", "C++", ".net"}, nil, "a (bravo) b C++ c .NET d", "a " + X + " b " + X + " c " + X + " d"},
		{"any run of spaces", []string{"Bravo  Two"}, nil, "bravo two, Bravo\n\t Two, BravoTwo", X + ", " + X + ", " + X},
		{"written as file, folder and branch names", []string{"Bravo Quokka9"}, nil, "bravo-quokka9_notes.txt Bravo_Quokka9 BravoQuokka9 bravo.quokka9 x_Bravo_Quokka9_y bravo -_. quokka9", X + "_notes.txt " + X + " " + X + " " + X + " x_" + X + "_y " + X},
		{"unicode hyphens", []string{"Bravo Quokka9"}, nil, "bravo\u2010quokka9 bravo\u2011quokka9 bravo\u2013quokka9 bravo\u2014quokka9 bravo\u2212quokka9 bravo\u00adquokka9", strings.Repeat(X+" ", 5) + X},
		{"a name written with separators", []string{"bravo-quokka9"}, nil, "Bravo Quokka9, BRAVOQUOKKA9, bravo_quokka9", X + ", " + X + ", " + X},
		{"urls and paths", []string{"Bravo Quokka9"}, nil, "https://x.test/org/bravo-quokka9/pull/3?b=Bravo_Quokka9 and /Users/me/BravoQuokka9/a.go", "https://x.test/org/" + X + "/pull/3?b=" + X + " and /Users/me/" + X + "/a.go"},
		{"near misses", []string{"Bravo Quokka9", "Alpha"}, nil, "Bravo Quokka9s, xBravoQuokka9, Bravo Quokka, Bravo and Quokka9, bravo/quokka9, Alphabet, Alpha2", "Bravo Quokka9s, xBravoQuokka9, Bravo Quokka, Bravo and Quokka9, bravo/quokka9, Alphabet, Alpha2"},
		{"punctuation at the edge stays required", []string{".net"}, nil, "the net is .NET", "the net is " + X},
		{"without accents", []string{"Órbita Azul"}, nil, "orbita-azul ORBITAAZUL", X + " " + X},
		{"with accents", []string{"Orbita"}, nil, "Órbita", X},
		{"a shared name written another way is kept", []string{"bravo-quokka9"}, []string{"Bravo Quokka9"}, "BravoQuokka9 and bravo_quokka9", "BravoQuokka9 and bravo_quokka9"},
		{"longest first", []string{"Alpha", "Alpha Two"}, nil, "Alpha Two and Alpha", X + " and " + X},
		{"overlapping names go together", []string{"Alpha Two", "Two Bravo"}, nil, "Alpha Two Bravo.", X + "."},
		{"never a pattern", []string{"a.c", "x*", "[y]"}, nil, "abc a.c xx x* y [y]", "abc " + X + " xx " + X + " y " + X},
		{"a shared name is kept", []string{"Bravo"}, []string{"BRAVO"}, "Bravo is fine", "Bravo is fine"},
		{"inside a shared name", []string{"Alpha"}, []string{"Alpha Two"}, "alpha two, then Alpha", "alpha two, then " + X},
		{"past the end of a shared name", []string{"Two Bravo"}, []string{"Alpha Two"}, "Alpha Two Bravo", "Alpha " + X},
		{"blank names", []string{"   ", ""}, nil, "nothing here", "nothing here"},
		{"untouched text keeps its form", []string{"Bravo"}, nil, "O\u0301 stays", "O\u0301 stays"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st, s, _ := open(t)
			for _, n := range c.shared {
				create(t, st, n)
			}
			for _, n := range c.hidden {
				if err := s.SetHidden(create(t, st, n).ID, true); err != nil {
					t.Fatal(err)
				}
			}
			if got := redactor(t, s)(c.in); got != c.want {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestAnArchivedHiddenNameIsStillHidden(t *testing.T) {
	st, s, _ := open(t)
	w := create(t, st, "Bravo")
	if err := s.SetHidden(w.ID, true); err != nil {
		t.Fatal(err)
	}
	w.Archived = true
	if err := st.Workspaces.Update(&w); err != nil {
		t.Fatal(err)
	}
	if got := redactor(t, s)("Bravo"); got != hiddenWord {
		t.Fatalf("got %q", got)
	}
}

func TestNoRedactorWhenTheNamesCannotBeRead(t *testing.T) {
	st, s, _ := open(t)
	st.Close()
	if f, err := s.Redactor(); err == nil || f != nil {
		t.Fatalf("Redactor = %v, %v", f != nil, err)
	}
}
