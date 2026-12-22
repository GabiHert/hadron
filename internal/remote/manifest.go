package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
)

const (
	manifestCheckEvery = time.Minute
	manifestRepublish  = 30 * time.Minute
	manifestSummaryMax = 1500
	// The limits of the per-workspace list.
	manifestWorkspacesMax       = 100
	manifestWorkspaceNameMax    = 80
	manifestWorkspaceSummaryMax = 600
)

// Manifest tells the phone what this Hadron can do.
type Manifest struct {
	Version      int64        `json:"version"`
	GeneratedAt  time.Time    `json:"generated_at"`
	Summary      string       `json:"summary"`
	Capabilities ManifestCaps `json:"capabilities"`
}

// ManifestCaps is the part of the manifest the hash covers.
type ManifestCaps struct {
	HadronVersion  string           `json:"hadron_version"`
	PlannerRunning bool             `json:"planner_running"`
	Actions        []string         `json:"actions"`
	Integrations   []IntegrationCap `json:"integrations"`
	// Workspaces are the shared ones. An empty list says "targets are understood, nothing is
	// shared", so it is never left out.
	Workspaces []WorkspaceCap `json:"workspaces"`
}

// WorkspaceCap is one shared workspace as the server sees it.
type WorkspaceCap struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Summary string `json:"summary"`
}

// ManifestWorkspace is what a WorkspaceCap is built from. Pass shared workspaces only, in board
// order; Default marks the one chosen at pairing.
type ManifestWorkspace struct {
	ID, Name       string
	Default        bool
	PlannerRunning bool
	Integrations   []IntegrationCap
}

// IntegrationCap is one integration of the paired workspace.
type IntegrationCap struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	UsedHere bool   `json:"used_here"`
}

// BuildManifest describes this Hadron. Actions and integrations are sorted, so the same Hadron
// always has the same hash. plannerRunning and integ describe the default workspace, and are false
// and nil when it is not shared.
func BuildManifest(version string, plannerRunning bool, actions []string, integ []IntegrationCap, workspaces []ManifestWorkspace) Manifest {
	acts := append([]string{}, actions...)
	sort.Strings(acts)
	ints := append([]IntegrationCap{}, integ...)
	sort.Slice(ints, func(i, j int) bool { return ints[i].Name < ints[j].Name })
	now := time.Now().UTC()
	return Manifest{
		Version: now.UnixMilli(), GeneratedAt: now,
		Summary:      manifestSummary(version, plannerRunning, acts, ints),
		Capabilities: ManifestCaps{HadronVersion: version, PlannerRunning: plannerRunning, Actions: acts, Integrations: ints, Workspaces: workspaceCaps(workspaces)},
	}
}

// workspaceCaps applies the limits. When the list is cut, the default stays in it.
func workspaceCaps(list []ManifestWorkspace) []WorkspaceCap {
	if len(list) > manifestWorkspacesMax {
		kept := append([]ManifestWorkspace{}, list[:manifestWorkspacesMax]...)
		for _, w := range list[manifestWorkspacesMax:] {
			if w.Default {
				kept[manifestWorkspacesMax-1] = w
			}
		}
		list = kept
	}
	out := []WorkspaceCap{}
	for _, w := range list {
		ints := append([]IntegrationCap{}, w.Integrations...)
		sort.Slice(ints, func(i, j int) bool { return ints[i].Name < ints[j].Name })
		summary := fmt.Sprintf("Planner: %s. Integrations on here: %s.", plannerWord(w.PlannerRunning), integrationsOn(ints))
		out = append(out, WorkspaceCap{ID: w.ID, Name: cut(w.Name, manifestWorkspaceNameMax), Default: w.Default, Summary: cut(summary, manifestWorkspaceSummaryMax)})
	}
	return out
}

// cut keeps at most max characters.
func cut(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

func plannerWord(running bool) string {
	if running {
		return "running"
	}
	return "stopped"
}

// integrationsOn names the integrations that are approved and switched on.
func integrationsOn(integ []IntegrationCap) string {
	var on []string
	for _, i := range integ {
		if i.UsedHere && i.Status == "enabled" {
			on = append(on, i.Name)
		}
	}
	if len(on) == 0 {
		return "none"
	}
	return strings.Join(on, ", ")
}

func manifestSummary(version string, running bool, actions []string, integ []IntegrationCap) string {
	counts := map[string]int{}
	for _, a := range actions {
		prefix, _, _ := strings.Cut(a, "_")
		counts[prefix]++
	}
	prefixes := make([]string, 0, len(counts))
	for p := range counts {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	groups := make([]string, len(prefixes))
	for i, p := range prefixes {
		groups[i] = fmt.Sprintf("%s (%d)", p, counts[p])
	}
	s := fmt.Sprintf("Hadron %s. Planner: %s. Integrations on here: %s. Action groups: %s. %d actions in all.", version, plannerWord(running), integrationsOn(integ), strings.Join(groups, ", "), len(actions))
	return cut(s, manifestSummaryMax)
}

// Hash is the SHA-256 (hex) of the JSON of the capabilities.
func (m Manifest) Hash() string {
	b, _ := json.Marshal(m.Capabilities)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// RefreshManifest asks for a check of the manifest now, after something in it changed. A request
// made while one is being published is kept; while offline, the next connection publishes.
func (w *Worker) RefreshManifest() { poke(w.manifestWake) }

// manifestLoop publishes the manifest when the worker first connects, when its hash changes
// (checked every minute, or at once after RefreshManifest) and every 30 minutes.
func (w *Worker) manifestLoop(ctx context.Context) {
	if w.cfg.Manifest == nil {
		return
	}
	tick := w.clk.After(manifestCheckEvery)
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.manifestWake:
		case <-tick:
			tick = w.clk.After(manifestCheckEvery)
		}
		w.publishManifest(ctx)
	}
}

func (w *Worker) publishManifest(ctx context.Context) {
	w.mu.Lock()
	on := w.online
	w.mu.Unlock()
	if !on || !w.active() {
		return
	}
	m, err := w.cfg.Manifest(ctx)
	if err != nil {
		w.logErr("remote manifest", err)
		return
	}
	// Before the hash, so a change in what is hidden publishes again.
	if m, err = w.outgoingManifest(m); err != nil {
		w.logErr("remote manifest", err)
		return
	}
	hash := m.Hash()
	st := w.state()
	now := w.clk.Now()
	if st.ManifestHash == hash && !st.ManifestPublishedAt.IsZero() && now.Sub(st.ManifestPublishedAt) < manifestRepublish {
		return
	}
	if m.Version <= w.lastManifest {
		m.Version = w.lastManifest + 1
	}
	err = w.tr.PutManifest(ctx, m)
	switch {
	case err == nil:
		w.lastManifest = m.Version
	case IsCode(err, "stale_manifest"):
		// The server has a newer one; trying again with the same content would not help.
	case isRevoked(err):
		w.handleRevoked()
		return
	case errors.Is(err, ErrNeedsPairing):
		w.handleNeedsPairing()
		return
	default:
		if ctx.Err() == nil {
			w.logErr("remote manifest", err)
		}
		return // retried at the next tick
	}
	_ = w.updateState(func(s *domain.RemoteState) { s.ManifestHash, s.ManifestPublishedAt = hash, now.UTC() })
}
