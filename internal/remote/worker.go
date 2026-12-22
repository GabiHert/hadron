package remote

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/GabiHert/hadron/internal/dlog"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/store"
)

const (
	pollWait          = 30 // seconds the server holds an empty poll
	outboxTick        = 5 * time.Second
	defaultHeartbeat  = 60 * time.Second
	outboxBatch       = 50
	revokedMessage    = "This Hadron was disconnected from the phone app. Pair it again to take requests."
	unavailableReason = "remote requests are not available in this build"
)

// Config is what a Worker needs.
type Config struct {
	Store  *store.Store
	Home   string
	Server string // ServerURL(); "" makes the worker unavailable
	Creds  CredentialStore
	Clock  Clock
	HTTP   *http.Client
	// Backoff paces retries; the zero value means 1 s up to 60 s with jitter.
	Backoff Backoff
	// HeartbeatEvery is the heartbeat interval while online; zero means 60 s.
	HeartbeatEvery time.Duration
	Version        string
	DeviceName     string
	Log            *dlog.Logger
	// Process handles one received inbox item at a time, in arrival order (the planner gateway).
	// Nil leaves items in state received.
	Process func(ctx context.Context, item domain.RemoteInboxItem)
	// PlannerRunning says whether the paired workspace's planner runs; the heartbeat reports it.
	// Nil means false.
	PlannerRunning func() bool
	// Manifest builds the capability manifest the worker publishes; nil means none is published.
	Manifest func(ctx context.Context) (Manifest, error)
	// OnChange is called after the status changed; it may be nil.
	OnChange func()
}

// Status is what the Settings tab shows.
type Status struct {
	Available bool `json:"available"`
	Paired    bool `json:"paired"`
	Enabled   bool `json:"enabled"`
	// State is unavailable | unpaired | off | connecting | online | offline.
	State               string    `json:"state"`
	Since               time.Time `json:"since"` // last success (online) or first failure (offline)
	RemoteWorkspaceName string    `json:"remote_workspace_name"`
	LocalWorkspaceID    string    `json:"local_workspace_id"`
	DeviceID            string    `json:"device_id"`
	LastError           string    `json:"last_error"`
	// Pending counts inbox items not yet done, blocked, failed, cancelled or ignored.
	Pending int `json:"pending"`
}

// Worker long-polls the mailbox, keeps what arrives in SQLite and sends events back.
type Worker struct {
	cfg Config
	tr  *Transport
	bo  Backoff
	clk Clock

	wake         chan struct{} // restart the poller (pair, enable)
	procWake     chan struct{} // a received item is waiting
	emitWake     chan struct{} // an outbox event was queued
	manifestWake chan struct{} // the worker just connected
	lastManifest int64         // version of the last manifest the server took; only the manifest loop touches it
	stateMu      sync.Mutex    // serializes read-modify-write of remote_state
	mu           sync.Mutex
	online       bool
	failing      bool
	since        time.Time
	pollStop     context.CancelFunc // cancels the poll in flight
	needsPairing bool               // the saved connection is dead; nothing runs until the user pairs again
	lostLease    map[string]bool    // items whose lease ran out before the ack; they come again
	closeIdle    func()
}

// New builds a Worker. Nothing runs until Run.
func New(cfg Config) *Worker {
	if cfg.Clock == nil {
		cfg.Clock = RealClock{}
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	}
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = defaultHeartbeat
	}
	w := &Worker{
		cfg: cfg, clk: cfg.Clock, bo: cfg.Backoff,
		tr:           &Transport{Server: cfg.Server, HTTP: hc, Creds: cfg.Creds},
		wake:         make(chan struct{}, 1),
		procWake:     make(chan struct{}, 1),
		emitWake:     make(chan struct{}, 1),
		manifestWake: make(chan struct{}, 1),
		lostLease:    map[string]bool{},
	}
	w.closeIdle = hc.CloseIdleConnections
	return w
}

// Transport returns the worker's transport, for the code that fetches and uploads files.
func (w *Worker) Transport() *Transport { return w.tr }

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (w *Worker) changed() {
	if w.cfg.OnChange != nil {
		w.cfg.OnChange()
	}
}

func (w *Worker) logErr(msg string, err error) {
	w.cfg.Log.Warn(msg, "error", err.Error())
}

// Run starts the poller, the processor, the outbox sender, the heartbeat and the manifest publisher,
// and returns when ctx is done and all five have stopped.
func (w *Worker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, f := range []func(context.Context){w.pollLoop, w.processLoop, w.outboxLoop, w.heartbeatLoop, w.manifestLoop} {
		wg.Add(1)
		go func(f func(context.Context)) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					w.cfg.Log.Panic("remote worker", r)
				}
			}()
			f(ctx)
		}(f)
	}
	poke(w.procWake) // items received before a restart
	<-ctx.Done()
	wg.Wait()
	w.closeIdle()
}

func (w *Worker) state() domain.RemoteState {
	st, err := w.cfg.Store.Remote.State()
	if err != nil {
		w.logErr("remote state", err)
	}
	return st
}

// updateState runs a read-modify-write of remote_state.
func (w *Worker) updateState(fn func(*domain.RemoteState)) error {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	st, err := w.cfg.Store.Remote.State()
	if err != nil {
		return err
	}
	fn(&st)
	return w.cfg.Store.Remote.SaveState(st)
}

func (w *Worker) available() bool { return w.cfg.Server != "" && w.cfg.Store != nil }

// active says whether the worker may talk to the server: paired and enabled.
func (w *Worker) active() bool {
	if !w.available() {
		return false
	}
	w.mu.Lock()
	dead := w.needsPairing
	w.mu.Unlock()
	if dead {
		return false
	}
	st := w.state()
	return st.DeviceID != "" && st.Enabled
}

// Status reports the connection.
func (w *Worker) Status() Status {
	s := Status{Available: w.available()}
	if !s.Available {
		s.State = "unavailable"
		return s
	}
	st := w.state()
	s.Paired, s.Enabled = st.DeviceID != "", st.Enabled
	s.DeviceID, s.RemoteWorkspaceName, s.LocalWorkspaceID, s.LastError = st.DeviceID, st.RemoteWorkspaceName, st.LocalWorkspaceID, st.LastError
	if items, err := w.cfg.Store.Remote.Inbox(); err == nil {
		for _, it := range items {
			switch it.State {
			case domain.RemoteDone, domain.RemoteBlocked, domain.RemoteFailed, domain.RemoteCancelled, domain.RemoteIgnored:
			default:
				s.Pending++
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case !s.Paired:
		s.State = "unpaired"
	case !s.Enabled:
		s.State = "off"
	case w.needsPairing:
		s.State = "offline"
	case w.online:
		s.State, s.Since = "online", w.since
	case w.failing:
		s.State, s.Since = "offline", w.since
	default:
		s.State = "connecting"
	}
	return s
}

// markOK records a successful call.
func (w *Worker) markOK() {
	w.mu.Lock()
	was := w.online
	if !was {
		w.online, w.failing, w.since = true, false, time.Now()
	}
	w.mu.Unlock()
	if !was {
		_ = w.updateState(func(st *domain.RemoteState) { st.LastOKAt, st.LastError = time.Now().UTC(), "" })
		poke(w.manifestWake)
		w.changed()
	}
}

// markFail records a failed call and what to tell the user.
func (w *Worker) markFail(err error) {
	w.mu.Lock()
	first := !w.failing
	if first {
		w.failing, w.online, w.since = true, false, time.Now()
	}
	w.mu.Unlock()
	msg := err.Error()
	_ = w.updateState(func(st *domain.RemoteState) { st.LastError = msg })
	if first {
		w.changed()
	}
}

func (w *Worker) resetConnection() {
	w.mu.Lock()
	w.online, w.failing = false, false
	w.mu.Unlock()
}

// handleRevoked forgets the device after the server ended it.
func (w *Worker) handleRevoked() {
	if w.cfg.Creds != nil {
		if err := w.cfg.Creds.Delete(); err != nil {
			w.logErr("remote credentials delete", err)
		}
	}
	w.tr.SetSession("")
	_ = w.updateState(func(st *domain.RemoteState) { *st = domain.RemoteState{LastError: revokedMessage} })
	w.resetConnection()
	w.cancelPoll()
	w.changed()
}

func (w *Worker) cancelPoll() {
	w.mu.Lock()
	stop := w.pollStop
	w.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// isRevoked is true only when the server said the device is gone. A missing or unreadable
// credential is not: it never deletes anything.
func isRevoked(err error) bool { return errors.Is(err, ErrRevoked) }

// handleNeedsPairing stops the worker after the server rejected even a fresh token. The
// credentials stay (the cause may be on the server); polling resumes when the user pairs again.
func (w *Worker) handleNeedsPairing() {
	w.mu.Lock()
	w.needsPairing = true
	w.online, w.failing = false, false
	w.mu.Unlock()
	_ = w.updateState(func(st *domain.RemoteState) { st.LastError = "invalid_token" })
	w.cancelPoll()
	w.changed()
}

func (w *Worker) clearNeedsPairing() {
	w.mu.Lock()
	w.needsPairing = false
	w.mu.Unlock()
}

// wait sleeps on the clock; it returns false when ctx ended or, with interruptible, the poller was
// woken by a state change.
func (w *Worker) wait(ctx context.Context, d time.Duration, interruptible bool) bool {
	var wake chan struct{}
	if interruptible {
		wake = w.wake
	}
	select {
	case <-ctx.Done():
		return false
	case <-w.clk.After(d):
		return true
	case <-wake:
		return true
	}
}

func (w *Worker) pollLoop(ctx context.Context) {
	attempt := 0
	for ctx.Err() == nil {
		if !w.active() {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			attempt = 0
			continue
		}
		select { // a stale wake from before this poll must not cut a backoff short
		case <-w.wake:
		default:
		}
		pctx, cancel := context.WithCancel(ctx)
		w.mu.Lock()
		w.pollStop = cancel
		w.mu.Unlock()
		err := w.pollOnce(pctx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			attempt = 0
			w.markOK()
			continue
		}
		if errors.Is(err, context.Canceled) {
			continue // paused or unpaired while polling
		}
		if isRevoked(err) {
			w.handleRevoked()
			attempt = 0
			continue
		}
		if errors.Is(err, ErrNeedsPairing) {
			w.handleNeedsPairing()
			attempt = 0
			continue
		}
		w.markFail(err)
		var ae *APIError
		var after time.Duration
		if errors.As(err, &ae) {
			after = ae.RetryAfter
		}
		w.logErr("remote poll", err)
		d := w.bo.Delay(attempt, after)
		attempt++
		if !w.wait(ctx, d, true) {
			return
		}
	}
}

// pollOnce acks what is still unacked, then polls once and stores and acks an item that arrived.
func (w *Worker) pollOnce(ctx context.Context) error {
	if err := w.ackPending(ctx); err != nil {
		return err
	}
	item, err := w.tr.Poll(ctx, pollWait)
	if err != nil || item == nil {
		return err
	}
	st := w.state()
	// A target is kept as it came: a wrong one is refused, never replaced by the default.
	target := item.TargetWorkspaceID
	if target == "" {
		target = st.LocalWorkspaceID
	}
	row := &domain.RemoteInboxItem{
		ItemID: item.ItemID, Kind: item.Kind, RemoteRequestID: item.RequestID, LeaseID: item.LeaseID,
		LocalWorkspaceID: target, Text: item.Text, Attachments: item.Attachments, State: domain.RemoteReceived,
	}
	if row.Kind == domain.RemoteKindApproval {
		row.Text = item.ApprovalID + "\n" + item.Decision + "\n" + item.ParamsHash
	}
	// Commit first; only then tell the server it may forget the item.
	if err := w.cfg.Store.Tx(func(tx *store.Store) error {
		_, err := tx.Remote.InsertInbox(row)
		return err
	}); err != nil {
		return err
	}
	w.mu.Lock()
	delete(w.lostLease, item.ItemID)
	w.mu.Unlock()
	poke(w.procWake)
	return w.ackItem(ctx, item.ItemID, item.LeaseID)
}

// ackItem acknowledges one stored item and records the outcome on its row.
func (w *Worker) ackItem(ctx context.Context, itemID, leaseID string) error {
	_, err := w.tr.Ack(ctx, itemID, leaseID)
	switch {
	case err == nil:
		return w.markAcked(itemID, "")
	case IsCode(err, "lease_lost"):
		// The item comes again with a new lease; its row stays.
		w.mu.Lock()
		w.lostLease[itemID] = true
		w.mu.Unlock()
		return nil
	case IsCode(err, "request_cancelled"):
		return w.markAcked(itemID, domain.RemoteCancelled)
	}
	return err
}

func (w *Worker) markAcked(itemID, newState string) error {
	return w.cfg.Store.Tx(func(tx *store.Store) error {
		it, err := tx.Remote.InboxItem(itemID)
		if err != nil {
			return err
		}
		it.AckedAt = time.Now().UTC()
		if newState != "" {
			it.State = newState
		}
		return tx.Remote.UpdateInbox(&it)
	})
}

// ackPending retries the acks that failed earlier, before the next poll.
func (w *Worker) ackPending(ctx context.Context) error {
	items, err := w.cfg.Store.Remote.Inbox()
	if err != nil {
		return err
	}
	for _, it := range items {
		if !it.AckedAt.IsZero() || it.State == domain.RemoteCancelled {
			continue
		}
		w.mu.Lock()
		lost := w.lostLease[it.ItemID]
		w.mu.Unlock()
		if lost {
			continue
		}
		if err := w.ackItem(ctx, it.ItemID, it.LeaseID); err != nil {
			return err
		}
	}
	return nil
}

// processLoop hands received items to Process: one at a time and oldest first inside a workspace,
// so a planner that is slow to start holds up its own workspace only. An item Process leaves in
// state received is not offered again until the next start.
func (w *Worker) processLoop(ctx context.Context) {
	tried := map[string]bool{}
	var mu sync.Mutex
	// waiting has a key for each workspace with a goroutine working through its items.
	waiting := map[string][]string{}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.procWake:
		}
		if w.cfg.Process == nil {
			continue
		}
		items, err := w.cfg.Store.Remote.Inbox(domain.RemoteReceived)
		if err != nil {
			w.logErr("remote inbox", err)
			continue
		}
		for _, it := range items {
			if tried[it.ItemID] {
				continue
			}
			tried[it.ItemID] = true
			lane := w.lane(it)
			mu.Lock()
			_, busy := waiting[lane]
			waiting[lane] = append(waiting[lane], it.ItemID)
			mu.Unlock()
			if busy {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						w.cfg.Log.Panic("remote worker", r)
					}
				}()
				for ctx.Err() == nil {
					mu.Lock()
					q := waiting[lane]
					if len(q) == 0 {
						delete(waiting, lane)
						mu.Unlock()
						return
					}
					id := q[0]
					waiting[lane] = q[1:]
					mu.Unlock()
					w.process(ctx, id)
				}
			}()
		}
	}
}

// lane is the workspace whose order an item belongs to. A cancel or an approval goes with its
// request, wherever it says it is for.
func (w *Worker) lane(it domain.RemoteInboxItem) string {
	if it.Kind != domain.RemoteKindRequest {
		if req, err := w.cfg.Store.Remote.RequestItem(it.RemoteRequestID); err == nil {
			return req.LocalWorkspaceID
		}
	}
	return it.LocalWorkspaceID
}

// process hands one item over if it still waits for that.
func (w *Worker) process(ctx context.Context, itemID string) {
	it, err := w.cfg.Store.Remote.InboxItem(itemID)
	if err != nil {
		w.logErr("remote inbox", err)
		return
	}
	if it.State != domain.RemoteReceived {
		return
	}
	w.cfg.Process(ctx, it)
	w.changed()
}

// Emit queues an event about an inbox item for the phone. The outbox sender delivers it, retrying
// until the server accepts it. When the item's workspace is not shared, nothing of it is queued: the
// request is ended instead.
func (w *Worker) Emit(itemID, kind, text string, fileIDs []string) error {
	_, err := w.emit(itemID, kind, text, fileIDs)
	return err
}

// emit is Emit that also says whether the event itself was queued.
func (w *Worker) emit(itemID, kind, text string, fileIDs []string) (bool, error) {
	row, err := w.cfg.Store.Remote.InboxItem(itemID)
	if err != nil {
		return false, err
	}
	// "cancelled" only says that the work never started.
	if kind != "cancelled" && w.check(row.LocalWorkspaceID) != nil {
		return false, w.refuse(itemID, false)
	}
	ev := &domain.RemoteEvent{Kind: kind, Text: text, FileIDs: fileIDs}
	if err := w.cfg.Store.Tx(func(tx *store.Store) error { return tx.Remote.EnqueueEvent(itemID, ev) }); err != nil {
		return false, err
	}
	poke(w.emitWake)
	return true, nil
}

func (w *Worker) outboxLoop(ctx context.Context) {
	for {
		if w.active() {
			w.sendDue(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-w.emitWake:
		case <-w.clk.After(outboxTick):
		}
	}
}

// sendDue sends the events whose time has come, grouped by request.
func (w *Worker) sendDue(ctx context.Context) {
	for ctx.Err() == nil {
		due, err := w.cfg.Store.Remote.DueEvents(w.clk.Now(), outboxBatch)
		if err != nil {
			w.logErr("remote outbox", err)
			return
		}
		if len(due) == 0 {
			return
		}
		due, progressed, err := w.holdBack(due)
		if err != nil {
			w.logErr("remote outbox", err)
			return
		}
		hide, err := w.redactor()
		if err != nil {
			w.logErr("remote outbox", err)
			return // everything stays queued
		}
		groups := map[string][]domain.RemoteEvent{}
		var order []string
		for _, e := range due {
			if _, ok := groups[e.RemoteRequestID]; !ok {
				order = append(order, e.RemoteRequestID)
			}
			groups[e.RemoteRequestID] = append(groups[e.RemoteRequestID], e)
		}
		for _, req := range order {
			evs := groups[req]
			out := make([]Event, len(evs))
			for i, e := range evs {
				out[i] = Event{EventID: e.EventID, Kind: e.Kind, Text: e.Text, Sequence: e.Sequence, CreatedAt: e.CreatedAt, FileIDs: e.FileIDs}
				if a := e.Approval; a != nil {
					out[i].Approval = &EventApproval{ApprovalID: a.ApprovalID, Operation: a.Operation, Params: a.Params, ExpiresInSeconds: a.ExpiresInSeconds}
				}
			}
			for i := range out {
				out[i] = outgoing(out[i], hide)
			}
			accepted, err := w.tr.PostEvents(ctx, req, out)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				w.markOK()
				if err := w.cfg.Store.Remote.DeleteEvents(accepted...); err != nil {
					w.logErr("remote outbox delete", err)
					return
				}
				if len(accepted) > 0 {
					progressed = true
				}
				w.retryUnaccepted(evs, accepted)
				continue
			}
			if isRevoked(err) {
				w.handleRevoked()
				return
			}
			if errors.Is(err, ErrNeedsPairing) {
				w.handleNeedsPairing()
				return
			}
			var ae *APIError
			if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 && ae.Status != http.StatusUnauthorized && ae.Status != http.StatusRequestTimeout && ae.Status != http.StatusTooManyRequests {
				ids := make([]string, len(evs))
				for i, e := range evs {
					ids[i] = e.EventID
				}
				_ = w.cfg.Store.Remote.DeleteEvents(ids...)
				code := ae.Code
				_ = w.updateState(func(st *domain.RemoteState) { st.LastError = "An update was refused by the server (" + code + ")." })
				w.changed()
				progressed = true
				continue
			}
			w.markFail(err)
			var after time.Duration
			if ae != nil {
				after = ae.RetryAfter
			}
			w.scheduleRetry(evs, err.Error(), after)
			return // the rest waits for the next tick
		}
		if !progressed {
			return
		}
	}
}

func (w *Worker) retryUnaccepted(evs []domain.RemoteEvent, accepted []string) {
	got := map[string]bool{}
	for _, id := range accepted {
		got[id] = true
	}
	var left []domain.RemoteEvent
	for _, e := range evs {
		if !got[e.EventID] {
			left = append(left, e)
		}
	}
	if len(left) > 0 {
		w.scheduleRetry(left, "the server did not accept the update", 0)
	}
}

func (w *Worker) scheduleRetry(evs []domain.RemoteEvent, lastErr string, retryAfter time.Duration) {
	for _, e := range evs {
		next := w.clk.Now().Add(w.bo.Delay(e.Attempts, retryAfter))
		if err := w.cfg.Store.Remote.RetryEvent(e.EventID, e.Attempts+1, next, lastErr); err != nil {
			w.logErr("remote outbox retry", err)
		}
	}
}

func (w *Worker) heartbeatLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.clk.After(w.cfg.HeartbeatEvery):
		}
		w.mu.Lock()
		on := w.online
		w.mu.Unlock()
		if !on || !w.active() {
			continue
		}
		if err := w.tr.Heartbeat(ctx, w.cfg.Version, w.cfg.PlannerRunning != nil && w.cfg.PlannerRunning()); err != nil {
			if isRevoked(err) {
				w.handleRevoked()
			} else if errors.Is(err, ErrNeedsPairing) {
				w.handleNeedsPairing()
			} else if ctx.Err() == nil {
				w.logErr("remote heartbeat", err)
			}
		}
	}
}

// Pair trades a pairing code for a device, saves the credentials, and starts polling. Requests land
// in localWorkspaceID, a workspace that must exist.
func (w *Worker) Pair(ctx context.Context, code, localWorkspaceID string) (Status, error) {
	if !w.available() {
		return w.Status(), errors.New(unavailableReason)
	}
	w.mu.Lock()
	dead := w.needsPairing
	w.mu.Unlock()
	if st := w.state(); st.DeviceID != "" && !dead {
		return w.Status(), errors.New("this Hadron is already paired; disconnect it first")
	}
	if _, err := w.cfg.Store.Workspaces.Get(localWorkspaceID); err != nil {
		return w.Status(), errors.New("choose the workspace that takes remote requests")
	}
	name := w.cfg.DeviceName
	if name == "" {
		name = hostName()
	}
	// A host name can hold a workspace's name too.
	hide, err := w.redactor()
	if err != nil {
		return w.Status(), errors.New("the workspace settings cannot be read; try again")
	}
	name = hide(name)
	res, err := w.tr.Pair(ctx, code, name, w.cfg.Version, "darwin/arm64")
	if err != nil {
		return w.Status(), err
	}
	// The credentials first: without them the device would be lost on a restart.
	if err := w.cfg.Creds.Save(Credentials{DeviceID: res.DeviceID, RefreshToken: res.RefreshToken, Server: w.cfg.Server}); err != nil {
		w.tr.SetSession("")
		return w.Status(), err
	}
	if err := w.updateState(func(st *domain.RemoteState) {
		*st = domain.RemoteState{Enabled: true, DeviceID: res.DeviceID, RemoteWorkspaceID: res.WorkspaceID, RemoteWorkspaceName: res.WorkspaceName,
			LocalWorkspaceID: localWorkspaceID, PairedAt: time.Now().UTC()}
	}); err != nil {
		return w.Status(), err
	}
	w.clearNeedsPairing()
	w.resetConnection()
	poke(w.wake)
	w.changed()
	return w.Status(), nil
}

// Unpair revokes the device on the server (best effort: an unreachable server does not keep the
// user paired), deletes the credentials and clears the state.
func (w *Worker) Unpair(ctx context.Context) (Status, error) {
	if !w.available() {
		return w.Status(), errors.New(unavailableReason)
	}
	if st := w.state(); st.DeviceID == "" {
		return w.Status(), nil
	}
	w.cancelPoll()
	if err := w.tr.Revoke(ctx); err != nil && !isRevoked(err) {
		w.logErr("remote revoke", err)
	}
	if w.cfg.Creds != nil {
		if err := w.cfg.Creds.Delete(); err != nil {
			return w.Status(), err
		}
	}
	w.tr.SetSession("")
	if err := w.updateState(func(st *domain.RemoteState) { *st = domain.RemoteState{} }); err != nil {
		return w.Status(), err
	}
	w.clearNeedsPairing()
	w.resetConnection()
	w.cancelPoll()
	w.changed()
	return w.Status(), nil
}

// SetEnabled turns polling on or off for a paired Hadron.
func (w *Worker) SetEnabled(on bool) (Status, error) {
	if !w.available() {
		return w.Status(), errors.New(unavailableReason)
	}
	if st := w.state(); st.DeviceID == "" {
		return w.Status(), ErrNotPaired
	}
	if err := w.updateState(func(st *domain.RemoteState) { st.Enabled = on }); err != nil {
		return w.Status(), err
	}
	w.resetConnection()
	if on {
		w.clearNeedsPairing()
		poke(w.wake)
	} else {
		w.cancelPoll()
	}
	w.changed()
	return w.Status(), nil
}

// hostName is the device name when the caller gave none: the host name without ".local".
func hostName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "Mac"
	}
	for _, suffix := range []string{".local", ".lan"} {
		if len(h) > len(suffix) && h[len(h)-len(suffix):] == suffix {
			return h[:len(h)-len(suffix)]
		}
	}
	return h
}
