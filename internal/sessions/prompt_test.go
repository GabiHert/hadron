package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The screens in testdata/prompts are Claude Code at its empty prompt. fresh.txt was captured from
// Claude Code 2.1.331 through Hadron's own screen read (paths made up); resumed_agents.txt is the
// layout of a session restored after a Hadron restart: blank lines above the box and a footer
// naming background agents. Claude draws the empty prompt as "❯" and a no-break space (U+00A0).
func prompt(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "prompts", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClaudesEmptyPromptWithANoBreakSpaceIsThePrompt(t *testing.T) {
	for _, name := range []string{"fresh.txt", "resumed_agents.txt"} {
		s := prompt(t, name)
		if !strings.Contains(s, "❯ ") {
			t.Fatalf("%s: the capture lost its no-break space", name)
		}
		if ParseMenu(s, 120) != nil {
			t.Fatalf("%s: the prompt was read as a menu", name)
		}
		if !ScreenShowsInput(s) {
			t.Fatalf("%s: Claude's prompt was not recognised, so the session could not sleep or wake", name)
		}
	}
}

func TestTextTypedAtTheNoBreakPromptIsSeenInTheBox(t *testing.T) {
	s := strings.Replace(prompt(t, "fresh.txt"), "❯ ", "❯ "+RestoreNudge, 1)
	if !pendingInBox(s, nudgeProbe(RestoreNudge)) {
		t.Fatal("the restore nudge waiting in the box was not seen, so it would be typed again")
	}
	if !ScreenShowsInput(s) {
		t.Fatal("a prompt holding text is still the prompt")
	}
}

func TestMenusDrawnWithNoBreakSpacesStillParse(t *testing.T) {
	for _, name := range []string{"mcp.txt", "permission.txt", "ask.txt"} {
		plain := fixture(t, name)
		nb := strings.ReplaceAll(plain, "❯ ", "❯ ")
		a, b := ParseMenu(plain, 0), ParseMenu(nb, 0)
		if a == nil || b == nil {
			t.Fatalf("%s: menu = %v / %v", name, a, b)
		}
		if a.Sig != b.Sig || labels(a) != labels(b) {
			t.Fatalf("%s: a no-break space changed the menu: %q vs %q", name, labels(a), labels(b))
		}
		if ScreenShowsInput(nb) {
			t.Fatalf("%s: a menu was read as the prompt", name)
		}
	}
}
