package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
)

// DefaultPollTimeout is the client timeout of one inbox long poll. The server holds a poll for 30
// seconds, so a poll that lasts 40 means the connection is dead.
const DefaultPollTimeout = 40 * time.Second

// ErrRevoked means the server ended this device: the phone app disconnected it, or a refresh token
// was used twice. The credentials are of no further use.
var ErrRevoked = errors.New("this Hadron was disconnected from the phone app")

// ErrNeedsPairing means the server rejected the access token and then the refreshed one (or the
// refresh token itself): the saved connection is dead and only a new pairing fixes it.
var ErrNeedsPairing = errors.New("the connection to the phone app is no longer valid; pair again")

// ErrNotPaired means a call needed credentials and there are none.
var ErrNotPaired = errors.New("this Hadron is not paired with the phone app")

// APIError is an error answer from the server, or a network failure (Status 0).
type APIError struct {
	Status     int
	Code       string
	Message    string // the server's text, written for the phone; not shown to the user
	Retryable  bool
	RetryAfter time.Duration
}

// Error returns an English description chosen by code.
func (e *APIError) Error() string {
	switch e.Code {
	case "network":
		return "could not reach the server"
	case "pairing_invalid":
		return "the pairing code is not valid or has expired"
	case "rate_limited":
		return "too many attempts; wait a minute and try again"
	case "device_revoked", "refresh_reused":
		return ErrRevoked.Error()
	}
	return "the server refused the request (" + e.Code + ")"
}

// IsCode reports whether err is an APIError with that code.
func IsCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

func networkError() *APIError { return &APIError{Code: "network", Retryable: true} }

// PairResult is what a successful pairing returns.
type PairResult struct {
	DeviceID      string
	WorkspaceID   string
	WorkspaceName string
	AccessToken   string
	RefreshToken  string
}

// RefreshResult is a new token pair.
type RefreshResult struct {
	AccessToken  string
	RefreshToken string
}

// InboxItem is one delivery from the mailbox.
type InboxItem struct {
	ItemID          string                    `json:"item_id"`
	Kind            string                    `json:"kind"`
	LeaseID         string                    `json:"lease_id"`
	LeaseExpiresAt  string                    `json:"lease_expires_at"`
	RequestID       string                    `json:"request_id"`
	Text            string                    `json:"text"`
	ClientMessageID string                    `json:"client_message_id"`
	ApprovalID      string                    `json:"approval_id"`
	Decision        string                    `json:"decision"`
	ParamsHash      string                    `json:"params_hash"`
	CreatedAt       string                    `json:"created_at"`
	Attachments     []domain.RemoteAttachment `json:"attachments"`
	// TargetWorkspaceID is the local workspace the item is for; empty means the default.
	TargetWorkspaceID string `json:"target_workspace_id"`
}

// AckResult is the answer to an acknowledgement.
type AckResult struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
}

// Event is an update about a request, sent to the phone.
type Event struct {
	EventID   string    `json:"event_id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	Sequence  int       `json:"sequence"`
	CreatedAt time.Time `json:"created_at"`
	FileIDs   []string  `json:"file_ids"`
	// Approval is set on an approval_required event.
	Approval *EventApproval `json:"approval,omitempty"`
}

// EventApproval is what an approval_required event asks the phone to approve.
type EventApproval struct {
	ApprovalID       string          `json:"approval_id"`
	Operation        string          `json:"operation"`
	Params           json.RawMessage `json:"params"`
	ExpiresInSeconds int             `json:"expires_in_seconds"`
}

// FileInfo describes an uploaded file.
type FileInfo struct {
	FileID    string `json:"file_id"`
	Name      string `json:"name"`
	MIME      string `json:"mime"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	ExpiresAt string `json:"expires_at"`
}

// Transport speaks the mailbox's device API. The access token lives in memory only; the refresh
// token lives in Creds and is replaced, saved first, every time the server rotates it.
type Transport struct {
	Server string
	HTTP   *http.Client
	Creds  CredentialStore
	// PollTimeout bounds one inbox poll; zero means DefaultPollTimeout.
	PollTimeout time.Duration

	mu     sync.Mutex
	access string
}

// SetSession sets the in-memory access token ("" forces a refresh on the next call).
func (t *Transport) SetSession(access string) {
	t.mu.Lock()
	t.access = access
	t.mu.Unlock()
}

func (t *Transport) client() *http.Client {
	if t.HTTP != nil {
		return t.HTTP
	}
	return http.DefaultClient
}

func (t *Transport) token() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.access
}

// raw performs one request and returns the status and body, or an *APIError for status >= 400.
func (t *Transport) raw(ctx context.Context, method, path, contentType string, body []byte, bearer string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.Server+path, rd)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := t.client().Do(req)
	if err != nil {
		if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		return nil, networkError()
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, parseAPIError(resp)
	}
	return resp, nil
}

func parseAPIError(resp *http.Response) error {
	var b struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable bool   `json:"retryable"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(data, &b)
	ae := &APIError{Status: resp.StatusCode, Code: b.Code, Message: b.Message, Retryable: b.Retryable}
	if ae.Code == "" {
		ae.Code = "http_" + strconv.Itoa(resp.StatusCode)
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout {
		ae.Retryable = true
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if n, err := strconv.Atoi(ra); err == nil && n > 0 {
			ae.RetryAfter = time.Duration(n) * time.Second
		}
	}
	if ae.Code == "device_revoked" || ae.Code == "refresh_reused" {
		return ErrRevoked
	}
	return ae
}

func (t *Transport) jsonCall(ctx context.Context, method, path string, in, out any, bearer string) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	resp, err := t.raw(ctx, method, path, "application/json", body, bearer)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return &APIError{Status: resp.StatusCode, Code: "bad_response"}
		}
	}
	return nil
}

// Pair trades a pairing code for a device. It stores nothing; the caller saves the credentials. The
// access token it returns is also kept in memory for the calls that follow.
func (t *Transport) Pair(ctx context.Context, code, deviceName, version, platform string) (PairResult, error) {
	var out struct {
		DeviceID  string `json:"device_id"`
		Workspace struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"workspace"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	err := t.jsonCall(ctx, http.MethodPost, "/v1/devices/pair", map[string]string{
		"code": code, "device_name": deviceName, "hadron_version": version, "platform": platform}, &out, "")
	if err != nil {
		return PairResult{}, err
	}
	t.SetSession(out.AccessToken)
	return PairResult{DeviceID: out.DeviceID, WorkspaceID: out.Workspace.ID, WorkspaceName: out.Workspace.Name,
		AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}, nil
}

// Refresh trades a refresh token for a new pair. It neither saves nor installs the result; the
// calls that refresh on their own do both, saving first.
func (t *Transport) Refresh(ctx context.Context, refreshToken string) (RefreshResult, error) {
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := t.jsonCall(ctx, http.MethodPost, "/v1/devices/refresh", map[string]string{"refresh_token": refreshToken}, &out, ""); err != nil {
		return RefreshResult{}, err
	}
	return RefreshResult{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}, nil
}

// refreshSession renews the access token from the stored refresh token. stale is the token that
// just failed (or ""); when another call already replaced it, nothing is refreshed.
func (t *Transport) refreshSession(ctx context.Context, stale string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.access != "" && t.access != stale {
		return t.access, nil
	}
	if t.Creds == nil {
		return "", ErrNotPaired
	}
	c, ok, err := t.Creds.Load()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotPaired
	}
	res, err := t.Refresh(ctx, c.RefreshToken)
	if err != nil {
		if IsCode(err, "invalid_token") {
			return "", ErrNeedsPairing
		}
		return "", err
	}
	// The server has already retired the old refresh token: keep the new one before anything else.
	c.RefreshToken = res.RefreshToken
	if err := t.Creds.Save(c); err != nil {
		t.access = ""
		return "", fmt.Errorf("could not save the new connection token: %w", err)
	}
	t.access = res.AccessToken
	return t.access, nil
}

// authed runs a device call: it refreshes first when there is no access token, and refreshes and
// retries once on 401 token_expired.
func (t *Transport) authed(ctx context.Context, do func(bearer string) (*http.Response, error)) (*http.Response, error) {
	tok := t.token()
	if tok == "" {
		var err error
		if tok, err = t.refreshSession(ctx, ""); err != nil {
			return nil, err
		}
	}
	resp, err := do(tok)
	if IsCode(err, "token_expired") || IsCode(err, "invalid_token") {
		if tok, err = t.refreshSession(ctx, tok); err != nil {
			return nil, err
		}
		resp, err = do(tok)
		if IsCode(err, "invalid_token") {
			return nil, ErrNeedsPairing // a fresh token was rejected too: stop, do not loop
		}
	}
	return resp, err
}

func (t *Transport) call(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	resp, err := t.authed(ctx, func(b string) (*http.Response, error) {
		return t.raw(ctx, method, path, "application/json", body, b)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return &APIError{Status: resp.StatusCode, Code: "bad_response"}
		}
	}
	return nil
}

// Poll long-polls the inbox for up to wait seconds. It returns nil, nil when nothing arrived.
// targets=1 tells the server that this Hadron reads target_workspace_id.
func (t *Transport) Poll(ctx context.Context, wait int) (*InboxItem, error) {
	d := t.PollTimeout
	if d <= 0 {
		d = DefaultPollTimeout
	}
	pctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	resp, err := t.authed(pctx, func(b string) (*http.Response, error) {
		return t.raw(pctx, http.MethodGet, "/v1/device/inbox?wait="+strconv.Itoa(wait)+"&targets=1", "", nil, b)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, networkError()
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	var it InboxItem
	if err := json.NewDecoder(resp.Body).Decode(&it); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, networkError()
	}
	return &it, nil
}

// Ack tells the server the item is safely stored.
func (t *Transport) Ack(ctx context.Context, itemID, leaseID string) (AckResult, error) {
	var out AckResult
	err := t.call(ctx, http.MethodPost, "/v1/device/inbox/"+url.PathEscape(itemID)+"/ack", map[string]string{"lease_id": leaseID}, &out)
	return out, err
}

// PostEvents sends events about a request and returns the ids the server accepted.
func (t *Transport) PostEvents(ctx context.Context, requestID string, events []Event) ([]string, error) {
	var out struct {
		Accepted []string `json:"accepted"`
	}
	err := t.call(ctx, http.MethodPost, "/v1/device/requests/"+url.PathEscape(requestID)+"/events", map[string]any{"events": events}, &out)
	return out.Accepted, err
}

// Heartbeat tells the server this Hadron is alive.
func (t *Transport) Heartbeat(ctx context.Context, version string, plannerRunning bool) error {
	return t.call(ctx, http.MethodPost, "/v1/device/heartbeat", map[string]any{"hadron_version": version, "planner_running": plannerRunning}, nil)
}

// PutManifest publishes the capability manifest. A 409 stale_manifest comes back as an APIError.
func (t *Transport) PutManifest(ctx context.Context, m Manifest) error {
	return t.call(ctx, http.MethodPut, "/v1/device/manifest", m, nil)
}

// DownloadFile streams a file into w and returns the byte count and the SHA-256 (hex) of what it read.
func (t *Transport) DownloadFile(ctx context.Context, fileID string, w io.Writer) (int64, string, error) {
	resp, err := t.authed(ctx, func(b string) (*http.Response, error) {
		return t.raw(ctx, http.MethodGet, "/v1/device/files/"+url.PathEscape(fileID), "", nil, b)
	})
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return n, "", ctx.Err()
		}
		return n, "", networkError()
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// UploadFile sends a file for a request.
func (t *Transport) UploadFile(ctx context.Context, requestID, name string, r io.Reader) (FileInfo, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("request_id", requestID)
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, name))
	hdr.Set("Content-Type", "application/octet-stream")
	part, _ := mw.CreatePart(hdr)
	if _, err := io.Copy(part, r); err != nil {
		return FileInfo{}, err
	}
	_ = mw.Close()
	body := buf.Bytes()
	resp, err := t.authed(ctx, func(b string) (*http.Response, error) {
		return t.raw(ctx, http.MethodPost, "/v1/device/files", mw.FormDataContentType(), body, b)
	})
	if err != nil {
		return FileInfo{}, err
	}
	defer resp.Body.Close()
	var out FileInfo
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return FileInfo{}, &APIError{Status: resp.StatusCode, Code: "bad_response"}
	}
	return out, nil
}

// Revoke ends this device on the server.
func (t *Transport) Revoke(ctx context.Context) error {
	return t.call(ctx, http.MethodDelete, "/v1/device", nil, nil)
}
