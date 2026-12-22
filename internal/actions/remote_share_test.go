package actions

import (
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote"
)

type sharedRow struct {
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Shared      bool   `json:"shared"`
	Default     bool   `json:"default"`
}

func TestRemoteWorkspaces(t *testing.T) {
	// The hide setting needs no worker: it holds for every surface, paired or not.
	h := newRemoteHarness(t, nil)
	var list []sharedRow
	h.do("remote_workspaces", m{}, &list)
	if list == nil || len(list) != 0 {
		t.Fatalf("no workspaces: %#v", list)
	}
	a, b, c := h.workspace("Alpha"), h.workspace("Bravo"), h.workspace("Charlie")
	st, err := h.reg.Deps().Store.Remote.State()
	if err != nil {
		t.Fatal(err)
	}
	st.LocalWorkspaceID = a.ID
	if err := h.reg.Deps().Store.Remote.SaveState(st); err != nil {
		t.Fatal(err)
	}

	var row sharedRow
	h.do("remote_workspace_share", m{"workspace_id": a.ID, "shared": false}, &row)
	if row != (sharedRow{WorkspaceID: a.ID, Name: "Alpha", Default: true}) {
		t.Fatalf("hide = %+v", row)
	}
	var archived domain.Workspace
	h.do("workspace_archive", m{"workspace_id": c.ID}, &archived)
	h.do("remote_workspaces", m{}, &list)
	want := []sharedRow{{WorkspaceID: a.ID, Name: "Alpha", Default: true}, {WorkspaceID: b.ID, Name: "Bravo", Shared: true}}
	if len(list) != 2 || list[0] != want[0] || list[1] != want[1] {
		t.Fatalf("list = %+v", list)
	}
	before := h.rec.count()
	h.do("remote_workspace_share", m{"workspace_id": a.ID, "shared": true}, &row)
	if !row.Shared {
		t.Fatalf("show = %+v", row)
	}
	h.rec.mu.Lock()
	got := append([]emitted{}, h.rec.got[before:]...)
	h.rec.mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("events = %+v", got)
	}
	if ev, ok := got[0].payload.(ChangedEvent); !ok || strings.Join(ev.Entities, ",") != "remote" {
		t.Fatalf("event = %+v", got[0])
	}
	h.fails("remote_workspace_share", m{"workspace_id": "no-such", "shared": false}, "does not exist")
	h.fails("remote_workspace_share", m{"workspace_id": "", "shared": false}, "workspace_id")
	h.fails("remote_workspace_share", m{"workspace_id": a.ID}, "shared")
}

func TestRemoteWorkspaceShareBelongsToTheUser(t *testing.T) {
	h := newRemoteHarness(t, &fakeRemote{status: remote.Status{Available: true}})
	w := h.workspace("Alpha")
	h.setMode(UserActionsOff)
	for _, actor := range []Actor{{Kind: KindExternal}, {Kind: KindPlanner, WorkspaceID: w.ID}, {Kind: KindSession, Name: "c1", WorkspaceID: w.ID, CardID: "c1"}} {
		err := h.as(actor, "remote_workspace_share", m{"workspace_id": w.ID, "shared": false}, nil)
		if err == nil || !strings.Contains(err.Error(), SettingUserActions) {
			t.Errorf("%s: %v", actor, err)
		}
	}
	var list []sharedRow
	h.do("remote_workspaces", m{}, &list)
	if !list[0].Shared {
		t.Fatal("a refused call hid the workspace")
	}
	for _, info := range h.reg.Infos() {
		switch info.Name {
		case "remote_workspaces":
			if info.Mutates {
				t.Fatal("remote_workspaces is a read")
			}
		case "remote_workspace_share":
			if !info.Mutates || len(info.Entities) != 1 || info.Entities[0] != EntityRemote {
				t.Fatalf("spec = %+v", info.Spec)
			}
		}
	}
}
