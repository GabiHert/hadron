package actions

import (
	"context"
	"errors"
	"strings"

	"github.com/GabiHert/hadron/internal/remote"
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

// RemoteFileSendIn is the input of remote_file_send.
type RemoteFileSendIn struct {
	InReplyTo string `json:"in_reply_to" jsonschema:"the id of the user's message the remote request arrived as"`
	Path      string `json:"path" jsonschema:"absolute path of a file in the request's attachments folder or the workspace folder, at most 25 MB"`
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
}
