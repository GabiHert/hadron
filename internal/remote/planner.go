package remote

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/sessions"
	"github.com/GabiHert/hadron/internal/store"
)

// InvokeFunc runs an action as the user. The app binds it to the registry with actions.You; this
// package never imports actions.
type InvokeFunc func(ctx context.Context, name, argsJSON string) (string, error)

// Planner makes sure a workspace's planner runs and is ready for a typed line.
type Planner interface {
	Ensure(ctx context.Context, workspaceID string) error
}

// DefaultReadyTimeout bounds how long Ensure waits for a planner to start and show its prompt.
const DefaultReadyTimeout = 90 * time.Second

// SessionsPlanner starts the planner through the planner_start action and waits for its prompt.
type SessionsPlanner struct {
	Sessions *sessions.Service
	Store    *store.Store
	Invoke   InvokeFunc
	// ReadyTimeout bounds the whole of Ensure; zero means 90 s.
	ReadyTimeout time.Duration
}

// Running reports whether the workspace's planner has a live process.
func (p *SessionsPlanner) Running(workspaceID string) bool {
	if p == nil || p.Sessions == nil || p.Store == nil || workspaceID == "" {
		return false
	}
	t, err := p.Sessions.Find(p.Store, workspaceID, "")
	return err == nil && t.Live != nil
}

// Ensure starts the planner of workspaceID when it does not run, then waits until it is ready.
func (p *SessionsPlanner) Ensure(ctx context.Context, workspaceID string) error {
	timeout := p.ReadyTimeout
	if timeout <= 0 {
		timeout = DefaultReadyTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	find := func() (sessions.Target, error) {
		t, err := p.Sessions.Find(p.Store, workspaceID, "")
		if errors.Is(err, sessions.ErrNoSession) {
			return sessions.Target{}, nil
		}
		return t, err
	}
	t, err := find()
	if err != nil {
		return err
	}
	if t.Live == nil {
		if _, err := p.Invoke(ctx, "planner_start", fmt.Sprintf(`{"workspace_id":%q}`, workspaceID)); err != nil && !strings.Contains(err.Error(), "already") {
			return err
		}
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			if t, err = find(); err != nil {
				return err
			}
			if t.Live != nil {
				break
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("it did not start within %s", timeout)
			case <-tick.C:
			}
		}
	}
	if err := p.Sessions.WaitReady(ctx, t.Row, t.Live); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("it was not ready within %s", timeout)
		}
		return err
	}
	return nil
}
