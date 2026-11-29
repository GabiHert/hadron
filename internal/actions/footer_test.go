package actions

import (
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/prompts"
)

// Where a session should answer is said once, in its prompt, and fades after a compaction. Every
// message Hadron types into a card's session ends with a one-line reminder: the reply footer.

var sessionFooter = prompts.Default(prompts.KindFooterSession)

func TestEveryMessageTypedIntoACardSessionEndsWithTheReplyFooter(t *testing.T) {
	if sessionFooter != "(Hadron: reply with card_report, ask with question_ask; the user reads the card chat, not this terminal.)" {
		t.Fatalf("default session footer = %q", sessionFooter)
	}
	h := newSessionHarness(t, false)
	w := h.workspace("Acme")
	var card domain.Card
	h.do("card_create", m{"workspace_id": w.ID, "nick": "billing-fix", "key": "ACME-508"}, &card)
	waitUntil(t, "claude to start", func() bool { return h.file(".started") != "" })

	// A relayed message (session_send).
	h.do("session_send", m{"card": "billing-fix", "text": "check rounding"}, nil)
	waitUntil(t, "the message", func() bool { return strings.Contains(h.file(".in"), "check rounding\n"+sessionFooter+"\n") })

	// An answer to its question.
	session := Actor{Kind: KindSession, Name: card.Nick, WorkspaceID: w.ID, CardID: card.ID}
	var q domain.Question
	if err := h.as(session, "question_ask", deliveryQuestion, &q); err != nil {
		t.Fatal(err)
	}
	h.do("question_answer", m{"question_id": q.ID, "selections": []string{"Nearest"}}, nil)
	waitUntil(t, "the answer", func() bool { return strings.Contains(h.file(".in"), "[· answer] Q-01: Nearest\n"+sessionFooter+"\n") })

	// A text that already carries it is not doubled.
	h.do("session_send", m{"card": "billing-fix", "text": "again\n" + sessionFooter}, nil)
	waitUntil(t, "the second message", func() bool { return strings.Contains(h.file(".in"), "again\n") })

	// Raw keys, text without Enter and slash commands go as they are.
	h.do("session_send", m{"card": "billing-fix", "text": "draft", "enter": false}, nil)
	h.do("session_keys", m{"card": "billing-fix", "keys": []string{"Enter"}}, nil)
	h.do("session_send", m{"card": "billing-fix", "text": "/compact"}, nil)
	waitUntil(t, "the command", func() bool { return strings.Contains(h.file(".in"), "/compact\n") })

	in := h.file(".in")
	if n := strings.Count(in, sessionFooter); n != 3 {
		t.Fatalf("the session got %d footers, want 3 (message, answer, the one already there):\n%s", n, in)
	}
	if !strings.Contains(in, "draft\n/compact\n") {
		t.Fatalf("keys, a draft or a command got a footer:\n%s", in)
	}
}

func TestTheReplyFooterIsEditableInPromptsAndBlankTurnsItOff(t *testing.T) {
	h := newSessionHarness(t, false)
	w := h.workspace("Acme")
	h.do("card_create", m{"workspace_id": w.ID, "nick": "billing-fix"}, nil)
	waitUntil(t, "claude to start", func() bool { return h.file(".started") != "" })

	var p PromptOut
	h.do("prompt_get", m{"workspace_id": w.ID, "kind": prompts.KindFooterSession}, &p)
	if p.Default != sessionFooter {
		t.Fatalf("prompt_get default = %q", p.Default)
	}
	// Edited across two lines: it is still typed as one.
	h.do("prompt_set", m{"workspace_id": w.ID, "kind": prompts.KindFooterSession, "template": "(Hadron: answer with card_report;\nthe user reads the card chat.)"}, nil)
	h.do("session_send", m{"card": "billing-fix", "text": "one"}, nil)
	waitUntil(t, "the edited footer", func() bool {
		return strings.Contains(h.file(".in"), "one\n(Hadron: answer with card_report; the user reads the card chat.)\n")
	})

	h.do("prompt_set", m{"workspace_id": w.ID, "kind": prompts.KindFooterSession, "template": " "}, nil)
	h.do("session_send", m{"card": "billing-fix", "text": "two"}, nil)
	h.do("session_send", m{"card": "billing-fix", "text": "three"}, nil)
	waitUntil(t, "the last message", func() bool { return strings.Contains(h.file(".in"), "three\n") })
	if !strings.Contains(h.file(".in"), "two\nthree\n") {
		t.Fatalf("an empty footer template still added a line:\n%s", h.file(".in"))
	}
}
