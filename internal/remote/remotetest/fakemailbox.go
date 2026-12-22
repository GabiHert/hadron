// Package remotetest holds an in-memory mailbox server for tests of the remote worker and of the
// code built on it. It implements the device API of the real mailbox and nothing else.
package remotetest

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Attachment is a file that travels with a request.
type Attachment struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Item is one inbox entry as the device receives it.
type Item struct {
	ItemID         string       `json:"item_id"`
	Kind           string       `json:"kind"`
	LeaseID        string       `json:"lease_id"`
	LeaseExpiresAt string       `json:"lease_expires_at"`
	RequestID      string       `json:"request_id"`
	Text           string       `json:"text,omitempty"`
	ClientMsgID    string       `json:"client_message_id,omitempty"`
	ApprovalID     string       `json:"approval_id,omitempty"`
	Decision       string       `json:"decision,omitempty"`
	ParamsHash     string       `json:"params_hash,omitempty"`
	CreatedAt      string       `json:"created_at"`
	Attachments    []Attachment `json:"attachments,omitempty"`
	// TargetWorkspaceID is the local workspace the item is for; an old server never sends it.
	TargetWorkspaceID string `json:"target_workspace_id,omitempty"`
}

// Event is what the device sent back about a request.
type Event struct {
	EventID   string         `json:"event_id"`
	Kind      string         `json:"kind"`
	Text      string         `json:"text"`
	Sequence  int            `json:"sequence"`
	CreatedAt string         `json:"created_at"`
	FileIDs   []string       `json:"file_ids"`
	Approval  *EventApproval `json:"approval,omitempty"`
}

// EventApproval is the approval an approval_required event carries.
type EventApproval struct {
	ApprovalID       string          `json:"approval_id"`
	Operation        string          `json:"operation"`
	Params           json.RawMessage `json:"params"`
	ExpiresInSeconds int             `json:"expires_in_seconds"`
}

// Manifest is what the device published about itself.
type Manifest struct {
	Version      int            `json:"version"`
	GeneratedAt  string         `json:"generated_at"`
	Summary      string         `json:"summary"`
	Capabilities map[string]any `json:"capabilities"`
}

// Ack is a recorded acknowledgement.
type Ack struct{ ItemID, LeaseID string }

// File is a stored file.
type File struct {
	ID, Name, MIME string
	Data           []byte
	RequestID      string
}

type failRule struct {
	match      string
	n, status  int
	code       string
	retryAfter time.Duration
}

// FakeMailbox is the server. Create it with New and close it with Close.
type FakeMailbox struct {
	srv *httptest.Server

	// LeaseTTL is how long a delivered item stays leased before the poll hands it out again.
	LeaseTTL time.Duration
	// PollHold is how long an empty poll waits before it answers 204.
	PollHold time.Duration

	mu          sync.Mutex
	notify      chan struct{}
	codes       map[string]string // code -> workspace name
	device      string
	wsName      string
	access      map[string]bool // token -> expired
	refresh     string
	oldRefresh  map[string]bool
	revoked     bool
	items       []*fmItem
	events      map[string][]Event
	seenEvents  map[string]bool
	manifests   []Manifest
	files       map[string]*File
	polls       int
	acks        []Ack
	ackHook     func(itemID string)
	fails       []*failRule
	failed      int
	hold        time.Duration
	heartbeats  int
	plannerUp   bool
	refreshes   int
	unpaired    bool
	pairBodies  []map[string]string
	cancelled   map[string]bool
	seq         int
	lastHeaders http.Header
	pollQueries []string
	bodies      []string
}

type fmItem struct {
	Item
	leaseUntil time.Time
	acked      bool
	ackedLease string
}

// New starts a mailbox.
func New() *FakeMailbox {
	m := &FakeMailbox{
		LeaseTTL: 30 * time.Second, PollHold: 100 * time.Millisecond,
		notify: make(chan struct{}), codes: map[string]string{}, access: map[string]bool{},
		oldRefresh: map[string]bool{}, events: map[string][]Event{}, seenEvents: map[string]bool{},
		files: map[string]*File{}, cancelled: map[string]bool{},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	return m
}

// URL is the address to put in HADRON_REMOTE_SERVER.
func (m *FakeMailbox) URL() string { return m.srv.URL }

// Close stops the server.
func (m *FakeMailbox) Close() {
	m.mu.Lock()
	m.wakeLocked()
	m.mu.Unlock()
	m.srv.CloseClientConnections()
	m.srv.Close()
}

func (m *FakeMailbox) wakeLocked() {
	close(m.notify)
	m.notify = make(chan struct{})
}

func rnd(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// AddCode makes a pairing code valid for a remote workspace of the given name.
func (m *FakeMailbox) AddCode(code, workspaceName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.codes[code] = workspaceName
}

// Enqueue adds a request to the inbox.
func (m *FakeMailbox) Enqueue(text string, att ...Attachment) Item {
	return m.EnqueueTo("", text, att...)
}

// EnqueueTo adds a request aimed at one of the device's workspaces; "" sends no target, as an old
// server does.
func (m *FakeMailbox) EnqueueTo(workspaceID, text string, att ...Attachment) Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	it := &fmItem{Item: Item{ItemID: fmt.Sprintf("item-%d", m.seq), Kind: "request", RequestID: fmt.Sprintf("req-%d", m.seq),
		Text: text, ClientMsgID: fmt.Sprintf("cm-%d", m.seq), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Attachments: att, TargetWorkspaceID: workspaceID}}
	m.items = append(m.items, it)
	m.wakeLocked()
	return it.Item
}

// EnqueueCancel adds a cancel item for a request.
func (m *FakeMailbox) EnqueueCancel(requestID string) Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	it := &fmItem{Item: Item{ItemID: fmt.Sprintf("item-%d", m.seq), Kind: "cancel", RequestID: requestID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}}
	m.items = append(m.items, it)
	m.wakeLocked()
	return it.Item
}

// EnqueueApproval adds the user's decision on an approval to the inbox. The server computes the
// params hash; the fake uses a fixed one.
func (m *FakeMailbox) EnqueueApproval(requestID, approvalID, decision string) Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	it := &fmItem{Item: Item{ItemID: fmt.Sprintf("item-%d", m.seq), Kind: "approval", RequestID: requestID, ApprovalID: approvalID,
		Decision: decision, ParamsHash: "hash-" + approvalID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}}
	m.items = append(m.items, it)
	m.wakeLocked()
	return it.Item
}

// CancelRequest makes later acks of that request's items answer 409 request_cancelled.
func (m *FakeMailbox) CancelRequest(requestID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelled[requestID] = true
}

// Events returns what the device sent for a request, in arrival order.
func (m *FakeMailbox) Events(requestID string) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Event(nil), m.events[requestID]...)
}

// Manifests returns every accepted manifest, oldest first.
func (m *FakeMailbox) Manifests() []Manifest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Manifest(nil), m.manifests...)
}

// Files returns the stored files by id.
func (m *FakeMailbox) Files() map[string]File {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]File{}
	for k, f := range m.files {
		out[k] = *f
	}
	return out
}

// AddFile stores a file the device may download and returns its id.
func (m *FakeMailbox) AddFile(name string, data []byte) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := rnd("file-")
	m.files[id] = &File{ID: id, Name: name, MIME: "application/octet-stream", Data: data}
	return id
}

// Revoke ends the device on the server side: every later device call answers 401 device_revoked.
func (m *FakeMailbox) Revoke() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked = true
	m.wakeLocked()
}

// ExpireAccess makes every access token issued so far answer 401 token_expired.
func (m *FakeMailbox) ExpireAccess() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.access {
		m.access[k] = true
	}
}

// FailNext makes the next n device requests answer status with an error body of code.
func (m *FakeMailbox) FailNext(n, status int, code string, retryAfter time.Duration) {
	m.FailNextOn("", n, status, code, retryAfter)
}

// FailNextOn is FailNext for requests whose path contains match.
func (m *FakeMailbox) FailNextOn(match string, n, status int, code string, retryAfter time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fails = append(m.fails, &failRule{match: match, n: n, status: status, code: code, retryAfter: retryAfter})
}

// ClearFails drops every pending FailNext rule.
func (m *FakeMailbox) ClearFails() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fails = nil
}

// Failed is how many requests FailNext has failed so far.
func (m *FakeMailbox) Failed() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failed
}

// HoldPolls makes every poll hang for d (or until the client gives up) before it answers.
func (m *FakeMailbox) HoldPolls(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hold = d
}

// Polls is the number of inbox polls received.
func (m *FakeMailbox) Polls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.polls
}

// PollQueries returns the query string of every inbox poll.
func (m *FakeMailbox) PollQueries() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.pollQueries...)
}

// Sent returns every request the device made: its method, address and body.
func (m *FakeMailbox) Sent() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.bodies...)
}

// Acks returns the recorded acknowledgements.
func (m *FakeMailbox) Acks() []Ack {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Ack(nil), m.acks...)
}

// SetAckHook sets a function that runs before an ack is recorded.
func (m *FakeMailbox) SetAckHook(f func(itemID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ackHook = f
}

// HeartbeatPlannerRunning is the planner_running of the last heartbeat.
func (m *FakeMailbox) HeartbeatPlannerRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.plannerUp
}

// Heartbeats is the number of heartbeats received.
func (m *FakeMailbox) Heartbeats() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.heartbeats
}

// Refreshes is the number of successful token refreshes.
func (m *FakeMailbox) Refreshes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshes
}

// Unpaired reports whether the device called DELETE /v1/device.
func (m *FakeMailbox) Unpaired() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unpaired
}

// PairRequests returns the bodies of the pair calls received.
func (m *FakeMailbox) PairRequests() []map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]map[string]string(nil), m.pairBodies...)
}

// RefreshToken is the refresh token the server currently accepts.
func (m *FakeMailbox) RefreshToken() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refresh
}

// LastHeaders returns the headers of the latest device request.
func (m *FakeMailbox) LastHeaders() http.Header {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastHeaders
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiErr(w http.ResponseWriter, status int, code string, retryable bool) {
	writeJSON(w, status, map[string]any{"code": code, "message": "mensagem de teste", "retryable": retryable, "trace_id": "trace-1"})
}

func (m *FakeMailbox) issueLocked() map[string]any {
	tok := rnd("acc-")
	m.access[tok] = false
	return map[string]any{"access_token": tok, "access_expires_at": time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)}
}

func (m *FakeMailbox) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	m.mu.Lock()
	m.lastHeaders = r.Header.Clone()
	m.bodies = append(m.bodies, r.Method+" "+r.URL.String()+"\n"+string(body))
	for _, f := range m.fails {
		if f.n > 0 && strings.Contains(r.URL.Path, f.match) && strings.HasPrefix(r.URL.Path, "/v1/device") && r.URL.Path != "/v1/devices/pair" && r.URL.Path != "/v1/devices/refresh" {
			f.n--
			m.failed++
			if f.retryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(f.retryAfter/time.Second)))
			}
			m.mu.Unlock()
			apiErr(w, f.status, f.code, true)
			return
		}
	}
	m.mu.Unlock()

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/devices/pair":
		m.pair(w, r)
		return
	case r.Method == http.MethodPost && r.URL.Path == "/v1/devices/refresh":
		m.refreshTok(w, r)
		return
	}
	if !m.authorize(w, r) {
		return
	}
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/v1/device/inbox":
		m.poll(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/v1/device/inbox/") && strings.HasSuffix(p, "/ack"):
		m.ack(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/v1/device/inbox/"), "/ack"))
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/v1/device/requests/") && strings.HasSuffix(p, "/events"):
		m.postEvents(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/v1/device/requests/"), "/events"))
	case r.Method == http.MethodPost && p == "/v1/device/heartbeat":
		m.mu.Lock()
		m.heartbeats++
		var hb struct {
			PlannerRunning bool `json:"planner_running"`
		}
		_ = json.NewDecoder(r.Body).Decode(&hb)
		m.plannerUp = hb.PlannerRunning
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && p == "/v1/device/manifest":
		m.putManifest(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/v1/device/files/"):
		m.mu.Lock()
		f := m.files[strings.TrimPrefix(p, "/v1/device/files/")]
		m.mu.Unlock()
		if f == nil {
			apiErr(w, http.StatusNotFound, "not_found", false)
			return
		}
		_, _ = w.Write(f.Data)
	case r.Method == http.MethodPost && p == "/v1/device/files":
		m.upload(w, r)
	case r.Method == http.MethodDelete && p == "/v1/device":
		m.mu.Lock()
		m.unpaired, m.revoked = true, true
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		apiErr(w, http.StatusNotFound, "not_found", false)
	}
}

func (m *FakeMailbox) authorize(w http.ResponseWriter, r *http.Request) bool {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revoked {
		apiErr(w, http.StatusUnauthorized, "device_revoked", false)
		return false
	}
	expired, ok := m.access[tok]
	if !ok {
		apiErr(w, http.StatusUnauthorized, "invalid_token", false)
		return false
	}
	if expired {
		apiErr(w, http.StatusUnauthorized, "token_expired", true)
		return false
	}
	return true
}

func (m *FakeMailbox) pair(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	_ = json.NewDecoder(r.Body).Decode(&in)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pairBodies = append(m.pairBodies, in)
	name, ok := m.codes[in["code"]]
	if !ok {
		apiErr(w, http.StatusUnauthorized, "pairing_invalid", false)
		return
	}
	delete(m.codes, in["code"])
	m.device, m.wsName, m.revoked, m.unpaired = rnd("dev-"), name, false, false
	m.refresh = rnd("ref-")
	out := m.issueLocked()
	out["device_id"], out["refresh_token"] = m.device, m.refresh
	out["workspace"] = map[string]string{"id": "ws-1", "name": name}
	writeJSON(w, http.StatusCreated, out)
}

func (m *FakeMailbox) refreshTok(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revoked {
		apiErr(w, http.StatusUnauthorized, "device_revoked", false)
		return
	}
	if m.oldRefresh[in.RefreshToken] {
		m.revoked = true // reuse of a rotated token ends the device
		apiErr(w, http.StatusUnauthorized, "refresh_reused", false)
		return
	}
	if in.RefreshToken == "" || in.RefreshToken != m.refresh {
		apiErr(w, http.StatusUnauthorized, "invalid_token", false)
		return
	}
	m.oldRefresh[m.refresh] = true
	m.refresh = rnd("ref-")
	m.refreshes++
	out := m.issueLocked()
	out["refresh_token"] = m.refresh
	writeJSON(w, http.StatusOK, out)
}

func (m *FakeMailbox) poll(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.polls++
	m.pollQueries = append(m.pollQueries, r.URL.RawQuery)
	hold := m.hold
	m.mu.Unlock()
	if hold > 0 {
		select {
		case <-time.After(hold):
		case <-r.Context().Done():
			return
		}
	}
	deadline := time.Now().Add(m.PollHold)
	for {
		m.mu.Lock()
		if m.revoked {
			m.mu.Unlock()
			apiErr(w, http.StatusUnauthorized, "device_revoked", false)
			return
		}
		now := time.Now()
		for _, it := range m.items {
			if it.acked || now.Before(it.leaseUntil) {
				continue
			}
			it.leaseUntil = now.Add(m.LeaseTTL)
			it.LeaseID = rnd("lease-")
			it.LeaseExpiresAt = it.leaseUntil.UTC().Format(time.RFC3339Nano)
			out := it.Item
			m.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		ch := m.notify
		m.mu.Unlock()
		left := time.Until(deadline)
		if left <= 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		select {
		case <-ch:
		case <-time.After(left):
		case <-r.Context().Done():
			return
		}
	}
}

func (m *FakeMailbox) ack(w http.ResponseWriter, r *http.Request, itemID string) {
	var in struct {
		LeaseID string `json:"lease_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	m.mu.Lock()
	hook := m.ackHook
	m.mu.Unlock()
	if hook != nil {
		hook(itemID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.ItemID != itemID {
			continue
		}
		if m.cancelled[it.RequestID] && it.Kind == "request" {
			it.acked = true
			apiErr(w, http.StatusConflict, "request_cancelled", false)
			return
		}
		if it.acked || it.LeaseID != in.LeaseID {
			apiErr(w, http.StatusConflict, "lease_lost", false)
			return
		}
		it.acked = true
		m.acks = append(m.acks, Ack{ItemID: itemID, LeaseID: in.LeaseID})
		writeJSON(w, http.StatusOK, map[string]string{"request_id": it.RequestID, "status": "queued"})
		return
	}
	apiErr(w, http.StatusNotFound, "not_found", false)
}

func (m *FakeMailbox) postEvents(w http.ResponseWriter, r *http.Request, requestID string) {
	var in struct {
		Events []Event `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		apiErr(w, http.StatusBadRequest, "bad_request", false)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	accepted := []string{}
	for _, e := range in.Events {
		if !m.seenEvents[e.EventID] {
			m.seenEvents[e.EventID] = true
			m.events[requestID] = append(m.events[requestID], e)
		}
		accepted = append(accepted, e.EventID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": accepted, "status": "running"})
}

func (m *FakeMailbox) putManifest(w http.ResponseWriter, r *http.Request) {
	var in Manifest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		apiErr(w, http.StatusBadRequest, "bad_request", false)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(m.manifests); n > 0 && in.Version < m.manifests[n-1].Version {
		apiErr(w, http.StatusConflict, "stale_manifest", false)
		return
	}
	m.manifests = append(m.manifests, in)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (m *FakeMailbox) upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		apiErr(w, http.StatusBadRequest, "bad_request", false)
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		apiErr(w, http.StatusBadRequest, "bad_request", false)
		return
	}
	defer f.Close()
	data, _ := io.ReadAll(f)
	sum := sha256.Sum256(data)
	mime := hdr.Header.Get("Content-Type")
	if mime == "" {
		mime = "application/octet-stream"
	}
	m.mu.Lock()
	id := rnd("file-")
	m.files[id] = &File{ID: id, Name: hdr.Filename, MIME: mime, Data: data, RequestID: r.FormValue("request_id")}
	m.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"file_id": id, "name": hdr.Filename, "mime": mime, "size": len(data),
		"sha256": hex.EncodeToString(sum[:]), "expires_at": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)})
}
