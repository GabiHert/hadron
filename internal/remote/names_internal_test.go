package remote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOutgoingNamesAndParams(t *testing.T) {
	hide := func(s string) string { return strings.ReplaceAll(s, "Charlie", "um workspace oculto") }
	raw := json.RawMessage(`{"b": 1.50, "a":"x"}`)
	if got := hideParams(raw, hide); string(got) != string(raw) {
		t.Fatalf("untouched params changed: %s", got)
	}
	if got := hideParams(json.RawMessage(`{"Charlie":1,"um workspace oculto":2,"n":12345678901234567890}`), hide); string(got) !=
		`{"n":12345678901234567890,"um workspace oculto":2,"um workspace oculto 2":1}` {
		t.Fatalf("params = %s", got)
	}
	if got := hideParams(json.RawMessage(`not json Charlie`), hide); string(got) != `{}` {
		t.Fatalf("params = %s", got)
	}
	if got := outgoingName("report.txt", hide); got != "report.txt" {
		t.Fatalf("name = %q", got)
	}
	got := outgoingName("Charlie "+strings.Repeat("a", 116)+".pdf", hide)
	if len([]rune(got)) != 120 || !strings.HasSuffix(got, ".pdf") || strings.Contains(got, "Charlie") {
		t.Fatalf("name = %q", got)
	}
}
