package pty

import "testing"

// The attached terminal answers focus changes and queries by itself; that is not the user typing,
// so it must not keep a session from sleeping.
func TestTerminalRepliesAreNotInput(t *testing.T) {
	s := start(t, sh("sleep 30"))
	if s.InputIdleFor() != -1 {
		t.Fatal("a session that got no input has an input time")
	}
	for _, r := range []string{"\x1b[I", "\x1b[O", "\x1b[O\x1b[I", "\x1b[12;40R", "\x1b[?1;2c", "\x1b[>0;276;0c", "\x1b]11;rgb:1e1e/1e1e/1e1e\x1b\\", "\x1b]10;rgb:ffff/ffff/ffff\x07"} {
		if err := s.Write([]byte(r)); err != nil {
			t.Fatal(err)
		}
		if s.InputIdleFor() != -1 {
			t.Fatalf("the terminal reply %q counted as input", r)
		}
	}
	for _, k := range []string{"a", "\r", "\x1b[A", "\x1b"} {
		if err := s.Write([]byte(k)); err != nil {
			t.Fatal(err)
		}
		if s.InputIdleFor() < 0 {
			t.Fatalf("the key %q did not count as input", k)
		}
	}
}
