package remote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/GabiHert/hadron/internal/share"
)

// The server's limits, in characters and, for params, bytes of JSON.
const (
	maxEventText = 8000
	maxOperation = 200
	maxParams    = 16 << 10
)

// Everything free-form that leaves goes through this file, at the last step before it is sent, so
// that a workspace hidden after something was queued is still covered. Only the copy that leaves
// changes. When the names cannot be read the caller sends nothing.
func (w *Worker) redactor() (func(string) string, error) {
	return (&share.Service{Store: w.cfg.Store}).Redactor()
}

// outgoing hides names in an event about to be sent and keeps it within the server's limits.
func outgoing(e Event, hide func(string) string) Event {
	e.Text = cut(hide(e.Text), maxEventText)
	if e.Approval != nil {
		a := *e.Approval
		a.Operation = cut(hide(a.Operation), maxOperation)
		a.Params = hideParams(a.Params, hide)
		e.Approval = &a
	}
	return e
}

// hideParams hides names in every key and string of an approval's params. They come back as they
// were when nothing matched.
func hideParams(raw json.RawMessage, hide func(string) string) json.RawMessage {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return json.RawMessage(`{}`) // unreadable, so it cannot be checked
	}
	changed := false
	var walk func(any) any
	str := func(s string) string {
		out := hide(s)
		changed = changed || out != s
		return out
	}
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return str(x)
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out := map[string]any{}
			var renamed []string
			for _, k := range keys {
				if str(k) == k {
					out[k] = walk(x[k])
				} else {
					renamed = append(renamed, k)
				}
			}
			// Two keys that become the same one stay two.
			for _, k := range renamed {
				name := hide(k)
				for n := 2; ; n++ {
					if _, taken := out[name]; !taken {
						break
					}
					name = fmt.Sprintf("%s %d", hide(k), n)
				}
				out[name] = walk(x[k])
			}
			return out
		}
		return v
	}
	v = walk(v)
	if !changed {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil || len(b) > maxParams {
		return json.RawMessage(`{"note":"too long to show"}`)
	}
	return b
}

// outgoingName hides names in an uploaded file's name. It stays a safe name with its extension.
func outgoingName(name string, hide func(string) string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	out := hide(stem) + ext
	// A dot can join a name's words, so a name may run into what looks like the extension. An
	// extension that is a name by itself is left as the file type it is.
	if whole := hide(name); ext != "" && hide(ext[1:]) == ext[1:] && whole != hide(stem)+ext {
		out = whole
	}
	if out == name {
		return name
	}
	return safeName(out)
}

// outgoingManifest hides names in the text this Hadron does not write itself, and in the summaries
// built from it. A shared workspace's name is published as it is. An entry whose workspace stopped
// being shared since the manifest was built is left out.
func (w *Worker) outgoingManifest(m Manifest) (Manifest, error) {
	hide, err := w.redactor()
	if err != nil {
		return Manifest{}, err
	}
	list, err := (&share.Service{Store: w.cfg.Store}).Shared()
	if err != nil {
		return Manifest{}, err
	}
	shared := map[string]bool{}
	for _, ws := range list {
		shared[ws.ID] = true
	}
	m.Summary = cut(hide(m.Summary), manifestSummaryMax)
	integ := append([]IntegrationCap{}, m.Capabilities.Integrations...)
	for i := range integ {
		integ[i].Name = hide(integ[i].Name)
	}
	m.Capabilities.Integrations = integ
	caps := []WorkspaceCap{}
	for _, c := range m.Capabilities.Workspaces {
		if shared[c.ID] {
			c.Summary = cut(hide(c.Summary), manifestWorkspaceSummaryMax)
			caps = append(caps, c)
		}
	}
	m.Capabilities.Workspaces = caps
	return m, nil
}
