package sessions

import "testing"

const foot = "(Hadron: reply with card_report, ask with question_ask; the user reads the card chat, not this terminal.)"

func TestTheFooterGoesOnItsOwnLineOnce(t *testing.T) {
	got := AddFooter("check rounding", foot)
	if got != "check rounding\n"+foot {
		t.Fatalf("got %q", got)
	}
	if again := AddFooter(got, foot); again != got {
		t.Fatalf("the footer was doubled: %q", again)
	}
	// Trailing blank lines are not kept before the footer.
	if got := AddFooter("a\nb\n\n", foot); got != "a\nb\n"+foot {
		t.Fatalf("got %q", got)
	}
	// A text that already ends with any Hadron footer (an edited one too) gets none.
	if got := AddFooter("hi\n(Hadron: an older wording)", foot); got != "hi\n(Hadron: an older wording)" {
		t.Fatalf("got %q", got)
	}
}

func TestNoFooterOnCommandsEmptyTextOrAnEmptyTemplate(t *testing.T) {
	for _, text := range []string{"/compact", "  /model sonnet", "", "   "} {
		if got := AddFooter(text, foot); got != text {
			t.Fatalf("%q got a footer: %q", text, got)
		}
	}
	if got := AddFooter("hi", "  "); got != "hi" {
		t.Fatalf("an empty footer template still added a line: %q", got)
	}
}

func TestThePlannerFooterNamesTheChannelTheLineCameFrom(t *testing.T) {
	for line, want := range map[string]string{
		"[ACME-508 billing-fix] check rounding":             "card:ACME-508",
		"[billing-fix] no key":                              "card:billing-fix",
		"[ACME-508 billing-fix · report] done: all green":   "card:ACME-508",
		"[ACME-508 billing-fix · answer] Q-03: Approve":     "card:ACME-508",
		"[planner] status?":                                 "planner",
		"[Hadron] Asleep: billing-fix":                      "planner",
		"[rule · Done moves] [ACME-549 invoice-sync] moved": "card:ACME-549",
		"[rule · nightly] check the board":                  "planner",
		"no tag at all":                                     "planner",
	} {
		if got := PlannerReplyChannel(line); got != want {
			t.Fatalf("%q: channel %q, want %q", line, got, want)
		}
	}
}
