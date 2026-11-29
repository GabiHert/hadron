package notifications

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

// Permission values.
const (
	PermAllowed       = "allowed"
	PermDenied        = "denied"
	PermNotDetermined = "not_determined"
	PermUnavailable   = "unavailable"
)

// Status is what macOS allows Hadron.
type Status struct {
	// Permission is allowed, denied, not_determined (macOS has not asked yet) or unavailable
	// (not running as Hadron.app).
	Permission string `json:"permission"`
	// AlertStyle is none (allowed, but banners and alerts are switched off), banner or alert.
	AlertStyle string `json:"alert_style,omitempty"`
}

// Shows says whether a notification would appear on screen.
func (s Status) Shows() bool { return s.Permission == PermAllowed && s.AlertStyle != "none" }

// BundleID is the release's bundle identifier; a demo build (make demo) has its own.
const BundleID = "tech.bhlabs.hadron"

var bundleIDRe = regexp.MustCompile(`<key>CFBundleIdentifier</key>\s*<string>([^<]+)</string>`)

// RunningBundleID is the identifier of the bundle this binary runs in, read from its Info.plist,
// or BundleID when it does not run from a bundle.
func RunningBundleID() string {
	exe, err := os.Executable()
	if err != nil {
		return BundleID
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "..", "Info.plist"))
	if err != nil {
		return BundleID
	}
	if m := bundleIDRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return BundleID
}

// OpenSystemSettings opens Hadron's page in System Settings, Notifications.
func OpenSystemSettings() error {
	return exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id="+RunningBundleID()).Run()
}
