package share_test

import (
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
		{"any run of spaces", []string{"Bravo  Two"}, nil, "bravo two, Bravo\n\t Two, BravoTwo", X + ", " + X + ", BravoTwo"},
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
