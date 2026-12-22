package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/remote/remotetest"
)

// newTransport starts a fake mailbox and a transport on it, with the file credential store in a
// temp HADRON_HOME.
func newTransport(t *testing.T) (*Transport, *remotetest.FakeMailbox, CredentialStore) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HADRON_HOME", home)
	t.Setenv("HADRON_SECRETS", "file")
	mb := remotetest.New()
	t.Cleanup(mb.Close)
	t.Setenv("HADRON_REMOTE_SERVER", mb.URL())
	creds := NewCredentialStore(home)
	return &Transport{Server: ServerURL(), HTTP: http.DefaultClient, Creds: creds}, mb, creds
}

func pairIn(t *testing.T, tr *Transport, mb *remotetest.FakeMailbox) PairResult {
	t.Helper()
	mb.AddCode("123456", "Personal")
	res, err := tr.Pair(context.Background(), "123456", "Studio Mac", "1.0.0", "darwin/arm64")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestTransport(t *testing.T) {
	ctx := context.Background()

	t.Run("pair stores nothing itself and returns the workspace", func(t *testing.T) {
		tr, mb, _ := newTransport(t)
		res := pairIn(t, tr, mb)
		if res.DeviceID == "" || res.WorkspaceName != "Personal" || res.WorkspaceID == "" || res.RefreshToken == "" {
			t.Fatalf("pair = %+v", res)
		}
		body := mb.PairRequests()[0]
		if body["device_name"] != "Studio Mac" || body["hadron_version"] != "1.0.0" || body["platform"] != "darwin/arm64" || body["code"] != "123456" {
			t.Fatalf("pair body = %v", body)
		}
		// the new access token works at once
		if err := tr.Heartbeat(ctx, "1.0.0", false); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("bad code", func(t *testing.T) {
		tr, _, _ := newTransport(t)
		_, err := tr.Pair(ctx, "000000", "Studio Mac", "1", "darwin/arm64")
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != "pairing_invalid" || err.Error() != "the pairing code is not valid or has expired" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("refresh after expiry saves the rotated token first", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		if err := creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server}); err != nil {
			t.Fatal(err)
		}
		tr.SetSession(res.AccessToken)
		mb.ExpireAccess()
		if err := tr.Heartbeat(ctx, "1.0.0", true); err != nil {
			t.Fatalf("heartbeat after expiry: %v", err)
		}
		if mb.Refreshes() != 1 || mb.Heartbeats() != 1 {
			t.Fatalf("refreshes %d heartbeats %d", mb.Refreshes(), mb.Heartbeats())
		}
		c, ok, _ := creds.Load()
		if !ok || c.RefreshToken != mb.RefreshToken() || c.RefreshToken == res.RefreshToken {
			t.Fatalf("saved creds = %+v, server expects %s", c, mb.RefreshToken())
		}
	})

	t.Run("a failing save stops before the new access token is used", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.Creds = failingSave{creds}
		tr.SetSession("")
		if err := tr.Heartbeat(ctx, "1", false); err == nil {
			t.Fatal("expected an error when the rotated token cannot be saved")
		}
		if mb.Heartbeats() != 0 {
			t.Fatal("the new access token was used although its refresh token was not saved")
		}
	})

	t.Run("refresh_reused is a revocation", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		// the device holds a refresh token the server already rotated away
		if _, err := tr.Refresh(ctx, res.RefreshToken); err != nil {
			t.Fatal(err)
		}
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession("")
		err := tr.Heartbeat(ctx, "1", false)
		if !errors.Is(err, ErrRevoked) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("invalid_token refreshes once and retries", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession(res.AccessToken)
		mb.FailNextOn("heartbeat", 1, 401, "invalid_token", 0)
		if err := tr.Heartbeat(ctx, "1", false); err != nil {
			t.Fatalf("heartbeat: %v", err)
		}
		if mb.Refreshes() != 1 || mb.Heartbeats() != 1 {
			t.Fatalf("refreshes %d heartbeats %d", mb.Refreshes(), mb.Heartbeats())
		}
	})

	t.Run("a refreshed token that is rejected too needs pairing", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession(res.AccessToken)
		mb.FailNextOn("heartbeat", 2, 401, "invalid_token", 0)
		if err := tr.Heartbeat(ctx, "1", false); !errors.Is(err, ErrNeedsPairing) {
			t.Fatalf("err = %v", err)
		}
		if mb.Refreshes() != 1 || mb.Failed() != 2 {
			t.Fatalf("refreshes %d failed %d: it must refresh once and stop", mb.Refreshes(), mb.Failed())
		}
	})

	t.Run("a refresh token the server does not know needs pairing", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: "unknown", Server: tr.Server})
		tr.SetSession("")
		if err := tr.Heartbeat(ctx, "1", false); !errors.Is(err, ErrNeedsPairing) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("device_revoked is a revocation", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession(res.AccessToken)
		mb.Revoke()
		err := tr.Heartbeat(ctx, "1", false)
		if !errors.Is(err, ErrRevoked) || !strings.Contains(err.Error(), "disconnected from the phone app") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("poll, ack and events", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession(res.AccessToken)
		if it, err := tr.Poll(ctx, 30); err != nil || it != nil {
			t.Fatalf("empty poll = %+v, %v", it, err)
		}
		sent := mb.Enqueue("hello", remotetest.Attachment{FileID: "f1", Name: "a.txt", MIME: "text/plain", Size: 2, SHA256: "x"})
		it, err := tr.Poll(ctx, 30)
		if err != nil || it == nil || it.ItemID != sent.ItemID || it.Kind != "request" || it.Text != "hello" || it.RequestID != sent.RequestID || len(it.Attachments) != 1 || it.Attachments[0].FileID != "f1" {
			t.Fatalf("poll = %+v, %v", it, err)
		}
		ack, err := tr.Ack(ctx, it.ItemID, it.LeaseID)
		if err != nil || ack.RequestID != sent.RequestID {
			t.Fatalf("ack = %+v, %v", ack, err)
		}
		if _, err := tr.Ack(ctx, it.ItemID, "stale"); err == nil || !IsCode(err, "lease_lost") {
			t.Fatalf("stale ack err = %v", err)
		}
		accepted, err := tr.PostEvents(ctx, sent.RequestID, []Event{{EventID: "e1", Kind: "progress", Text: "working", Sequence: 1, CreatedAt: time.Now()}})
		if err != nil || len(accepted) != 1 || accepted[0] != "e1" {
			t.Fatalf("events = %v, %v", accepted, err)
		}
		if ev := mb.Events(sent.RequestID); len(ev) != 1 || ev[0].Text != "working" || ev[0].Sequence != 1 {
			t.Fatalf("server events = %+v", ev)
		}
		appr := &EventApproval{ApprovalID: "ap-1", Operation: "deploy", Params: json.RawMessage(`{"env":"prod"}`), ExpiresInSeconds: 300}
		if _, err := tr.PostEvents(ctx, sent.RequestID, []Event{{EventID: "e2", Kind: "approval_required", Text: "Deploy?", Sequence: 2, CreatedAt: time.Now(), Approval: appr}}); err != nil {
			t.Fatal(err)
		}
		if ev := mb.Events(sent.RequestID); len(ev) != 2 || ev[1].Approval == nil || ev[1].Approval.ApprovalID != "ap-1" || ev[1].Approval.Operation != "deploy" || string(ev[1].Approval.Params) != `{"env":"prod"}` || ev[1].Approval.ExpiresInSeconds != 300 {
			t.Fatalf("approval event on the server = %+v", ev)
		}
		if mb.LastHeaders().Get("Authorization") == "" {
			t.Fatal("no bearer token sent")
		}
	})

	t.Run("manifest, files, unpair", func(t *testing.T) {
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession(res.AccessToken)
		if err := tr.PutManifest(ctx, BuildManifest("1.0.0", false, []string{"a_b"}, nil, nil)); err != nil {
			t.Fatal(err)
		}
		if err := tr.PutManifest(ctx, Manifest{Version: 1}); err == nil || !IsCode(err, "stale_manifest") {
			t.Fatalf("stale manifest err = %v", err)
		}
		data := []byte("file body")
		id := mb.AddFile("a.txt", data)
		var buf bytes.Buffer
		n, sum, err := tr.DownloadFile(ctx, id, &buf)
		want := sha256.Sum256(data)
		if err != nil || n != int64(len(data)) || sum != hex.EncodeToString(want[:]) || buf.String() != "file body" {
			t.Fatalf("download = %d %s %q %v", n, sum, buf.String(), err)
		}
		info, err := tr.UploadFile(ctx, "req-1", "out.txt", strings.NewReader("up"))
		if err != nil || info.FileID == "" || info.Size != 2 || info.Name != "out.txt" {
			t.Fatalf("upload = %+v, %v", info, err)
		}
		if f := mb.Files()[info.FileID]; string(f.Data) != "up" || f.RequestID != "req-1" {
			t.Fatalf("stored = %+v", f)
		}
		if err := tr.Revoke(ctx); err != nil || !mb.Unpaired() {
			t.Fatalf("revoke = %v, unpaired %v", err, mb.Unpaired())
		}
	})

	t.Run("a poll the server holds 45 s ends at the client timeout", func(t *testing.T) {
		if DefaultPollTimeout != 40*time.Second {
			t.Fatalf("DefaultPollTimeout = %s", DefaultPollTimeout)
		}
		tr, mb, creds := newTransport(t)
		res := pairIn(t, tr, mb)
		_ = creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: tr.Server})
		tr.SetSession(res.AccessToken)
		mb.HoldPolls(45 * time.Second)
		tr.PollTimeout = 300 * time.Millisecond
		start := time.Now()
		_, err := tr.Poll(ctx, 30)
		if err == nil || time.Since(start) > 5*time.Second {
			t.Fatalf("err = %v after %s", err, time.Since(start))
		}
		if err.Error() != "could not reach the server" {
			t.Fatalf("message = %q", err)
		}
	})

	t.Run("error messages", func(t *testing.T) {
		for code, want := range map[string]string{
			"rate_limited":   "too many attempts; wait a minute and try again",
			"device_revoked": "this Hadron was disconnected from the phone app",
			"refresh_reused": "this Hadron was disconnected from the phone app",
			"weird":          "the server refused the request (weird)",
		} {
			if got := (&APIError{Code: code}).Error(); got != want {
				t.Errorf("%s: %q", code, got)
			}
		}
	})
}

type failingSave struct{ CredentialStore }

func (failingSave) Save(Credentials) error { return errors.New("disk full") }
