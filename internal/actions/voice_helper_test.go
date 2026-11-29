package actions

import (
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/domain"
)

// The voice helper reads the board and questions, and is refused everything that answers,
// approves, sends or changes: those go through the planner.
func TestTheVoiceHelperCanOnlyRead(t *testing.T) {
	h := newQHarness(t)
	q := h.ask(decision)
	voice := Actor{Kind: KindVoice, WorkspaceID: h.ws.ID}

	var qs []domain.Question
	if err := h.as(voice, "question_list", m{"status": "open"}, &qs); err != nil || len(qs) != 1 {
		t.Fatalf("question_list as the voice helper: %v %+v", err, qs)
	}
	var cards []domain.Card
	if err := h.as(voice, "card_list", m{"workspace_id": h.ws.ID}, &cards); err != nil || len(cards) == 0 {
		t.Fatalf("card_list as the voice helper: %v %+v", err, cards)
	}

	for name, args := range map[string]m{
		"question_answer": {"question_id": q.ID, "choices": []string{"Nearest"}},
		"gate_clear":      {"card_id": h.card.ID},
		"chat_send":       {"workspace_id": h.ws.ID, "channel": "planner", "text": "yes"},
		"card_move":       {"card_id": h.card.ID, "column_id": h.done.ID},
		"session_send":    {"card_id": h.card.ID, "text": "approve"},
		"settings_get":    {},
	} {
		err := h.as(voice, name, args, nil)
		if err == nil || !strings.Contains(err.Error(), "only read") {
			t.Errorf("%s as the voice helper: err = %v, want a refusal", name, err)
		}
	}
	var now domain.Question
	h.do("question_get", m{"question_id": q.ID}, &now)
	if now.Status != "open" {
		t.Fatalf("the question was touched: %+v", now)
	}
	for name := range VoiceReadable {
		e, ok := h.reg.actions[name]
		if !ok || e.info.Mutates {
			t.Errorf("%s is in VoiceReadable but missing or mutating", name)
		}
	}
}
