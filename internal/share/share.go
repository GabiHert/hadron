// Package share says which workspaces another surface may see and act on. Every workspace that is
// not archived is shared until the user hides it. The package knows nothing about who asks.
package share

import (
	"errors"

	"github.com/GabiHert/hadron/internal/store"
)

// Workspace is one shared workspace, as another surface may see it.
type Workspace struct{ ID, Name string }

// ErrNotShared refuses a workspace. It never carries an id or a name.
var ErrNotShared = errors.New("that workspace is not available")

// Service answers from the store every time, so a change takes effect at once.
type Service struct{ Store *store.Store }

// Shared lists the workspaces that are neither archived nor hidden, in board order. On an error it
// lists nothing.
func (s *Service) Shared() ([]Workspace, error) {
	all, err := s.Store.Workspaces.List(false)
	if err != nil {
		return nil, err
	}
	hidden, err := s.Store.Workspaces.HiddenIDs()
	if err != nil {
		return nil, err
	}
	out := []Workspace{}
	for _, w := range all {
		if !hidden[w.ID] {
			out = append(out, Workspace{ID: w.ID, Name: w.Name})
		}
	}
	return out, nil
}

// Check returns nil when the workspace is shared, else ErrNotShared: for a hidden, archived or
// unknown one, for "", and when the store cannot be read.
func (s *Service) Check(id string) error {
	if id == "" {
		return ErrNotShared
	}
	w, err := s.Store.Workspaces.Get(id)
	if err != nil || w.Archived {
		return ErrNotShared
	}
	if hidden, err := s.Store.Workspaces.IsHidden(id); err != nil || hidden {
		return ErrNotShared
	}
	return nil
}

// IsHidden says whether the user hid the workspace.
func (s *Service) IsHidden(id string) (bool, error) { return s.Store.Workspaces.IsHidden(id) }

// SetHidden hides or shows a workspace. The setting stays until it is changed or the workspace is
// deleted.
func (s *Service) SetHidden(id string, hidden bool) error {
	return s.Store.Workspaces.SetHidden(id, hidden)
}
