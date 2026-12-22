package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/GabiHert/hadron/internal/domain"
)

// MaxFileBytes is the largest file that travels either way: 25 MiB.
const MaxFileBytes = 25 << 20

var requestIDPattern = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// filesDir is where a request's attached files live.
func filesDir(home, requestID string) string {
	return filepath.Join(home, "remote", "files", requestID)
}

// safeName reduces a name the phone chose to one file name that cannot leave its folder.
func safeName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeft(name, ".")
	if r := []rune(name); len(r) > 120 {
		ext := []rune(filepath.Ext(name))
		if len(ext) > 20 {
			ext = ext[:20]
		}
		name = string(r[:120-len(ext)]) + string(ext)
	}
	if strings.TrimSpace(name) == "" {
		return "file"
	}
	return name
}

// createUnique creates dir/name for writing, or dir/name (2).ext when that is taken. It never
// replaces a file and the mode is 0600.
func createUnique(dir, name string) (*os.File, string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 1; n < 1000; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", base, n, ext)
		}
		p := filepath.Join(dir, candidate)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			return f, p, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
	return nil, "", errors.New("too many files with the same name")
}

// fetchAttachments downloads an item's files into its folder. On a problem it blocks the item and
// returns false.
func (g *Gateway) fetchAttachments(ctx context.Context, item domain.RemoteInboxItem) ([]string, bool) {
	if len(item.Attachments) == 0 {
		return nil, true
	}
	if !requestIDPattern.MatchString(item.RemoteRequestID) {
		g.block(item.ItemID, "The request id is not valid.")
		return nil, false
	}
	dir := filesDir(g.Worker.cfg.Home, item.RemoteRequestID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		g.block(item.ItemID, "The attached files could not be saved.")
		return nil, false
	}
	_ = os.Chmod(dir, 0o700)
	var paths []string
	for _, a := range item.Attachments {
		name := safeName(a.Name)
		p, err := g.download(ctx, dir, name, a)
		if err != nil {
			if ctx.Err() == nil {
				g.Worker.logErr("remote attachment", err)
				g.block(item.ItemID, "An attached file did not download correctly: "+name+".")
			}
			return nil, false
		}
		paths = append(paths, p)
	}
	return paths, true
}

// limitWriter fails once more than left bytes were written, so a server that streams without end
// cannot fill the disk.
type limitWriter struct {
	w    io.Writer
	left int64
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.left {
		return 0, errors.New("the file is larger than the limit")
	}
	l.left -= int64(len(p))
	return l.w.Write(p)
}

// download fetches one attachment and checks it against the size and hash the server announced.
func (g *Gateway) download(ctx context.Context, dir, name string, a domain.RemoteAttachment) (string, error) {
	f, p, err := createUnique(dir, name)
	if err != nil {
		return "", err
	}
	n, sum, err := g.Worker.Transport().DownloadFile(ctx, a.FileID, &limitWriter{w: f, left: MaxFileBytes + 1})
	f.Close()
	if err == nil && (n != a.Size || n > MaxFileBytes || !strings.EqualFold(sum, a.SHA256)) {
		err = fmt.Errorf("%s: size or checksum differs from what the server announced", name)
	}
	if err != nil {
		_ = os.Remove(p)
		return "", err
	}
	return p, nil
}

// SendFile uploads a file for the request that carried inReplyTo and tells the phone about it.
func (w *Worker) SendFile(ctx context.Context, inReplyTo, path string) (FileInfo, error) {
	if !w.available() {
		return FileInfo{}, errors.New(unavailableReason)
	}
	row, err := w.cfg.Store.Remote.InboxByMessage(inReplyTo)
	if err != nil {
		return FileInfo{}, fmt.Errorf("in_reply_to %q is not a remote request", inReplyTo)
	}
	// Before the path is looked at, and again before any byte goes out.
	if err := w.stillShared(row); err != nil {
		return FileInfo{}, err
	}
	if !filepath.IsAbs(path) {
		return FileInfo{}, errors.New("path must be absolute")
	}
	roots := []string{}
	if requestIDPattern.MatchString(row.RemoteRequestID) {
		roots = append(roots, filesDir(w.cfg.Home, row.RemoteRequestID))
	}
	if ws, err := w.cfg.Store.Workspaces.Get(row.LocalWorkspaceID); err == nil {
		roots = append(roots, ws.Root)
		if ws.PlannerCwd != "" {
			roots = append(roots, ws.PlannerCwd)
		}
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return FileInfo{}, fmt.Errorf("%s cannot be read: %v", path, err)
	}
	inside := false
	for _, root := range roots {
		if root == "" {
			continue
		}
		r, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if strings.HasPrefix(real, r+string(os.PathSeparator)) {
			inside = true
			break
		}
	}
	if !inside {
		return FileInfo{}, fmt.Errorf("%s is outside the request's files and the workspace folder", path)
	}
	fi, err := os.Lstat(real)
	if err != nil {
		return FileInfo{}, err
	}
	if !fi.Mode().IsRegular() {
		return FileInfo{}, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Size() > MaxFileBytes {
		return FileInfo{}, fmt.Errorf("%s is %d MB; the limit is 25 MB", path, fi.Size()>>20)
	}
	if AfterSendFileChecks != nil {
		AfterSendFileChecks()
	}
	// Open without following a symlink, then check the handle itself: it must be the file that was
	// checked above and still a regular file. What is read is capped, so a file that grows is refused.
	f, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return FileInfo{}, fmt.Errorf("%s changed while it was being sent", path)
	}
	defer f.Close()
	if hfi, err := f.Stat(); err != nil || !hfi.Mode().IsRegular() || !os.SameFile(fi, hfi) {
		return FileInfo{}, fmt.Errorf("%s changed while it was being sent", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return FileInfo{}, err
	}
	if int64(len(data)) > MaxFileBytes {
		return FileInfo{}, fmt.Errorf("%s is over 25 MB; the limit is 25 MB", path)
	}
	if err := w.stillShared(row); err != nil {
		return FileInfo{}, err
	}
	hide, err := w.redactor()
	if err != nil {
		return FileInfo{}, err
	}
	info, err := w.tr.UploadFile(ctx, row.RemoteRequestID, outgoingName(filepath.Base(path), hide), bytes.NewReader(data))
	if err != nil {
		return FileInfo{}, err
	}
	if err := w.Emit(row.ItemID, "file", info.Name, []string{info.FileID}); err != nil {
		return FileInfo{}, err
	}
	return info, nil
}

// AfterSendFileChecks is a test hook, called once SendFile has checked a path and before it reads
// the file. It is nil outside tests.
var AfterSendFileChecks func()
