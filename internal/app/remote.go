package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/run"
	"github.com/GabiHert/hadron/internal/share"
)

// stopRemoteWait is how long shutdown waits for the remote worker to stop.
const stopRemoteWait = 5 * time.Second

// newRemote builds the remote worker and its planner gateway. The worker stays idle until Hadron
// is paired; without a server URL in the build it reports itself unavailable.
func (a *App) newRemote() {
	planner := &remote.SessionsPlanner{Sessions: a.sess, Store: a.st, Invoke: a.invokeAsUser}
	a.remotePlanner = planner
	a.remote = remote.New(remote.Config{
		Store: a.st, Home: run.Home(), Server: remote.ServerURL(),
		Creds: remote.NewCredentialStore(run.Home()), Clock: remote.RealClock{},
		Version: run.Version, DeviceName: hostName(), Log: a.log,
		OnChange: func() {
			a.emit(actions.EventChanged, actions.ChangedEvent{Entities: []string{actions.EntityRemote}})
		},
		Manifest:       a.remoteManifest,
		PlannerRunning: a.remotePlannerRunning,
		Process:        func(ctx context.Context, it domain.RemoteInboxItem) { a.remoteGW.Process(ctx, it) },
	})
	a.remoteGW = &remote.Gateway{Store: a.st, Planner: planner, Invoke: a.invokeAsUser, Worker: a.remote}
}

// remotePlannerRunning is what the heartbeat reports: whether the default workspace's planner runs,
// and false when that workspace is not shared.
func (a *App) remotePlannerRunning() bool {
	st, err := a.st.Remote.State()
	return err == nil && (&share.Service{Store: a.st}).Check(st.LocalWorkspaceID) == nil && a.remotePlanner.Running(st.LocalWorkspaceID)
}

// invokeAsUser runs an action as the user. The worker acts as the user who paired it, never as an
// MCP actor.
func (a *App) invokeAsUser(ctx context.Context, name, args string) (string, error) {
	return a.reg.Invoke(ctx, actions.You, name, args)
}

// remoteManifest describes this Hadron for the phone: the actions, and the workspaces that are
// shared. The integrations and the planner state at the top are those of the workspace that takes
// requests with no target, and describe nothing when it is not shared. When the hide setting cannot
// be read there is no manifest, so nothing new is published.
func (a *App) remoteManifest(ctx context.Context) (remote.Manifest, error) {
	st, err := a.st.Remote.State()
	if err != nil {
		return remote.Manifest{}, err
	}
	shared, err := (&share.Service{Store: a.st}).Shared()
	if err != nil {
		return remote.Manifest{}, err
	}
	var names []string
	for _, info := range a.reg.Infos() {
		names = append(names, info.Name)
	}
	var integ []remote.IntegrationCap
	var list []remote.ManifestWorkspace
	running := false
	for _, ws := range shared {
		w := remote.ManifestWorkspace{ID: ws.ID, Name: ws.Name, Default: ws.ID == st.LocalWorkspaceID,
			PlannerRunning: a.remotePlanner.Running(ws.ID), Integrations: a.remoteIntegrations(ctx, ws.ID)}
		if w.Default {
			running, integ = w.PlannerRunning, w.Integrations
		}
		list = append(list, w)
	}
	return remote.BuildManifest(run.Version, running, names, integ, list), nil
}

// remoteIntegrations lists a workspace's integrations; none when they cannot be read.
func (a *App) remoteIntegrations(ctx context.Context, workspaceID string) []remote.IntegrationCap {
	out, err := a.invokeAsUser(ctx, "integration_list", `{"workspace_id":`+quote(workspaceID)+`}`)
	if err != nil {
		return nil
	}
	var views []actions.ScriptView
	if json.Unmarshal([]byte(out), &views) != nil {
		return nil
	}
	var integ []remote.IntegrationCap
	for _, v := range views {
		integ = append(integ, remote.IntegrationCap{Name: v.Name, Status: v.Status, UsedHere: v.UsedHere})
	}
	return integ
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// startRemote runs the worker until ctx ends.
func (a *App) startRemote(ctx context.Context) {
	done := make(chan struct{})
	a.mu.Lock()
	a.remoteDone = done
	a.mu.Unlock()
	go func() {
		defer close(done)
		a.remote.Run(ctx)
	}()
}

// stopRemote waits for the worker to stop after its context was cancelled, at most five seconds.
// It returns at once when the worker never started.
func (a *App) stopRemote() {
	a.mu.Lock()
	done := a.remoteDone
	a.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(stopRemoteWait):
		a.log.Warn("remote worker did not stop in time")
	}
}

// hostName is the name the phone shows for this Mac: the host name without ".local".
func hostName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "Mac"
	}
	if t := strings.TrimSuffix(h, ".local"); t != "" {
		return t
	}
	return "Mac"
}
