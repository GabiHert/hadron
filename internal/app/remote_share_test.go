package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote/remotetest"
	"github.com/GabiHert/hadron/internal/run"
	"github.com/GabiHert/hadron/internal/testwait"
)

// shareRig is a whole app, paired to a fake mailbox, with three workspaces and a fake claude as the
// only claude its sessions can find.
type shareRig struct {
	t                     *testing.T
	a                     *App
	mb                    *remotetest.FakeMailbox
	out                   string
	alpha, bravo, charlie domain.Workspace
}

func newShareRig(t *testing.T) *shareRig {
	t.Helper()
	script, err := os.ReadFile("../remote/testdata/fakeclaude.sh")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "rec")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HADRON_TEST_OUT", out)
	mb := remotetest.New()
	t.Cleanup(mb.Close)
	t.Setenv("HADRON_REMOTE_SERVER", mb.URL())
	t.Setenv("HADRON_SECRETS", "file")
	r := &shareRig{t: t, a: newTestApp(t), mb: mb, out: out}
	root := t.TempDir()
	for _, x := range []struct {
		name string
		w    *domain.Workspace
	}{{"Alpha", &r.alpha}, {"Bravo", &r.bravo}, {"Charlie", &r.charlie}} {
		dir := filepath.Join(root, strings.ToLower(x.name))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		r.invoke("workspace_create", map[string]any{"name": x.name, "root": dir}, x.w)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.a.mu.Lock()
	r.a.cancel = cancel
	r.a.mu.Unlock()
	r.a.startRemote(ctx)
	t.Cleanup(func() { cancel(); r.a.stopRemote() })
	mb.AddCode("123456", "Personal")
	r.invoke("remote_pair", map[string]any{"code": "123456", "workspace_id": r.alpha.ID}, nil)
	return r
}

func (r *shareRig) invoke(name string, args map[string]any, out any) {
	r.t.Helper()
	b, _ := json.Marshal(args)
	res, err := r.a.Invoke(name, string(b))
	if err != nil {
		r.t.Fatalf("%s: %v", name, err)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(res), out); err != nil {
			r.t.Fatal(err)
		}
	}
}

// listed is the workspace list of the newest manifest, as "name" or "name*" for the default.
func (r *shareRig) listed() string {
	all := r.mb.Manifests()
	if len(all) == 0 {
		return "no manifest"
	}
	list, ok := all[len(all)-1].Capabilities["workspaces"].([]any)
	if !ok {
		return "no list"
	}
	var out []string
	for _, x := range list {
		w := x.(map[string]any)
		name := w["name"].(string)
		if w["default"] == true {
			name += "*"
		}
		out = append(out, name)
	}
	return strings.Join(out, ",")
}

// waitListed waits for a manifest with that list. The manifest is checked every minute, so only a
// wake can make this pass.
func (r *shareRig) waitListed(want string) {
	r.t.Helper()
	deadline := time.Now().Add(testwait.Scaled(5 * time.Second))
	for r.listed() != want {
		if time.Now().After(deadline) {
			r.t.Fatalf("the manifest lists %q, want %q", r.listed(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *shareRig) typedIn(w domain.Workspace) string {
	b, _ := os.ReadFile(r.out + ".in." + filepath.Base(w.Root))
	return string(b)
}

func (r *shareRig) waitKinds(requestID, want string) {
	r.t.Helper()
	testwait.Until(r.t, "events "+want, func() bool {
		var k []string
		for _, e := range r.mb.Events(requestID) {
			k = append(k, e.Kind)
		}
		return strings.Join(k, ",") == want
	})
}

// reply posts as that workspace's planner.
func (r *shareRig) reply(w domain.Workspace, itemID, text string) {
	r.t.Helper()
	it, err := r.a.st.Remote.InboxItem(itemID)
	if err != nil {
		r.t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"channel": "planner", "text": text, "in_reply_to": it.LocalMessageID})
	if _, err := r.a.reg.Invoke(context.Background(), actions.Actor{Kind: actions.KindPlanner, WorkspaceID: w.ID}, "chat_post", string(b)); err != nil {
		r.t.Fatal(err)
	}
}

func TestSharedWorkspacesEndToEnd(t *testing.T) {
	r := newShareRig(t)
	r.waitListed("Alpha*,Bravo,Charlie")

	toB := r.mb.EnqueueTo(r.bravo.ID, "only for bravo")
	r.waitKinds(toB.RequestID, "progress")
	testwait.Until(t, "the line in Bravo's planner", func() bool { return strings.Contains(r.typedIn(r.bravo), "only for bravo") })
	r.reply(r.bravo, toB.ItemID, "bravo says hi")
	r.waitKinds(toB.RequestID, "progress,done")

	a := r.mb.EnqueueTo(r.alpha.ID, "together alpha")
	b := r.mb.EnqueueTo(r.bravo.ID, "together bravo")
	r.waitKinds(a.RequestID, "progress")
	r.waitKinds(b.RequestID, "progress")
	r.reply(r.bravo, b.ItemID, "b")
	r.reply(r.alpha, a.ItemID, "a")
	r.waitKinds(a.RequestID, "progress,done")
	r.waitKinds(b.RequestID, "progress,done")

	r.invoke("remote_workspace_share", map[string]any{"workspace_id": r.charlie.ID, "shared": false}, nil)
	r.waitListed("Alpha*,Bravo")
	n := len(r.mb.Manifests())
	forged := r.mb.EnqueueTo(r.charlie.ID, "forged")
	unknown := r.mb.EnqueueTo("no-such-workspace", "forged")
	r.waitKinds(forged.RequestID, "blocked")
	r.waitKinds(unknown.RequestID, "blocked")
	if r.typedIn(r.charlie) != "" {
		t.Fatalf("typed into a hidden workspace: %q", r.typedIn(r.charlie))
	}
	if _, err := r.a.st.Sessions.Latest(r.charlie.ID, ""); err == nil {
		t.Fatal("a planner was started for a hidden workspace")
	}

	r.invoke("workspace_update", map[string]any{"workspace_id": r.bravo.ID, "name": "Delta"}, nil)
	r.waitListed("Alpha*,Delta")
	r.invoke("workspace_update", map[string]any{"workspace_id": r.bravo.ID, "position": 0}, nil)
	r.waitListed("Delta,Alpha*")
	r.invoke("workspace_archive", map[string]any{"workspace_id": r.bravo.ID}, nil)
	r.waitListed("Alpha*")
	r.invoke("workspace_archive", map[string]any{"workspace_id": r.bravo.ID, "archived": false}, nil)
	r.waitListed("Delta,Alpha*")
	r.invoke("workspace_delete", map[string]any{"workspace_id": r.bravo.ID}, nil)
	r.waitListed("Alpha*")
	r.invoke("workspace_create", map[string]any{"name": "Echo"}, nil)
	r.waitListed("Alpha*,Echo")

	// No manifest after the hide ever named Charlie.
	for _, m := range r.mb.Manifests()[n-1:] {
		b, _ := json.Marshal(m)
		if strings.Contains(string(b), "Charlie") || strings.Contains(string(b), r.charlie.ID) {
			t.Fatalf("a manifest names the hidden workspace: %s", b)
		}
	}

	// An old server sends no target.
	old := r.mb.Enqueue("no target")
	r.waitKinds(old.RequestID, "progress")
	testwait.Until(t, "the line in the default planner", func() bool { return strings.Contains(r.typedIn(r.alpha), "no target") })
}

func TestHiddenDefaultIsDescribedAsNoWorkspace(t *testing.T) {
	r := newShareRig(t)
	r.waitListed("Alpha*,Bravo,Charlie")
	req := r.mb.Enqueue("start alpha")
	r.waitKinds(req.RequestID, "progress")
	running := func() bool {
		all := r.mb.Manifests()
		return all[len(all)-1].Capabilities["planner_running"] == true
	}
	if !r.a.remotePlanner.Running(r.alpha.ID) || !r.a.remotePlannerRunning() {
		t.Fatal("the default planner is running and shared")
	}
	r.invoke("remote_workspace_share", map[string]any{"workspace_id": r.alpha.ID, "shared": false}, nil)
	r.waitListed("Bravo,Charlie")
	m := r.mb.Manifests()[len(r.mb.Manifests())-1]
	if running() || !strings.Contains(m.Summary, "Planner: stopped. Integrations on here: none.") {
		t.Fatalf("manifest = %+v", m)
	}
	if list, _ := m.Capabilities["integrations"].([]any); len(list) != 0 {
		t.Fatalf("integrations = %v", list)
	}
	if r.a.remotePlannerRunning() {
		t.Fatal("the heartbeat describes a hidden workspace")
	}
}

func TestNoManifestWhenTheHideSettingCannotBeRead(t *testing.T) {
	r := newShareRig(t)
	r.waitListed("Alpha*,Bravo,Charlie")
	db, err := sql.Open("sqlite3", filepath.Join(run.Home(), "hadron.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DROP TABLE workspace_hidden`); err != nil {
		t.Fatal(err)
	}
	if m, err := r.a.remoteManifest(context.Background()); err == nil {
		t.Fatalf("a manifest was built: %+v", m.Capabilities.Workspaces)
	}
}
