package app

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/voice"
)

// The helper's turn carries the board, the chat's last lines and the user's words.
func TestHelperTurnCarriesTheBoardAndTheUsersWords(t *testing.T) {
	a := newTestApp(t)
	out, err := a.Invoke("workspace_create", `{"name":"Acme","root":"`+t.TempDir()+`"}`)
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Workspace domain.Workspace `json:"workspace"`
	}
	_ = json.Unmarshal([]byte(out), &w)
	ws := w.Workspace.ID
	if ws == "" {
		var x domain.Workspace
		_ = json.Unmarshal([]byte(out), &x)
		ws = x.ID
	}
	if _, err := a.Invoke("card_create", `{"workspace_id":"`+ws+`","nick":"billing-fix","start":false}`); err != nil {
		t.Fatal(err)
	}
	turn := helperTurn(a.st, voice.Binding{WorkspaceID: ws}, "what's going on?", nil)
	for _, want := range []string{"workspace Acme", "billing-fix", "The user said: what's going on?"} {
		if !strings.Contains(turn, want) {
			t.Errorf("the turn lacks %q:\n%s", want, turn)
		}
	}
}

// Switched off in the settings, there is no helper and every turn goes to the planner.
func TestNoVoiceHelperWhenSwitchedOff(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HADRON_MCP_PORT", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	_ = ln.Close()
	a := newTestApp(t)
	if err := a.mcp.Start(); err != nil {
		t.Fatal(err)
	}
	on := a.voiceHelper(voice.Binding{WorkspaceID: "w"})
	if on == nil {
		t.Fatal("no helper with the default settings")
	}
	on.Close()
	if _, err := a.Invoke("voice_settings_set", `{"helper":false}`); err != nil {
		t.Fatal(err)
	}
	if h := a.voiceHelper(voice.Binding{WorkspaceID: "w"}); h != nil {
		t.Fatalf("helper = %#v, want none", h)
	}
}

// On a card, the turn names the card's session, gives its ID, and carries what was said to the
// planner before the switch.
func TestHelperTurnOnACardKnowsTheCardAndTheEarlierTurns(t *testing.T) {
	a := newTestApp(t)
	out, err := a.Invoke("workspace_create", `{"name":"Acme","root":"`+t.TempDir()+`"}`)
	if err != nil {
		t.Fatal(err)
	}
	var w domain.Workspace
	_ = json.Unmarshal([]byte(out), &w)
	if w.ID == "" {
		var x struct {
			Workspace domain.Workspace `json:"workspace"`
		}
		_ = json.Unmarshal([]byte(out), &x)
		w = x.Workspace
	}
	out, err = a.Invoke("card_create", `{"workspace_id":"`+w.ID+`","nick":"billing-fix","title":"Fix the invoice totals","start":false}`)
	if err != nil {
		t.Fatal(err)
	}
	var c domain.Card
	_ = json.Unmarshal([]byte(out), &c)
	if c.ID == "" {
		var x struct {
			Card domain.Card `json:"card"`
		}
		_ = json.Unmarshal([]byte(out), &x)
		c = x.Card
	}
	planner := voice.Binding{WorkspaceID: w.ID, Label: "the planner"}
	card := voice.Binding{WorkspaceID: w.ID, CardID: c.ID, Label: "billing-fix"}
	spoken := []voice.SpokenTurn{
		{To: planner, Said: "I want the totals rounded to cents.", Answer: ""},
		{To: planner, Said: "What's blocked?", Answer: "Nothing is blocked."},
		{To: card, Said: "Do it as I said before."},
	}
	turn := helperTurn(a.st, card, "Do it as I said before.", spoken)
	for _, want := range []string{
		"on the card billing-fix's session",
		"card_id " + c.ID,
		"Fix the invoice totals",
		"Earlier in this voice session:",
		"to the planner, the user said: I want the totals rounded to cents.",
		"(you answered: Nothing is blocked.)",
		"The user said: Do it as I said before.",
	} {
		if !strings.Contains(turn, want) {
			t.Errorf("the turn lacks %q:\n%s", want, turn)
		}
	}
	if strings.Count(turn, "Do it as I said before.") != 1 {
		t.Errorf("this turn is listed as an earlier one too:\n%s", turn)
	}
}
