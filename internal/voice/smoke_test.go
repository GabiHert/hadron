package voice

import (
	"os"
	"testing"
	"time"
)

// TestSmokeRealEngines speaks one line with each real engine through afplay. It runs only with
// HADRON_VOICE_SMOKE=1 (make voice-smoke), because it makes sound. HADRON_VOICE_KOKORO sets the
// Kokoro server; without it Kokoro is skipped.
func TestSmokeRealEngines(t *testing.T) {
	if os.Getenv("HADRON_VOICE_SMOKE") != "1" {
		t.Skip("set HADRON_VOICE_SMOKE=1 to hear the real engines")
	}
	engines := []Engine{SayEngine{}}
	if u := os.Getenv("HADRON_VOICE_KOKORO"); u != "" {
		engines = append([]Engine{KokoroEngine{BaseURL: u}}, engines...)
	}
	for _, e := range engines {
		t.Run(e.Name(), func(t *testing.T) {
			s, stop := start(t, Config{Engines: []Engine{e}, Player: &AfplayPlayer{}, Volume: func() float64 { return 0.6 }})
			defer stop()
			begin := time.Now()
			if _, _, err := s.Enqueue(Item{Text: "Hadron voice check, using " + e.Name() + ". Second sentence, to test the pipeline.", Source: "speak"}); err != nil {
				t.Fatal(err)
			}
			waitForLong(t, func() bool { return len(s.History(0)) == 1 })
			h := s.History(0)[0]
			if h.Outcome != "spoken" {
				t.Fatalf("%s: %s %s", e.Name(), h.Outcome, h.Error)
			}
			t.Logf("%s spoke in %v", e.Name(), time.Since(begin).Round(time.Millisecond))
		})
	}
}

func waitForLong(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
