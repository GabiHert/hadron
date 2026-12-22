package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/share"
	"github.com/GabiHert/hadron/internal/store"
)

// EntityRemote is the changed-event entity of remote access.
const EntityRemote = "remote"

const remoteUnavailable = "remote access is not available in this build"

// RemoteControl is the remote worker as the actions see it.
type RemoteControl interface {
	Status() remote.Status
	Pair(ctx context.Context, code, localWorkspaceID string) (remote.Status, error)
	Unpair(ctx context.Context) (remote.Status, error)
	SetEnabled(on bool) (remote.Status, error)
	SendFile(ctx context.Context, inReplyTo, path string) (remote.FileInfo, error)
	RequestApproval(ctx context.Context, inReplyTo, operation string, params json.RawMessage, summary string) (string, error)
}

// RemoteStatusOut is the status of remote access plus the name of the workspace that takes requests.
type RemoteStatusOut struct {
	remote.Status
	LocalWorkspaceName string `json:"local_workspace_name"`
}

// RemotePairIn is the input of remote_pair.
type RemotePairIn struct {
	Code        string `json:"code" jsonschema:"the pairing code the phone app shows"`
	WorkspaceID string `json:"workspace_id" jsonschema:"the local workspace whose planner takes the remote requests"`
}

// RemoteEnableIn is the input of remote_enable.
type RemoteEnableIn struct {
	Enabled bool `json:"enabled" jsonschema:"true to take remote requests, false to pause them"`
}

// RemoteWorkspaceOut is one workspace and whether the phone app may see it.
type RemoteWorkspaceOut struct {
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Shared      bool   `json:"shared"`
	Default     bool   `json:"default" jsonschema:"the workspace chosen at pairing, which takes a request that names none"`
}

// RemoteWorkspaceShareIn is the input of remote_workspace_share.
type RemoteWorkspaceShareIn struct {
	WorkspaceID string `json:"workspace_id" jsonschema:"the workspace id"`
	Shared      bool   `json:"shared" jsonschema:"false to hide the workspace, true to share it again"`
}

// remoteWorkspaceOut describes w as remote_workspaces lists it.
func remoteWorkspaceOut(c *Call, w domain.Workspace) (RemoteWorkspaceOut, error) {
	hidden, err := (&share.Service{Store: c.Store}).IsHidden(w.ID)
	if err != nil {
		return RemoteWorkspaceOut{}, err
	}
	st, err := c.Store.Remote.State()
	if err != nil {
		return RemoteWorkspaceOut{}, err
	}
	return RemoteWorkspaceOut{WorkspaceID: w.ID, Name: w.Name, Shared: !hidden, Default: w.ID == st.LocalWorkspaceID}, nil
}

// RemoteFileSendIn is the input of remote_file_send.
type RemoteFileSendIn struct {
	InReplyTo string `json:"in_reply_to" jsonschema:"the id of the user's message the remote request arrived as"`
	Path      string `json:"path" jsonschema:"absolute path of a file in the request's attachments folder or the workspace folder, at most 25 MB"`
}

// RemoteApprovalIn is the input of remote_approval_request.
type RemoteApprovalIn struct {
	InReplyTo string         `json:"in_reply_to" jsonschema:"the id of the user's message the remote request arrived as"`
	Operation string         `json:"operation" jsonschema:"a short name for the step to approve, such as deploy or git push"`
	Params    map[string]any `json:"params,omitempty" jsonschema:"what the step will use, shown to the user on the phone"`
	Summary   string         `json:"summary" jsonschema:"one sentence the phone shows: what will happen if the user approves"`
}

// RemoteApprovalOut is the result of remote_approval_request.
type RemoteApprovalOut struct {
	ApprovalID string `json:"approval_id"`
	Status     string `json:"status"`
}

// remoteControl returns the worker, or the error that says remote access does not exist here.
func remoteControl(c *Call) (RemoteControl, error) {
	if c.Deps.Remote == nil || !c.Deps.Remote.Status().Available {
		return nil, errors.New(remoteUnavailable)
	}
	return c.Deps.Remote, nil
}

func remoteStatusOut(c *Call, st remote.Status) RemoteStatusOut {
	out := RemoteStatusOut{Status: st}
	if st.LocalWorkspaceID != "" {
		if w, err := c.Store.Workspaces.Get(st.LocalWorkspaceID); err == nil {
			out.LocalWorkspaceName = w.Name
		}
	}
	return out
}

func registerRemote(r *Registry) {
	Register(r, Spec{Name: "remote_status", Description: "Report remote access: whether this Hadron is paired with the phone app, online, which local workspace takes remote requests, and how many are pending."},
		func(ctx context.Context, c *Call, in struct{}) (RemoteStatusOut, error) {
			rc, err := remoteControl(c)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			return remoteStatusOut(c, rc.Status()), nil
		})

	Register(r, Spec{Name: "remote_pair", Description: "Pair this Hadron with the phone app using the code the app shows; remote requests then go to the planner of the given local workspace. User-only: see mcp.user_actions.",
		Mutates: true, Entities: []string{EntityRemote}, Sensitive: true, NoTx: true},
		func(ctx context.Context, c *Call, in RemotePairIn) (RemoteStatusOut, error) {
			if err := c.UserOnly("remote_pair"); err != nil {
				return RemoteStatusOut{}, err
			}
			rc, err := remoteControl(c)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			w, err := c.Workspace(in.WorkspaceID)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			st, err := rc.Pair(ctx, strings.TrimSpace(in.Code), w.ID)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			return remoteStatusOut(c, st), nil
		})

	Register(r, Spec{Name: "remote_unpair", Description: "Unpair this Hadron from the phone app: the server forgets this device and its credentials are deleted. User-only: see mcp.user_actions.",
		Mutates: true, Entities: []string{EntityRemote}, NoTx: true},
		func(ctx context.Context, c *Call, in struct{}) (RemoteStatusOut, error) {
			if err := c.UserOnly("remote_unpair"); err != nil {
				return RemoteStatusOut{}, err
			}
			rc, err := remoteControl(c)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			st, err := rc.Unpair(ctx)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			return remoteStatusOut(c, st), nil
		})

	Register(r, Spec{Name: "remote_enable", Description: "Turn taking remote requests on or off without unpairing. User-only: see mcp.user_actions.",
		Mutates: true, Entities: []string{EntityRemote}, NoTx: true},
		func(ctx context.Context, c *Call, in RemoteEnableIn) (RemoteStatusOut, error) {
			if err := c.UserOnly("remote_enable"); err != nil {
				return RemoteStatusOut{}, err
			}
			rc, err := remoteControl(c)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			st, err := rc.SetEnabled(in.Enabled)
			if err != nil {
				return RemoteStatusOut{}, err
			}
			return remoteStatusOut(c, st), nil
		})

	Register(r, Spec{Name: "remote_workspaces", Description: "List the workspaces that are not archived, whether each is shared with the phone app and which one takes requests that name none. Every workspace is shared until it is hidden with remote_workspace_share. The list is for this Mac: it includes hidden ones."},
		func(ctx context.Context, c *Call, in struct{}) ([]RemoteWorkspaceOut, error) {
			list, err := c.Store.Workspaces.List(false)
			if err != nil {
				return nil, err
			}
			out := []RemoteWorkspaceOut{}
			for _, w := range list {
				o, err := remoteWorkspaceOut(c, w)
				if err != nil {
					return nil, err
				}
				out = append(out, o)
			}
			return out, nil
		})

	Register(r, Spec{Name: "remote_workspace_share", Description: "Hide a workspace from the phone app, or share it again. A hidden workspace's name is not sent and requests for it are refused. It works paired or not, and stays through unpairing. User-only: see mcp.user_actions.",
		Mutates: true, Entities: []string{EntityRemote}},
		func(ctx context.Context, c *Call, in RemoteWorkspaceShareIn) (RemoteWorkspaceOut, error) {
			if err := c.UserOnly("remote_workspace_share"); err != nil {
				return RemoteWorkspaceOut{}, err
			}
			// Not Call.Workspace: an empty id must not fall back to the active workspace.
			w, err := c.Store.Workspaces.Get(in.WorkspaceID)
			if errors.Is(err, store.ErrNotFound) {
				return RemoteWorkspaceOut{}, fmt.Errorf("workspace_id %q does not exist. Call remote_workspaces for the ids", in.WorkspaceID)
			}
			if err != nil {
				return RemoteWorkspaceOut{}, err
			}
			if err := (&share.Service{Store: c.Store}).SetHidden(w.ID, !in.Shared); err != nil {
				return RemoteWorkspaceOut{}, err
			}
			return remoteWorkspaceOut(c, w)
		})

	Register(r, Spec{Name: "remote_file_send", Description: "Send a file to the phone app with the answer to a remote request. in_reply_to is the id of the user's message the request arrived as; path must be inside that request's attachments folder or the workspace folder, at most 25 MB.",
		Mutates: true, Entities: []string{EntityRemote}, NoTx: true},
		func(ctx context.Context, c *Call, in RemoteFileSendIn) (remote.FileInfo, error) {
			if c.Actor.Kind != KindPlanner && c.Actor.Kind != KindYou {
				return remote.FileInfo{}, errors.New("remote_file_send is for the planner and the user, and " + c.Actor.String() + " is neither")
			}
			rc, err := remoteControl(c)
			if err != nil {
				return remote.FileInfo{}, err
			}
			return rc.SendFile(ctx, strings.TrimSpace(in.InReplyTo), in.Path)
		})

	Register(r, Spec{Name: "remote_approval_request", Description: "Ask the user's phone to approve a sensitive step of a remote request before you run it. in_reply_to is the id of the user's message the request arrived as; give the operation, its params and a one-sentence summary. It returns at once with an approval_id: stop there. The decision arrives later as a line that starts with Remote approval and the approval_id.",
		Mutates: true, Entities: []string{EntityRemote}, NoTx: true},
		func(ctx context.Context, c *Call, in RemoteApprovalIn) (RemoteApprovalOut, error) {
			if c.Actor.Kind != KindPlanner && c.Actor.Kind != KindYou {
				return RemoteApprovalOut{}, errors.New("remote_approval_request is for the planner and the user, and " + c.Actor.String() + " is neither")
			}
			rc, err := remoteControl(c)
			if err != nil {
				return RemoteApprovalOut{}, err
			}
			params, err := json.Marshal(in.Params)
			if err != nil || in.Params == nil {
				params = []byte("{}")
			}
			// The server refuses these with 422 invalid_event and drops the batch they travel in.
			op := strings.TrimSpace(in.Operation)
			switch {
			case op == "":
				return RemoteApprovalOut{}, errors.New("invalid_approval: operation must not be blank")
			case utf8.RuneCountInString(op) > 200:
				return RemoteApprovalOut{}, errors.New("invalid_approval: operation must be at most 200 characters")
			case len(params) > 16<<10:
				return RemoteApprovalOut{}, errors.New("invalid_approval: params must be at most 16 KiB of JSON")
			}
			id, err := rc.RequestApproval(ctx, strings.TrimSpace(in.InReplyTo), op, params, strings.TrimSpace(in.Summary))
			if err != nil {
				return RemoteApprovalOut{}, err
			}
			return RemoteApprovalOut{ApprovalID: id, Status: "awaiting_approval"}, nil
		})
}
