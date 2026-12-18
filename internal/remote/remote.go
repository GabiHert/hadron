// Package remote lets Hadron take requests from a phone through a mailbox server. Hadron opens no
// port: it long-polls the server over HTTPS, keeps what it receives in SQLite, and sends events
// back. This file holds the server address; the other files hold the credentials, the HTTP
// transport and the worker.
package remote

import (
	"net/url"
	"os"
	"strings"
)

// DefaultServer is the mailbox address of a release build, set at link time:
//
//	-ldflags "-X github.com/GabiHert/hadron/internal/remote.DefaultServer=https://..."
//
// A source build leaves it empty, and remote requests are unavailable.
var DefaultServer = ""

// ServerURL returns HADRON_REMOTE_SERVER when it is set, else DefaultServer, reduced to scheme and
// host. It returns "" when neither is set or the address is not valid: https, or http for the
// loopback hosts 127.0.0.1 and localhost (tests).
func ServerURL() string {
	raw := strings.TrimSpace(os.Getenv("HADRON_REMOTE_SERVER"))
	if raw == "" {
		raw = strings.TrimSpace(DefaultServer)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return ""
	}
	switch u.Scheme {
	case "https":
	case "http":
		if h := u.Hostname(); h != "127.0.0.1" && h != "localhost" {
			return ""
		}
	default:
		return ""
	}
	return u.Scheme + "://" + u.Host
}
