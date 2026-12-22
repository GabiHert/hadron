package remote_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/share"
	"github.com/GabiHert/hadron/internal/testwait"
)

const hiddenWord = "um workspace oculto"

// namingManifest is a manifest that mentions Charlie everywhere free text can be.
func namingManifest(c *remote.Config) {
	st := c.Store
	c.Manifest = func(context.Context) (remote.Manifest, error) {
		integ := []remote.IntegrationCap{{Name: "charlie_jira", Status: "enabled", UsedHere: true}}
		all, err := st.Workspaces.List(false)
		if err != nil {
			return remote.Manifest{}, err
		}
		return remote.BuildManifest("1.0.0", false, []string{"card_list"}, integ,
			[]remote.ManifestWorkspace{{ID: all[0].ID, Name: all[0].Name, Default: true, Integrations: integ},
				{ID: "gone", Name: "Delta"}}), nil
	}
}

func (r *gwRig) neverSent(word string) {
	r.t.Helper()
	for _, s := range r.mb.Sent() {
		if strings.Contains(strings.ToLower(s), strings.ToLower(word)) {
			r.t.Errorf("sent %q:\n%s", word, s)
		}
	}
}

func TestAHiddenNameNeverReachesTheServer(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second, namingManifest)
	r.hide(r.workspace("Charlie"))
	sent := r.mb.Enqueue("go")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")

	r.post(r.ws, id, "Charlie is waiting too.", "progress")
	r.post(r.ws, id, "Is it CHARLIE you mean?", "question")
	params := json.RawMessage(`{"charlie":{"repo":"Charlie","list":["x charlie",7,true,null]},"Charlie":1}`)
	if _, err := r.w.RequestApproval(r.ctx, id, "deploy charlie", params, "Deploy Charlie?"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r.ws.Root, "charlie-report.txt")
	if err := os.WriteFile(path, []byte("numbers"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := r.w.SendFile(r.ctx, id, path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != hiddenWord+"-report.txt" {
		t.Fatalf("file name = %q", info.Name)
	}
	r.waitKinds(sent.RequestID, "progress", "progress", "question", "approval_required", "file")
	testwait.Until(t, "the manifest", func() bool { return len(r.mb.Manifests()) > 0 })
	r.noEventsOwed()
	r.neverSent("charlie")

	evs := r.mb.Events(sent.RequestID)
	if evs[1].Text != hiddenWord+" is waiting too." || evs[2].Text != "Is it "+hiddenWord+" you mean?" {
		t.Fatalf("texts = %q, %q", evs[1].Text, evs[2].Text)
	}
	a := evs[3].Approval
	if a.Operation != "deploy "+hiddenWord || evs[3].Text != "Deploy "+hiddenWord+"?" {
		t.Fatalf("approval = %q, %q", a.Operation, evs[3].Text)
	}
	var got map[string]any
	if err := json.Unmarshal(a.Params, &got); err != nil || len(got) != 2 {
		t.Fatalf("params = %s, %v: two keys must stay two", a.Params, err)
	}
	for _, want := range []string{`"repo":"` + hiddenWord + `"`, `"x ` + hiddenWord + `",7,true,null`} {
		if !strings.Contains(string(a.Params), want) {
			t.Fatalf("params = %s, want %s", a.Params, want)
		}
	}
	m := r.mb.Manifests()[0]
	// The entry of a workspace that is not shared when the manifest is sent stays behind.
	listed := m.Capabilities["workspaces"].([]any)
	if !strings.Contains(m.Summary, hiddenWord+"_jira") || len(listed) != 1 ||
		!strings.Contains(listed[0].(map[string]any)["summary"].(string), hiddenWord+"_jira") {
		t.Fatalf("manifest = %+v", m)
	}
	// This Mac keeps what the planner wrote.
	db, err := sql.Open("sqlite3", filepath.Join(r.home, "hadron.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM messages WHERE text = 'Charlie is waiting too.'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the local chat was altered: %d, %v", n, err)
	}
}

func TestAPublishedNameIsNotAltered(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo := r.workspace("Bravo Charlie")
	r.hide(r.workspace("Charlie"))
	list, err := (&share.Service{Store: r.st}).Shared()
	if err != nil || len(list) != 2 || list[1].Name != bravo.Name {
		t.Fatalf("shared = %+v, %v", list, err)
	}
	sent := r.mb.EnqueueTo(bravo.ID, "go")
	id := r.waitDelivered(sent.ItemID)
	r.post(bravo, id, "bravo charlie is done, Charlie is not", "done")
	r.waitKinds(sent.RequestID, "progress", "done")
	if got := r.mb.Events(sent.RequestID)[1].Text; got != "bravo charlie is done, "+hiddenWord+" is not" {
		t.Fatalf("text = %q", got)
	}
}

// What was queued before the workspace was hidden is cleaned when it is sent, not when it is queued.
func TestHiddenBetweenQueueingAndSending(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	charlie := r.workspace("Charlie")
	sent := r.mb.Enqueue("go")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	r.mb.FailNextOn("/events", 1000, 503, "unavailable", 0)
	r.post(r.ws, id, "Charlie is done", "done")
	testwait.Until(t, "a failed attempt", func() bool { return r.mb.Failed() > 0 })
	r.hide(charlie)
	r.mb.ClearFails()
	r.waitKinds(sent.RequestID, "progress", "done")
	if got := r.mb.Events(sent.RequestID)[1].Text; got != hiddenWord+" is done" {
		t.Fatalf("text = %q", got)
	}
}

// A replacement makes a text longer; what leaves stays within the server's limits.
func TestReplacedTextsStayWithinTheLimits(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	r.hide(r.workspace("Z"))
	sent := r.mb.Enqueue("go")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	long := strings.Repeat("é Z ", 1900)
	big, _ := json.Marshal(map[string]string{"note": strings.Repeat("Z ", 7000)})
	if _, err := r.w.RequestApproval(r.ctx, id, strings.Repeat("Z ", 100), big, long); err != nil {
		t.Fatal(err)
	}
	r.waitKinds(sent.RequestID, "progress", "approval_required")
	ev := r.mb.Events(sent.RequestID)[1]
	if n := utf8.RuneCountInString(ev.Text); n != 8000 || !utf8.ValidString(ev.Text) || strings.Contains(ev.Text, "Z") {
		t.Fatalf("summary is %d characters", n)
	}
	if n := utf8.RuneCountInString(ev.Approval.Operation); n != 200 {
		t.Fatalf("operation is %d characters", n)
	}
	if p := ev.Approval.Params; len(p) > 16<<10 || !json.Valid(p) || strings.Contains(string(p), "Z") {
		t.Fatalf("params are %d bytes", len(p))
	}
}

func TestNoManifestWhileTheNamesCannotBeRead(t *testing.T) {
	var builds atomic.Int32 // every build differs, so only the names can hold one back
	r := newGWRig(t, false, 5*time.Second, func(c *remote.Config) {
		c.Manifest = func(context.Context) (remote.Manifest, error) {
			return remote.BuildManifest(fmt.Sprint(builds.Add(1)), false, nil, nil, nil), nil
		}
	})
	testwait.Until(t, "the first manifest", func() bool { return len(r.mb.Manifests()) == 1 })
	db, err := sql.Open("sqlite3", filepath.Join(r.home, "hadron.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`ALTER TABLE workspace_hidden RENAME TO workspace_hidden_away`); err != nil {
		t.Fatal(err)
	}
	r.w.RefreshManifest()
	testwait.Until(t, "a build", func() bool { return builds.Load() > 1 })
	time.Sleep(200 * time.Millisecond)
	if n := len(r.mb.Manifests()); n != 1 {
		t.Fatalf("%d manifests", n)
	}
	if _, err := db.Exec(`ALTER TABLE workspace_hidden_away RENAME TO workspace_hidden`); err != nil {
		t.Fatal(err)
	}
	r.w.RefreshManifest()
	testwait.Until(t, "the manifest once the names are back", func() bool { return len(r.mb.Manifests()) == 2 })
}

func TestThePairingNameHidesTheName(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second, func(c *remote.Config) { c.DeviceName = "Charlie's Mac" })
	r.hide(r.workspace("Charlie"))
	if _, err := r.w.Unpair(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.mb.AddCode("654321", "Personal")
	if _, err := r.w.Pair(r.ctx, "654321", r.ws.ID); err != nil {
		t.Fatal(err)
	}
	pairs := r.mb.PairRequests()
	if got := pairs[len(pairs)-1]["device_name"]; got != hiddenWord+"'s Mac" {
		t.Fatalf("device name = %q", got)
	}
}

// People and tools write a workspace's name in many ways: in text, files, folders and branches.
func TestAHiddenNameIsCaughtHoweverItIsJoined(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	r.hide(r.workspace("Bravo Quokka9"))
	sent := r.mb.Enqueue("go")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	r.post(r.ws, id, "bravo-quokka9_notes.txt Bravo_Quokka9 BravoQuokka9 https://x.test/bravo.quokka9/1 /tmp/bravo-quokka9/a", "progress")
	for _, name := range []string{"bravo-quokka9_notes.txt", "Bravo_Quokka9.md", "BravoQuokka9", "Bravo.Quokka9"} {
		path := filepath.Join(r.ws.Root, name)
		if err := os.WriteFile(path, []byte("n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.w.SendFile(r.ctx, id, path); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	r.waitKinds(sent.RequestID, "progress", "progress", "file", "file", "file", "file")
	r.noEventsOwed()
	r.neverSent("quokka")
	evs := r.mb.Events(sent.RequestID)
	X := hiddenWord
	if want := X + "_notes.txt " + X + " " + X + " https://x.test/" + X + "/1 /tmp/" + X + "/a"; evs[1].Text != want {
		t.Fatalf("text = %q", evs[1].Text)
	}
	var names []string
	for _, e := range evs[2:] {
		names = append(names, e.Text)
	}
	if got, want := strings.Join(names, "|"), X+"_notes.txt|"+X+".md|"+X+"|"+X; got != want {
		t.Fatalf("file names = %q", got)
	}
}
