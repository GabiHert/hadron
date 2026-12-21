package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/remote"
)

// fakeRemote records what the remote_* actions ask of the worker.
type fakeRemote struct {
	status     remote.Status
	calls      []string
	sendErr    error
	approveErr error
}

func (f *fakeRemote) Status() remote.Status { return f.status }
func (f *fakeRemote) Pair(ctx context.Context, code, ws string) (remote.Status, error) {
	f.calls = append(f.calls, "pair "+code+" "+ws)
	f.status.Paired, f.status.State, f.status.LocalWorkspaceID = true, "connecting", ws
	return f.status, nil
}
func (f *fakeRemote) Unpair(ctx context.Context) (remote.Status, error) {
	f.calls = append(f.calls, "unpair")
	f.status.Paired, f.status.State = false, "unpaired"
	return f.status, nil
}
func (f *fakeRemote) SetEnabled(on bool) (remote.Status, error) {
	f.calls = append(f.calls, map[bool]string{true: "enable on", false: "enable off"}[on])
	return f.status, nil
}
func (f *fakeRemote) SendFile(ctx context.Context, inReplyTo, path string) (remote.FileInfo, error) {
	f.calls = append(f.calls, "send "+inReplyTo+" "+path)
	if f.sendErr != nil {
		return remote.FileInfo{}, f.sendErr
	}
	return remote.FileInfo{FileID: "file-1", Name: "out.txt", Size: 3, SHA256: "abc"}, nil
}

func (f *fakeRemote) RequestApproval(ctx context.Context, inReplyTo, operation string, params json.RawMessage, summary string) (string, error) {
	f.calls = append(f.calls, "approve "+inReplyTo+" "+operation+" "+string(params)+" "+summary)
	if f.approveErr != nil {
		return "", f.approveErr
	}
	return "appr-1", nil
}

func newRemoteHarness(t *testing.T, rc RemoteControl) *harness {
	t.Helper()
	deps, rec := testDeps(t)
	deps.Remote = rc
	r := NewRegistry(deps)
	RegisterAll(r)
	return &harness{t: t, reg: r, rec: rec}
}

func TestRemoteActions(t *testing.T) {
	t.Run("without a worker every action says it is not available", func(t *testing.T) {
		h := newRemoteHarness(t, nil)
		w := h.workspace("Acme")
		for name, args := range map[string]any{
			"remote_status": m{}, "remote_unpair": m{}, "remote_enable": m{"enabled": true},
			"remote_pair": m{"code": "123456", "workspace_id": w.ID}, "remote_file_send": m{"in_reply_to": "x", "path": "/x"},
		} {
			h.fails(name, args, "remote access is not available in this build")
		}
	})

	t.Run("a build without a server URL says the same", func(t *testing.T) {
		h := newRemoteHarness(t, &fakeRemote{status: remote.Status{Available: false, State: "unavailable"}})
		h.fails("remote_status", m{}, "remote access is not available in this build")
	})

	t.Run("status, pair, enable and unpair", func(t *testing.T) {
		fr := &fakeRemote{status: remote.Status{Available: true, State: "unpaired"}}
		h := newRemoteHarness(t, fr)
		w := h.workspace("Acme")
		var st struct {
			remote.Status
			LocalWorkspaceName string `json:"local_workspace_name"`
		}
		h.do("remote_status", m{}, &st)
		if !st.Available || st.State != "unpaired" {
			t.Fatalf("status = %+v", st)
		}
		h.do("remote_pair", m{"code": " 123 456 ", "workspace_id": w.ID}, &st)
		if !st.Paired || st.LocalWorkspaceName != "Acme" {
			t.Fatalf("pair result = %+v", st)
		}
		h.fails("remote_pair", m{"code": "123456", "workspace_id": "no-such"}, "does not exist")
		h.do("remote_enable", m{"enabled": false}, &st)
		h.do("remote_unpair", m{}, &st)
		if got := strings.Join(fr.calls, "|"); got != "pair 123 456 "+w.ID+"|enable off|unpair" {
			t.Fatalf("calls = %q", got)
		}
	})

	t.Run("pair, unpair and enable belong to the user", func(t *testing.T) {
		fr := &fakeRemote{status: remote.Status{Available: true, State: "unpaired"}}
		h := newRemoteHarness(t, fr)
		w := h.workspace("Acme")
		h.setMode(UserActionsOff)
		ext := Actor{Kind: KindExternal}
		for name, args := range map[string]any{
			"remote_pair": m{"code": "123456", "workspace_id": w.ID}, "remote_unpair": m{}, "remote_enable": m{"enabled": true},
		} {
			err := h.as(ext, name, args, nil)
			if err == nil || !strings.Contains(err.Error(), SettingUserActions) {
				t.Errorf("%s as external with user actions off: %v", name, err)
			}
		}
		if len(fr.calls) != 0 {
			t.Fatalf("a refused call reached the worker: %v", fr.calls)
		}
		if err := h.as(ext, "remote_status", m{}, nil); err != nil {
			t.Fatalf("remote_status is read-only: %v", err)
		}
	})

	t.Run("pair hides the code and the registry says so", func(t *testing.T) {
		h := newRemoteHarness(t, &fakeRemote{status: remote.Status{Available: true}})
		var found bool
		for _, info := range h.reg.Infos() {
			switch info.Name {
			case "remote_pair":
				found = true
				if !info.Sensitive || !info.Mutates || !info.NoTx {
					t.Fatalf("remote_pair spec = %+v", info.Spec)
				}
			case "remote_unpair", "remote_enable", "remote_file_send":
				if !info.Mutates || !info.NoTx {
					t.Fatalf("%s spec = %+v", info.Name, info.Spec)
				}
			}
		}
		if !found {
			t.Fatal("remote_pair is not registered")
		}
	})
}

func TestRemoteFileSendAction(t *testing.T) {
	fr := &fakeRemote{status: remote.Status{Available: true, State: "online"}}
	h := newRemoteHarness(t, fr)
	w := h.workspace("Acme")
	args := m{"in_reply_to": "msg-1", "path": "/work/out.txt"}

	var out struct {
		FileID string `json:"file_id"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	}
	if err := h.as(Actor{Kind: KindPlanner, WorkspaceID: w.ID}, "remote_file_send", args, &out); err != nil || out.FileID != "file-1" || out.Name != "out.txt" {
		t.Fatalf("planner: out=%+v err=%v", out, err)
	}
	if err := h.as(You, "remote_file_send", args, nil); err != nil {
		t.Fatalf("you: %v", err)
	}
	for _, a := range []Actor{
		{Kind: KindSession, Name: "c1", WorkspaceID: w.ID, CardID: "c1"},
		{Kind: KindExternal},
	} {
		err := h.as(a, "remote_file_send", args, nil)
		if err == nil || !strings.Contains(err.Error(), "remote_file_send") {
			t.Errorf("%s: err = %v, want a refusal naming remote_file_send", a, err)
		}
	}
	if len(fr.calls) != 2 {
		t.Fatalf("refused callers reached the worker: %v", fr.calls)
	}

	fr.sendErr = errors.New("/etc/hosts is outside the request's files and the workspace folder")
	h.fails("remote_file_send", m{"in_reply_to": "msg-1", "path": "/etc/hosts"}, "outside the request's files")
}

func TestRemoteApprovalRequest(t *testing.T) {
	fr := &fakeRemote{status: remote.Status{Available: true, State: "online"}}
	h := newRemoteHarness(t, fr)
	w := h.workspace("Acme")
	args := m{"in_reply_to": "msg-1", "operation": "git push", "params": m{"remote": "origin", "branch": "main"}, "summary": "Push main to origin?"}

	var out struct {
		ApprovalID string `json:"approval_id"`
		Status     string `json:"status"`
	}
	if err := h.as(Actor{Kind: KindPlanner, WorkspaceID: w.ID}, "remote_approval_request", args, &out); err != nil || out.ApprovalID != "appr-1" || out.Status != "awaiting_approval" {
		t.Fatalf("planner: out=%+v err=%v", out, err)
	}
	if len(fr.calls) != 1 || fr.calls[0] != `approve msg-1 git push {"branch":"main","remote":"origin"} Push main to origin?` {
		t.Fatalf("worker calls = %q", fr.calls)
	}
	if err := h.as(You, "remote_approval_request", args, nil); err != nil {
		t.Fatalf("you: %v", err)
	}
	for _, a := range []Actor{
		{Kind: KindSession, Name: "c1", WorkspaceID: w.ID, CardID: "c1"},
		{Kind: KindExternal},
	} {
		err := h.as(a, "remote_approval_request", args, nil)
		if err == nil || !strings.Contains(err.Error(), "remote_approval_request") {
			t.Errorf("%s: err = %v, want a refusal naming remote_approval_request", a, err)
		}
	}
	if len(fr.calls) != 2 {
		t.Fatalf("refused callers reached the worker: %v", fr.calls)
	}

	fr.approveErr = errors.New("not_a_remote_request")
	h.fails("remote_approval_request", args, "not_a_remote_request")
}

func TestRemoteApprovalRequestLimits(t *testing.T) {
	fr := &fakeRemote{status: remote.Status{Available: true, State: "online"}}
	h := newRemoteHarness(t, fr)
	w := h.workspace("Acme")
	pl := Actor{Kind: KindPlanner, WorkspaceID: w.ID}
	bad := map[string]m{
		"blank operation": {"in_reply_to": "msg-1", "operation": "  ", "summary": "x"},
		"long operation":  {"in_reply_to": "msg-1", "operation": strings.Repeat("a", 201), "summary": "x"},
		"big params":      {"in_reply_to": "msg-1", "operation": "deploy", "params": m{"blob": strings.Repeat("a", 17<<10)}, "summary": "x"},
	}
	for name, args := range bad {
		err := h.as(pl, "remote_approval_request", args, nil)
		if err == nil || !strings.Contains(err.Error(), "invalid_approval") {
			t.Errorf("%s: err = %v, want invalid_approval", name, err)
		}
	}
	if len(fr.calls) != 0 {
		t.Fatalf("an invalid approval reached the worker: %v", fr.calls)
	}
	ok := m{"in_reply_to": "msg-1", "operation": strings.Repeat("a", 200), "summary": "x"}
	if err := h.as(pl, "remote_approval_request", ok, nil); err != nil {
		t.Fatalf("200-character operation: %v", err)
	}
}
