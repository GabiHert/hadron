package app

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote/remotetest"
	"github.com/GabiHert/hadron/internal/testwait"
)

func TestAppRemoteWiring(t *testing.T) {
	mb := remotetest.New()
	t.Cleanup(mb.Close)
	t.Setenv("HADRON_REMOTE_SERVER", mb.URL())
	t.Setenv("HADRON_SECRETS", "file")
	a := newTestApp(t)

	// The status change reaches the window as a changed event with the entity "remote".
	var mu sync.Mutex
	var seen []actions.ChangedEvent
	a.changes = newChangeBatch(5*time.Millisecond, func(ev actions.ChangedEvent) {
		mu.Lock()
		seen = append(seen, ev)
		mu.Unlock()
	})
	sawRemote := func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, ev := range seen {
			for _, e := range ev.Entities {
				if e == "remote" {
					return true
				}
			}
		}
		return false
	}

	var ws domain.Workspace
	out, err := a.Invoke("workspace_create", `{"name":"Acme"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &ws); err != nil {
		t.Fatal(err)
	}

	// Before the worker runs, an unpaired Hadron reports itself unpaired, not unavailable.
	out, err = a.Invoke("remote_status", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Available bool   `json:"available"`
		State     string `json:"state"`
		Paired    bool   `json:"paired"`
	}
	_ = json.Unmarshal([]byte(out), &st)
	if !st.Available || st.State != "unpaired" {
		t.Fatalf("status = %s", out)
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()
	a.startRemote(ctx)

	mb.AddCode("123456", "Personal")
	if _, err := a.Invoke("remote_pair", `{"code":"123456","workspace_id":"`+ws.ID+`"}`); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a changed event for remote", sawRemote)

	// A cancel item travels poll -> inbox -> the gateway, which marks an unknown request ignored.
	item := mb.EnqueueCancel("req-none")
	testwait.Until(t, "the item to reach the inbox and the gateway", func() bool {
		row, err := a.st.Remote.InboxItem(item.ItemID)
		return err == nil && row.State == domain.RemoteIgnored
	})
	testwait.Until(t, "the manifest", func() bool { return len(mb.Manifests()) == 1 })
	if m := mb.Manifests()[0]; m.Capabilities["hadron_version"] == nil {
		t.Fatalf("manifest = %+v", m)
	}

	// The registry hands the planner's reply to the gateway.
	if a.reg.Deps().PlannerReplied == nil || a.reg.Deps().Remote == nil {
		t.Fatal("the registry was built without the remote hooks")
	}

	// Shutdown stops the worker before the store closes.
	cancel()
	done := make(chan struct{})
	go func() { a.stopRemote(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("stopRemote did not return")
	}
}

func TestAppWithoutAServerReportsRemoteUnavailable(t *testing.T) {
	t.Setenv("HADRON_REMOTE_SERVER", "")
	a := newTestApp(t)
	if _, err := a.Invoke("remote_status", `{}`); err == nil {
		t.Fatal("remote_status succeeded without a server URL")
	}
	a.stopRemote() // never started: returns at once
}
