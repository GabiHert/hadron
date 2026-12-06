package sessions

import "testing"

func TestCodexInputPromptExcludesNumberedStartupChoices(t *testing.T) {
	for screen, want := range map[string]bool{
		"OpenAI Codex\n› Ask Codex to do anything": true,
		"› ": true,
		"Update available\n› 1. Update now\n  2. Skip": false,
		"Allow tool?\n› 1. Allow\n  2. Cancel":         false,
	} {
		if got := sessionShowsInput("codex", screen); got != want {
			t.Errorf("sessionShowsInput(codex, %q) = %v, want %v", screen, got, want)
		}
	}
}
