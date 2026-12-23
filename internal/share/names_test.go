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

// An invisible character inside a name leaves it looking the same on a screen.
func TestInvisibleCharactersDoNotHideAName(t *testing.T) {
	const X = hiddenWord
	st, s, _ := open(t)
	create(t, st, "Alpha Two")
	for _, n := range []string{"Bravo Quokka9", "Órbita", "Alpha", "Del\u200bta", "👩\u200d💻 Lab", "\u200b\u2060", "\u00ad", "\u00ad \u00ad", "Café Lab", "май", "Net\u00adwork", "\u00ad Foo", "Lab 1"} {
		if err := s.SetHidden(create(t, st, n).ID, true); err != nil {
			t.Fatal(err)
		}
	}
	f := redactor(t, s)
	for _, inv := range []string{
		"\u200b", "\u200c", "\u200d", "\u200e", "\u202e", "\u2060", "\u2064", "\u2066", "\ufeff", "\u00ad", "\u061c", "\u180e",
		"\u034f", "\u115f", "\u3164", "\uffa0", "\ufe0e", "\ufe0f", "\U000E0041", "\U000E0100", "\x00", "\x1b", "\u200b\u2060\ufeff",
	} {
		for in, want := range map[string]string{
			"see Bra" + inv + "vo Quokka9 now":       "see " + X + " now",
			"Bravo" + inv + "Quokka9":                X,
			"Bravo " + inv + " Quokka9":              X,
			"Bravo-" + inv + "quokka9.txt":           X + ".txt",
			"B" + inv + "ravo Quokka" + inv + "9":    X,
			inv + "Bravo Quokka9" + inv:              inv + X + inv,
			"O" + inv + "\u0301rbita":                X,
			"Del" + inv + "ta and Delta":             X + " and " + X,
			"Al" + inv + "pha Two stays, Alpha goes": "Al" + inv + "pha Two stays, " + X + " goes",
		} {
			if got := f(in); got != want {
				t.Errorf("%+q: got %+q, want %+q", in, got, want)
			}
		}
	}
	for in, want := range map[string]string{
		"Cafe\u200b\u0301-Lab, Bravo Quokka9\ufe0f": X + ", " + X + "\ufe0f",
		"ма\u200bи\u200b\u0306":                     X,
		"net\u00adwork, Net Work":                   X + ", " + X,
		"Bravo Quokka9\u200bs":                      X + "\u200bs",
		"foo, Foo":                                  X + ", " + X,
		"👩\u200d💻 lab":                              X,
		"👨\u200d👩\u200d👧 Bravo Quokka9 ❤\ufe0f\u200d🔥": "👨\u200d👩\u200d👧 " + X + " ❤\ufe0f\u200d🔥",
	} {
		if got := f(in); got != want {
			t.Errorf("%+q: got %+q, want %+q", in, got, want)
		}
	}
	for _, in := range []string{
		"", "\u200b", "\u00ad", "👨\u200d👩\u200d👧 ❤\ufe0f 🏴\U000E0067\U000E0062\U000E007F", "O\u0301 co\u00adope\u00adration", "Bra\u200bvos Quokka9",
		"Bravo Quok\nka9", "Lab 1\ufe0f\u20e3", "a b  c", "xBra\u200bvo Quokka9", "Bra\u200bvo", "می\u200cخواهم",
	} {
		if got := f(in); got != in {
			t.Errorf("%+q was changed to %+q", in, got)
		}
	}
}

// With plain names only, it is the text that calls for the second look.
func TestAnInvisibleCharacterInTheTextAlone(t *testing.T) {
	st, s, _ := open(t)
	for _, n := range []string{"Bravo Quokka9", "Alpha", "Alpha Two"} {
		if err := s.SetHidden(create(t, st, n).ID, true); err != nil {
			t.Fatal(err)
		}
	}
	old := create(t, st, "Bravo Quokka9 Plan")
	old.Archived = true
	if err := st.Workspaces.Update(&old); err != nil {
		t.Fatal(err)
	}
	f := redactor(t, s)
	for in, want := range map[string]string{
		"Bra\u200bvo Quokka9":      hiddenWord,
		"Bra\u200bvo Quokka9 Plan": hiddenWord + " Plan",   // an archived name protects nothing
		"Alpha Two\u200bs":         hiddenWord + "\u200bs", // the longer match of the two looks wins
		"🏴 Al\u200bpha":            "🏴 " + hiddenWord,      // the flag has ended
		"Alpha\u200b Two":          hiddenWord,
		"Al\U000E0067pha 🏴 \U000E0067Alpha 🏴\U000E0020x\U000E0067Alpha": hiddenWord + " 🏴 \U000E0067" + hiddenWord + " 🏴\U000E0020x\U000E0067" + hiddenWord,
	} {
		if got := f(in); got != want {
			t.Errorf("%+q: got %+q, want %+q", in, got, want)
		}
	}
}

// A name that is written as it is kept is replaced whatever a shared name looks like without its
// invisible characters.
func TestFlagsAreDifferentNames(t *testing.T) {
	const england, scotland = "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F Ops", "🏴\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F Ops"
	st, s, _ := open(t)
	if err := s.SetHidden(create(t, st, england).ID, true); err != nil {
		t.Fatal(err)
	}
	if got := redactor(t, s)("in " + scotland + " now"); got != "in "+scotland+" now" {
		t.Errorf("another flag was changed: %+q", got)
	}
	create(t, st, scotland)
	if got := redactor(t, s)(england + ", " + scotland + ", O\u200bps"); got != hiddenWord+", "+scotland+", O\u200bps" {
		t.Errorf("got %+q", got)
	}
	// Two names only an invisible character tells apart.
	if err := s.SetHidden(create(t, st, "👩\u200d💻").ID, true); err != nil {
		t.Fatal(err)
	}
	create(t, st, "👩💻")
	if got := redactor(t, s)("👩\u200d💻 👩💻"); got != hiddenWord+" 👩💻" {
		t.Errorf("got %+q", got)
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
