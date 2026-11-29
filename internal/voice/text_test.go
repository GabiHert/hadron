package voice

import (
	"reflect"
	"strings"
	"testing"
)

func TestCleanMarkdown(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "billing-fix is done.", "billing-fix is done."},
		{"heading and emphasis", "## Result\n\nThe **build** is *green*.", "Result\n\nThe build is green."},
		{"code fence", "Run this:\n```bash\nmake test\n```\nThen merge.", "Run this:\n(code in the chat)\nThen merge."},
		{"unclosed fence", "Look:\n```go\nfunc x() {}", "Look:\n(code in the chat)"},
		{"inline code", "Call `voice_speak` now.", "Call voice_speak now."},
		{"link keeps words", "See [the PR](https://example.com/pr/1).", "See the PR."},
		{"bare url", "Open https://example.com/x?y=1 please.", "Open a link please."},
		{"path", "Edited ~/work/acme/internal/voice/text.go today.", "Edited text.go today."},
		{"bullets", "- one\n- two\n1. three", "one\ntwo\nthree"},
		{"table", "Numbers:\n| a | b |\n|---|---|\n| 1 | 2 |\nDone.", "Numbers:\n(a table in the chat)\nDone."},
		{"quote", "> quoted line", "quoted line"},
		{"snake case survives", "the card_report tool", "the card_report tool"},
		{"blank lines collapse", "a\n\n\n\nb", "a\n\nb"},
	}
	for _, c := range cases {
		if got := Clean(c.in); got != c.want {
			t.Errorf("%s: Clean(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestSplitSentences(t *testing.T) {
	got := Split("It costs 3.5 GB. Is that fine? Yes! \"Quoted.\" Next.")
	want := []string{"It costs 3.5 GB. Is that fine? Yes! \"Quoted.\" Next."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("short sentences should join into one piece: %q", got)
	}
	if s := sentences("It costs 3.5 GB. Is that fine? Yes!"); !reflect.DeepEqual(s, []string{"It costs 3.5 GB.", "Is that fine?", "Yes!"}) {
		t.Fatalf("sentences = %q", s)
	}
	if s := sentences("Version v0.2.47 is out. Done"); !reflect.DeepEqual(s, []string{"Version v0.2.47 is out.", "Done"}) {
		t.Fatalf("a dotted version is not a sentence end: %q", s)
	}
}

func TestSplitParagraphsAndLength(t *testing.T) {
	got := Split("First paragraph.\n\nSecond one.")
	if !reflect.DeepEqual(got, []string{"First paragraph.", "Second one."}) {
		t.Fatalf("paragraphs should be separate pieces: %q", got)
	}
	long := strings.Repeat("word ", 300) + "end."
	pieces := Split(long)
	if len(pieces) < 3 {
		t.Fatalf("a long sentence should be cut, got %d pieces", len(pieces))
	}
	var rebuilt []string
	for _, p := range pieces {
		if len(p) > maxChunk {
			t.Fatalf("piece longer than %d: %d", maxChunk, len(p))
		}
		rebuilt = append(rebuilt, p)
	}
	if strings.Join(rebuilt, " ") != strings.TrimSpace(long) {
		t.Fatal("cutting lost or broke words")
	}
	many := strings.Repeat("A short sentence here. ", 60)
	for _, p := range Split(many) {
		if len(p) > maxChunk {
			t.Fatalf("joined piece longer than %d", maxChunk)
		}
	}
	if Split("   \n\n  ") != nil {
		t.Fatal("blank text has no pieces")
	}
}

func TestParseSayVoices(t *testing.T) {
	out := "Albert              en_US    # Hello! My name is Albert.\nBad News            en_US    # Hello!\nLuciana             pt_BR    # Olá!\n\n"
	if got := parseSayVoices(out); !reflect.DeepEqual(got, []string{"Albert", "Bad News", "Luciana"}) {
		t.Fatalf("voices = %q", got)
	}
}
