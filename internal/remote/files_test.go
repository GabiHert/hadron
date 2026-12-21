package remote_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/testwait"
)

const testRequestID = "0b9f1c3e-2d4a-4e8b-9c1d-5a6b7c8d9e0f"

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (r *gwRig) insert(it domain.RemoteInboxItem) domain.RemoteInboxItem {
	r.t.Helper()
	if it.LeaseID == "" {
		it.LeaseID = "lease"
	}
	if it.LocalWorkspaceID == "" {
		it.LocalWorkspaceID = r.ws.ID
	}
	if it.State == "" {
		it.State = domain.RemoteReceived
	}
	if _, err := r.st.Remote.InsertInbox(&it); err != nil {
		r.t.Fatal(err)
	}
	return it
}

func TestAttachmentsDownloadedIsolated(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	folder := filepath.Join(os.Getenv("HADRON_HOME"), "remote", "files", testRequestID)
	body := []byte("quarterly numbers")

	t.Run("a bad hash blocks the request and leaves no file", func(t *testing.T) {
		id := r.mb.AddFile("x", body)
		reqID := "11111111-2222-3333-4444-555555555555"
		it := r.insert(domain.RemoteInboxItem{ItemID: "item-bad", Kind: domain.RemoteKindRequest, RemoteRequestID: reqID, Text: "read this",
			Attachments: []domain.RemoteAttachment{{FileID: id, Name: "bad.txt", Size: int64(len(body)), SHA256: sha([]byte("something else"))}}})
		r.gw.Process(r.ctx, it)
		r.waitKinds(reqID, "blocked")
		if ev := r.mb.Events(reqID)[0]; ev.Text != "An attached file did not download correctly: bad.txt." {
			t.Fatalf("blocked text = %q", ev.Text)
		}
		entries, _ := os.ReadDir(filepath.Join(os.Getenv("HADRON_HOME"), "remote", "files", reqID))
		if len(entries) != 0 {
			t.Fatalf("files left behind: %v", entries)
		}
		if got := r.typed(); got != "" {
			t.Fatalf("something was typed: %q", got)
		}
		if st := r.item("item-bad").State; st != domain.RemoteBlocked {
			t.Fatalf("state = %s", st)
		}
	})

	t.Run("a size mismatch blocks too", func(t *testing.T) {
		id := r.mb.AddFile("x", body)
		reqID := "22222222-2222-3333-4444-555555555555"
		it := r.insert(domain.RemoteInboxItem{ItemID: "item-size", Kind: domain.RemoteKindRequest, RemoteRequestID: reqID, Text: "read this",
			Attachments: []domain.RemoteAttachment{{FileID: id, Name: "short.txt", Size: 3, SHA256: sha(body)}}})
		r.gw.Process(r.ctx, it)
		r.waitKinds(reqID, "blocked")
	})

	t.Run("a request id that is not a uuid is refused", func(t *testing.T) {
		it := r.insert(domain.RemoteInboxItem{ItemID: "item-id", Kind: domain.RemoteKindRequest, RemoteRequestID: "../../etc", Text: "read this",
			Attachments: []domain.RemoteAttachment{{FileID: "f", Name: "a.txt", Size: 1, SHA256: sha(nil)}}})
		r.gw.Process(r.ctx, it)
		r.waitKinds("../../etc", "blocked")
		if ev := r.mb.Events("../../etc")[0]; ev.Text != "The request id is not valid." {
			t.Fatalf("text = %q", ev.Text)
		}
	})

	t.Run("good files land isolated and the line lists them", func(t *testing.T) {
		a, b := r.mb.AddFile("x", body), r.mb.AddFile("x", []byte("second"))
		it := r.insert(domain.RemoteInboxItem{ItemID: "item-good", Kind: domain.RemoteKindRequest, RemoteRequestID: testRequestID, Text: "read these",
			Attachments: []domain.RemoteAttachment{
				{FileID: a, Name: "../../etc/report.txt", Size: int64(len(body)), SHA256: sha(body)},
				{FileID: b, Name: "report.txt", Size: 6, SHA256: sha([]byte("second"))},
			}})
		r.gw.Process(r.ctx, it)

		p1, p2 := filepath.Join(folder, "report.txt"), filepath.Join(folder, "report (2).txt")
		for _, p := range []string{p1, p2} {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %v", p, fi.Mode().Perm())
			}
		}
		if fi, _ := os.Stat(folder); fi.Mode().Perm() != 0o700 {
			t.Fatalf("folder mode = %v", fi.Mode().Perm())
		}
		if got, _ := os.ReadFile(p1); string(got) != string(body) {
			t.Fatalf("contents = %q", got)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(folder), "..", "..", "etc")); err == nil {
			// ../../etc under the files root would be HADRON_HOME/etc: it must not exist.
			if _, err := os.Stat(filepath.Join(os.Getenv("HADRON_HOME"), "etc", "report.txt")); err == nil {
				t.Fatal("a ../ name escaped the folder")
			}
		}
		want := "read these [attached files, read-only, do not run them: " + p1 + "; " + p2 + "]"
		testwait.Until(t, "the line with the file list", func() bool { return strings.Contains(r.typed(), want) })
	})
}

func TestRemoteFileSend(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	home := os.Getenv("HADRON_HOME")
	folder := filepath.Join(home, "remote", "files", testRequestID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	r.insert(domain.RemoteInboxItem{ItemID: "item-s", Kind: domain.RemoteKindRequest, RemoteRequestID: testRequestID, Text: "send me",
		State: domain.RemoteDelivered, LocalMessageID: "msg-1"})
	write := func(p, s string) string {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	send := func(inReplyTo, p string) (string, error) {
		info, err := r.w.SendFile(r.ctx, inReplyTo, p)
		return info.FileID, err
	}

	t.Run("a file in the request folder", func(t *testing.T) {
		p := write(filepath.Join(folder, "out.txt"), "result")
		id, err := send("msg-1", p)
		if err != nil || id == "" {
			t.Fatalf("id=%q err=%v", id, err)
		}
		if f := r.mb.Files()[id]; string(f.Data) != "result" || f.RequestID != testRequestID || f.Name != "out.txt" {
			t.Fatalf("stored = %+v", f)
		}
		r.waitKinds(testRequestID, "file")
		if ev := r.mb.Events(testRequestID)[0]; ev.Text != "out.txt" || len(ev.FileIDs) != 1 || ev.FileIDs[0] != id {
			t.Fatalf("event = %+v", ev)
		}
	})

	t.Run("a file in the workspace root", func(t *testing.T) {
		p := write(filepath.Join(r.ws.Root, "report.md"), "# report")
		if _, err := send("msg-1", p); err != nil {
			t.Fatal(err)
		}
	})

	refused := map[string]func() (string, string){
		"a symlink out of the root": func() (string, string) {
			l := filepath.Join(r.ws.Root, "hosts")
			if err := os.Symlink("/etc/hosts", l); err != nil {
				t.Fatal(err)
			}
			return "msg-1", l
		},
		"a path outside both": func() (string, string) { return "msg-1", "/etc/hosts" },
		"a sibling that shares the prefix": func() (string, string) {
			d := r.ws.Root + "-evil"
			_ = os.MkdirAll(d, 0o755)
			return "msg-1", write(filepath.Join(d, "x.txt"), "x")
		},
		"a relative path": func() (string, string) { return "msg-1", "out.txt" },
		"a folder": func() (string, string) {
			d := filepath.Join(r.ws.Root, "sub")
			_ = os.MkdirAll(d, 0o755)
			return "msg-1", d
		},
		"a file over 25 MB": func() (string, string) {
			p := filepath.Join(r.ws.Root, "big.bin")
			f, err := os.Create(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Truncate(26 << 20); err != nil {
				t.Fatal(err)
			}
			f.Close()
			return "msg-1", p
		},
		"an unknown in_reply_to": func() (string, string) { return "nope", filepath.Join(folder, "out.txt") },
	}
	wantErr := map[string]string{
		"a symlink out of the root":        "is outside the request's files and the workspace folder",
		"a path outside both":              "is outside the request's files and the workspace folder",
		"a sibling that shares the prefix": "is outside the request's files and the workspace folder",
		"a relative path":                  "path must be absolute",
		"a folder":                         "is not a regular file",
		"a file over 25 MB":                "is 26 MB; the limit is 25 MB",
		"an unknown in_reply_to":           `in_reply_to "nope" is not a remote request`,
	}
	for name, setup := range refused {
		t.Run(name, func(t *testing.T) {
			in, p := setup()
			if _, err := send(in, p); err == nil || !strings.Contains(err.Error(), wantErr[name]) {
				t.Fatalf("err = %v, want %q", err, wantErr[name])
			}
		})
	}
	for _, f := range r.mb.Files() {
		if f.Name == "hosts" || f.Name == "big.bin" || f.Name == "x.txt" {
			t.Fatalf("a refused file was uploaded: %+v", f)
		}
	}
}

// A request the server cancelled at ack time is marked cancelled by the poll goroutine while the
// gateway may already hold the stale item: the gateway must neither type it nor move the row.
func TestServerCancelledRequestIsNotDelivered(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	stale := r.insert(domain.RemoteInboxItem{ItemID: "item-sc", Kind: domain.RemoteKindRequest, RemoteRequestID: "req-sc", Text: "do not type me"})
	cancelled := stale
	cancelled.State = domain.RemoteCancelled
	if err := r.st.Remote.UpdateInbox(&cancelled); err != nil {
		t.Fatal(err)
	}
	r.gw.Process(r.ctx, stale) // the item as processLoop read it, before the ack landed
	if got := r.item("item-sc").State; got != domain.RemoteCancelled {
		t.Fatalf("state = %s, want cancelled", got)
	}
	if got := r.typed(); got != "" {
		t.Fatalf("a cancelled request was typed: %q", got)
	}
	if evs, _ := r.st.Remote.DueEvents(time.Now().Add(time.Hour), 10); len(evs) != 0 || len(r.mb.Events("req-sc")) != 0 {
		t.Fatalf("events for a cancelled request: %+v", evs)
	}
}

// The file grows past the cap after the checks: the read is limited and the upload refused.
func TestRemoteFileSendRefusesAFileThatGrows(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	r.insert(domain.RemoteInboxItem{ItemID: "item-g", Kind: domain.RemoteKindRequest, RemoteRequestID: testRequestID, State: domain.RemoteDelivered, LocalMessageID: "msg-g"})
	p := filepath.Join(r.ws.Root, "grow.bin")
	if err := os.WriteFile(p, []byte("small"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote.AfterSendFileChecks = func() {
		f, _ := os.OpenFile(p, os.O_WRONLY, 0)
		_ = f.Truncate(remote.MaxFileBytes + 10)
		f.Close()
	}
	t.Cleanup(func() { remote.AfterSendFileChecks = nil })
	if _, err := r.w.SendFile(r.ctx, "msg-g", p); err == nil || !strings.Contains(err.Error(), "limit is 25 MB") {
		t.Fatalf("err = %v", err)
	}
	for _, f := range r.mb.Files() {
		if f.Name == "grow.bin" {
			t.Fatal("a grown file was uploaded")
		}
	}
}
