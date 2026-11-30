package sessions

import (
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
)

func TestIdleAfterFollowsThePriority(t *testing.T) {
	card := func(p string) domain.Card { return domain.Card{Priority: p} }
	for _, c := range []struct {
		priority string
		after    time.Duration
		want     time.Duration
	}{
		{domain.PriorityHigh, 30 * time.Minute, 0},
		{domain.PriorityNormal, 30 * time.Minute, 30 * time.Minute},
		{"", 30 * time.Minute, 30 * time.Minute},
		{domain.PriorityLow, 30 * time.Minute, LowIdle},
		{domain.PriorityLow, 5 * time.Minute, 5 * time.Minute}, // a shorter setting wins
	} {
		if got := idleAfter(card(c.priority), c.after); got != c.want {
			t.Errorf("idleAfter(%q, %s) = %s, want %s", c.priority, c.after, got, c.want)
		}
	}
}

func TestSortForGuardPutsLowFirstThenParkedThenLargest(t *testing.T) {
	s := func(nick, priority string, mb uint64, idle time.Duration, parked bool) Sleeper {
		col := "active"
		if parked {
			col = "done"
		}
		return Sleeper{Card: domain.Card{Meta: domain.Meta{ID: nick}, Nick: nick, Priority: priority, ColumnID: col}, Footprint: mb << 20, Idle: idle}
	}
	all := []Sleeper{
		s("high-big", domain.PriorityHigh, 9000, time.Hour, true),
		s("normal-small", domain.PriorityNormal, 100, 3*time.Hour, false),
		s("normal-big", domain.PriorityNormal, 900, time.Hour, false),
		s("normal-parked", domain.PriorityNormal, 50, time.Minute, true),
		s("low-tiny", domain.PriorityLow, 10, time.Minute, false),
		s("same-a", domain.PriorityNormal, 100, 4*time.Hour, false),
	}
	SortForGuard(all, func(c domain.Card) bool { return c.ColumnID == "done" })
	var got []string
	for _, x := range all {
		got = append(got, x.Card.Nick)
	}
	want := "low-tiny,normal-parked,normal-big,same-a,normal-small,high-big"
	if strings.Join(got, ",") != want {
		t.Fatalf("order = %s, want %s", strings.Join(got, ","), want)
	}
}

func TestHumanBytes(t *testing.T) {
	for b, want := range map[uint64]string{410 << 20: "410 MB", 2355 << 20: "2.3 GB", 0: "0 MB"} {
		if got := HumanBytes(b); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", b, got, want)
		}
	}
}
