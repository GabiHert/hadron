package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/GabiHert/hadron/internal/accessibility"
	"github.com/GabiHert/hadron/internal/feedback"
	"github.com/GabiHert/hadron/internal/notifications"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/changelog"
	"github.com/GabiHert/hadron/internal/chat"
	"github.com/GabiHert/hadron/internal/dlog"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/fields"
	"github.com/GabiHert/hadron/internal/integrations"
	"github.com/GabiHert/hadron/internal/mcpserver"
	"github.com/GabiHert/hadron/internal/pty"
	"github.com/GabiHert/hadron/internal/quitguard"
	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/run"
	"github.com/GabiHert/hadron/internal/script"
	"github.com/GabiHert/hadron/internal/sessions"
	"github.com/GabiHert/hadron/internal/sounds"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/update"
	"github.com/GabiHert/hadron/internal/usage"
	"github.com/GabiHert/hadron/internal/voice"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is the one struct Wails binds to the frontend. Its bound methods are Invoke and the three
// PTY bridge methods (PtyAttach, PtyWrite, PtyResize): every operation lives in the action
// registry, so the UI can do nothing MCP can't. Anything else on App must stay unexported, or
// Wails would bind it; TestOnlyInvokeAndThePTYBridgeAreBound fails if it isn't.
type App struct {
	reg    *actions.Registry
	st     *store.Store
	upd    *update.Service
	sess   *sessions.Service
	mcp    *mcpserver.Server
	chat   *chat.Service
	fields *fields.Registry
	integ  *integrations.Manager
	log    *dlog.Logger
	feeds  *ptyFeeds
	// changes merges change events before they reach the webview.
	changes *changeBatch
	cancel  context.CancelFunc
	// sound plays the needs-you sounds when cards move into and out of needs-you columns.
	sound *sounds.Watcher
	// notes posts macOS notifications; needs notices cards arriving in Needs you for it.
	notes *notifications.Service
	needs *notifications.Watcher
	// voice speaks; voiceDone gathers finished cards into one line.
	voice     *voice.Service
	voiceDone *voice.Batch
	// dict is push-to-talk dictation: the mic helper, the speech worker and its model.
	dict *dictationParts
	// kokoro is Hadron's own voice worker.
	kokoro *voice.KokoroWorker
	// talk is the hands-free conversation; router sends speech through its echo-cancelled
	// speaker while it runs.
	talk   *voice.Conversation
	router *voice.RoutedPlayer
	// devices keeps the Microphone and Speaker pickers current while one is open; devRelease
	// lets go of the window's hold.
	devices    *voice.DeviceWatch
	devMu      sync.Mutex
	devRelease func()
	// guard keeps ⌘Q, the menu's Quit and the Dock's from quitting by accident.
	guard *quitguard.Guard
	// usage measures memory per session and card.
	usage *usage.Sampler
	// remote takes requests from the phone app; remoteGW turns them into planner lines. remoteDone
	// closes when the worker has stopped.
	remote        *remote.Worker
	remoteGW      *remote.Gateway
	remotePlanner *remote.SessionsPlanner
	remoteDone    chan struct{}

	mu  sync.Mutex
	ctx context.Context
	// menuBindings is the keys.bindings value the menus were last built with.
	menuBindings string
}

// New builds an App over an open store.
func New(st *store.Store) *App {
	a := &App{st: st}
	a.changes = newChangeBatch(changeWindow, func(ev actions.ChangedEvent) { a.send(actions.EventChanged, ev) })
	a.log = dlog.New(filepath.Join(run.Home(), "logs"))
	crashOutput(filepath.Join(run.Home(), "logs", "crash.log"))
	if raw, err := st.Settings.Get(actions.SettingDebugLogging); err == nil {
		var on bool
		if json.Unmarshal(raw, &on) == nil {
			a.log.SetDebug(on)
		}
	}
	env := cachedEnv()
	a.feeds = newPtyFeeds(a.emit)
	a.sess = sessions.New(sessions.Config{
		Store: st, Home: run.Home(), Env: env, Log: a.log,
		Changed: func(workspaceID string, entities ...string) {
			a.emit(actions.EventChanged, actions.ChangedEvent{WorkspaceID: workspaceID, Entities: entities})
		},
		OnData: a.feeds.add,
		// The card open in the card panel never sleeps on its own.
		Shown: func() (string, string) {
			// a.notes is set below, before the sleep timer starts.
			if a.notes != nil {
				p := a.notes.Presence()
				return p.WorkspaceID, p.CardID
			}
			return "", ""
		},
		MCPPort: func() int {
			if a.mcp == nil {
				return 0
			}
			return a.mcp.Port()
		},
	})
	a.sess.CleanRunDir()
	a.guard = &quitguard.Guard{
		Enabled: func() bool { return actions.QuitGuardOn(st) },
		Emit:    a.send,
		Show:    a.showWindow,
		Quit: func() {
			if c := a.context(); c != nil {
				wruntime.Quit(c)
			}
		},
		SystemQuitting: quitguard.SystemQuitting,
		CommandDown:    quitguard.CommandDown,
		// Every quit decision is logged, with or without debug logging.
		Log: func(msg string, kv ...any) { a.log.Event(msg, kv...) },
	}
	a.upd = update.New(update.Deps{
		Version: run.Version, AppName: "Hadron", Repo: "GabiHert/hadron",
		Env:  env,
		Emit: a.emit,
		Dir:  run.UpdateDir(), LogPath: run.UpdateLogPath(),
		// The installer quits past the guard: it relaunches the new version when this one is gone.
		Quit: a.guard.QuitNow,
	})
	a.upd.CleanLeftovers()
	a.fields = fields.NewRegistry()
	a.chat = chat.New(chat.SessionsPlanner{Sessions: a.sess}, st)
	a.chat.Log = a.log
	a.integ = integrations.New(st, a.fields, script.NewSecrets(run.Home()), script.Live{Env: env})
	a.integ.Log = a.log
	a.integ.Changed = func(workspaceID string, entities ...string) {
		a.emit(actions.EventChanged, actions.ChangedEvent{WorkspaceID: workspaceID, Entities: entities})
	}
	player := &sounds.Player{Dir: filepath.Join(run.Home(), "sounds")}
	a.notes = &notifications.Service{
		Post:     notifications.PostNative,
		Settings: func() notifications.Settings { return actions.NotificationSettings(st) },
		Status:   notifications.NativeStatus,
		Open:     notifications.OpenSystemSettings,
		PlaySound: func(kind string) {
			if err := player.Play(kind, actions.SoundPrefs(st).Volume); err != nil {
				a.log.Warn("sound", "error", err.Error())
			}
		},
	}
	a.integ.Notify = func(workspaceID, title, body string) {
		a.emit(actions.EventNotify, actions.NotifyEvent{WorkspaceID: workspaceID, Title: title, Body: body})
		if _, err := a.notes.Send(notifications.Request{Event: notifications.Message, WorkspaceID: workspaceID, Title: title, Body: body}); err != nil {
			a.log.Warn("notification", "error", err.Error())
		}
	}
	a.sound = &sounds.Watcher{
		Snapshot: func() (map[string]sounds.CardState, error) { return actions.SoundSnapshot(st) },
		Prefs:    func() sounds.Prefs { return actions.SoundPrefs(st) },
		Play: func(kind string, vol float64) {
			if err := player.Play(kind, vol); err != nil {
				a.log.Warn("sound", "error", err.Error())
			}
		},
		Debounce: soundDebounce,
		Quiet:    soundQuiet,
	}
	fb := &feedback.Service{Tokens: update.Keychain{Service: "Hadron feedback"}, CachePath: filepath.Join(run.Home(), "feedback-shared.json"),
		Open: func(u string) error {
			if c := a.context(); c != nil {
				wruntime.BrowserOpenURL(c, u)
				return nil
			}
			return exec.Command("/usr/bin/open", u).Run()
		}}
	// Hadron's own Kokoro voice: a worker started on the first line and stopped when idle, with its
	// model fetched the first time voice is on. The Mac voice speaks until it is ready.
	a.kokoro = &voice.KokoroWorker{Bin: helperPath("hadron-tts"), Dir: filepath.Join(run.Home(), "voice", "models"), Idle: 90 * time.Second,
		OnModel: func(ms voice.ModelStatus) { a.emit(actions.EventVoicePrep, ms) },
		Log:     func(line string) { a.log.Warn("voice worker", "line", line) }}
	// Read-aloud plays on the chosen speaker: afplay for the system default, the helper otherwise.
	level := func(l float64) { a.emit(actions.EventVoiceLevel, l) }
	a.router = &voice.RoutedPlayer{Default: &voice.DevicePlayer{Default: &voice.AfplayPlayer{OnLevel: level}, Bin: helperPath("hadron-mic"), OnLevel: level,
		Output: func() string { return actions.VoiceSettings(st).OutputDevice }}}
	a.devices = &voice.DeviceWatch{Bin: helperPath("hadron-mic"), OnChange: func(l voice.DeviceList) {
		a.emit(eventVoiceDevices, actions.DevicesOut(l, actions.VoiceSettings(st)))
	}}
	a.voice = voice.New(voice.Config{
		EngineList: func() []voice.Engine { return actions.VoiceEngines(actions.VoiceSettings(st), a.kokoro) },
		Player:     a.router,
		Dir:        filepath.Join(run.Home(), "voice", "tmp"),
		Volume:     func() float64 { return actions.VoiceSettings(st).Volume },
		OnState:    func(vs voice.State) { a.emit(actions.EventVoiceState, vs) },
	})
	a.voiceDone = actions.NewDoneBatch(func() actions.Deps { return a.reg.Deps() })
	a.dict = newDictation(st, a.emit, a.voice, func(line string) { a.log.Warn("speech worker", "line", line) })
	a.talk = newConversation(a, st)
	// The memory sampler measures Hadron, every session's process tree and what cards left
	// running; the memory guard reads it to sleep the largest idle sessions first.
	a.usage = usage.NewSampler(usage.Real(), func() usage.Input {
		return usage.Input{Self: os.Getpid(), Owners: a.sess.UsageOwners(), Lookup: a.sess.UsageLookup}
	})
	a.sess.SetFootprint(a.usage.Footprint)
	a.newRemote()
	a.reg = actions.NewRegistry(actions.Deps{Remote: a.remote, PlannerReplied: a.remoteGW.OnPlannerReply, Usage: a.usage, VoiceTalk: a.talk, VoiceDevices: a.listDevices, VoiceKokoro: a.kokoro, Voice: a.voice, VoiceDone: a.voiceDone, VoiceModels: a.dict.models, STTWorkerPID: a.dict.worker.PID, Quit: a.guard.QuitNow, Display: accessibility.Read, Feedback: fb, Notifications: a.notes, PlaySound: player.Play, Store: st, Emit: a.emit, Version: run.Version, Update: a.upd, Home: run.Home(), Sessions: a.sess, MCP: a.mcpInfo, Chat: a.chat, Fields: a.fields, Integrations: a.integ, Log: a.log, Changelog: changelog.Embedded()})
	a.integ.FieldChanged = a.reg.FieldChanged
	a.integ.Events = a.reg.RunEvents
	if err := a.integ.Sync(); err != nil {
		log.Printf("integrations: %v", err)
	}
	actions.RegisterAll(a.reg)
	a.needs = &notifications.Watcher{
		Snapshot: func() (map[string]bool, error) { return actions.NeedsYouSnapshot(st) },
		Entered:  func(cardID string) { actions.NotifyNeedsYou(a.reg.Deps(), cardID) },
		Debounce: soundDebounce,
	}
	a.mcp = mcpserver.New(mcpserver.Options{Registry: a.reg, Store: st, Home: run.Home(), Version: run.Version, Log: a.log})
	return a
}

// showWindow brings the window forward, for a second launch of the app.
func (a *App) showWindow() {
	c := a.context()
	if c == nil {
		return
	}
	wruntime.WindowUnminimise(c)
	wruntime.Show(c)
}

// setupNotifications installs Wails' notification delegate, which shows banners while Hadron is
// in front and reports clicks, and asks macOS for permission (it asks the user only once). Without
// an app bundle (go run, tests) none of it is available, and notifications are skipped.
func (a *App) setupNotifications(ctx context.Context) {
	// Wails' runtime exits the process when the context has no frontend, as in tests.
	if ctx == nil || ctx.Value("frontend") == nil {
		return
	}
	if err := wruntime.InitializeNotifications(ctx); err != nil {
		a.log.Info("notifications unavailable", "error", err.Error())
		return
	}
	go func() {
		ok, err := wruntime.RequestNotificationAuthorization(ctx)
		a.log.Info("notifications", "allowed", ok, "error", errString(err))
	}()
	wruntime.OnNotificationResponse(ctx, func(r wruntime.NotificationResult) {
		if r.Error != nil {
			return
		}
		info := r.Response.UserInfo
		str := func(k string) string { v, _ := info[k].(string); return v }
		a.showWindow()
		a.send(actions.EventNotificationOpen, actions.NotificationOpen{WorkspaceID: str("workspace"), CardID: str("card"), Planner: str("planner") != ""})
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// loginEnv reads the login shell's environment. Tests replace it.
var loginEnv = pty.LoginShellEnv

// cachedEnv reads the login shell's environment once, off the startup path; it is slow.
func cachedEnv() func() []string {
	var once sync.Once
	var env []string
	return func() []string {
		once.Do(func() { env = loginEnv() })
		return append([]string(nil), env...)
	}
}

func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	watchCtx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.mu.Unlock()
	a.log.Info("startup", "version", run.Version)
	reconcile(a.st, sessions.RealProcOps(), a.log.Warn)
	// The board as it is at launch makes no sound; only moves from here on do.
	if err := a.sound.Seed(); err != nil {
		a.log.Warn("sound", "error", err.Error())
	}
	if err := a.needs.Seed(); err != nil {
		a.log.Warn("notification", "error", err.Error())
	}
	a.setupNotifications(ctx)
	quitguard.Install(a.guard)
	// The MCP server must be listening before any planner starts, so the config files it writes
	// name the port the server really got.
	if err := a.mcp.Start(); err != nil {
		log.Printf("mcp server: %v", err)
	}
	// Check for a new release a minute after launch, then every six hours.
	go a.upd.Watch(watchCtx, time.Minute, 6*time.Hour)
	go a.ruleTimer(watchCtx)
	go a.sleepTimer(watchCtx)
	go a.usage.Run(watchCtx, usage.Interval)
	go a.menuWatcher(watchCtx)
	go a.voice.Run(watchCtx)
	a.startRemote(watchCtx)
	// A download cut short last time (a quit, a lost network) resumes now when voice is on.
	if vs := actions.VoiceSettings(a.st); vs.Enabled && vs.KokoroURL == "" {
		a.kokoro.Prepare()
	}
	go a.restoreSessions(ctx)
}

// ruleTimer fires the idle_for and cron rules that come due (the first tick only starts their clock),
// the routines that are due, the dashboard's refreshes and the integration polls.
func (a *App) ruleTimer(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		if err := a.reg.TickRules(ctx, time.Now().UTC()); err != nil {
			log.Printf("rule timer: %v", err)
		}
		if err := a.reg.TickRoutines(ctx, time.Now().UTC()); err != nil {
			log.Printf("routine timer: %v", err)
		}
		if err := a.reg.TickDashboard(ctx, time.Now().UTC()); err != nil {
			log.Printf("dashboard timer: %v", err)
		}
		if err := a.integ.Poll(ctx, time.Now().UTC()); err != nil {
			log.Printf("integration poll: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// restoreSessions brings back the sessions that were running when Hadron last quit, crashed or
// updated (the planners first), one second apart, then lets the planner autostart cover a
// workspace that had none.
func (a *App) restoreSessions(ctx context.Context) {
	if n := a.sess.RestoreFree(ctx); n > 0 {
		a.log.Info("restored free sessions", "count", n)
	}
	n, nudged := a.sess.RestoreAllNudging(ctx, restoreStagger)
	if n > 0 {
		a.log.Info("restored sessions", "count", n, "nudged", len(nudged))
	}
	a.reportNudged(nudged)
	a.autostartPlanner(ctx)
}

// reportNudged tells each workspace's planner, in one line, which restored sessions were asked to
// continue because they were working when Hadron went down. The line is also kept in the planner
// chat, so it shows when the planner is not running.
func (a *App) reportNudged(nudged []sessions.Nudged) {
	for _, g := range sessions.GroupNudged(nudged) {
		line := sessions.NudgeReport(g.Names)
		msg := domain.Message{WorkspaceID: g.WorkspaceID, Channel: "planner", Author: "system", Kind: "event", Text: line, Delivered: true}
		_ = a.st.Messages.Create(&msg)
		a.emit(actions.EventChanged, actions.ChangedEvent{WorkspaceID: g.WorkspaceID, Entities: []string{"messages"}})
		a.chat.Enqueue(g.WorkspaceID, "[Hadron] "+line, nil)
	}
}

// sleepTimer runs the memory guard every 15 seconds and, every minute, puts to sleep the card
// sessions that have been idle for the sessions.sleep_after_minutes setting.
func (a *App) sleepTimer(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		a.reportGuard(a.sess.GuardTick())
		if n%4 == 0 {
			if slept := a.sess.SleepIdle(); len(slept) > 0 {
				a.log.Info("idle sessions asleep", "count", len(slept))
			}
		}
	}
}

// menuWatch is how often the card sessions' screens are read for Claude Code's menus.
const menuWatch = 700 * time.Millisecond

// menuWatcher turns the menus Claude Code shows in card sessions (an MCP server approval, a
// permission prompt, an AskUserQuestion) into questions on their cards, and closes those questions
// when the menu is answered in the Terminal.
func (a *App) menuWatcher(ctx context.Context) {
	tick := time.NewTicker(menuWatch)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		a.reg.SyncMenus(ctx)
	}
}

// reportGuard tells each workspace's planner, and the user in the planner chat, which sessions
// the memory guard put to sleep, or that it could put none to sleep.
func (a *App) reportGuard(res sessions.GuardResult) {
	for ws, line := range sessions.GuardNotices(res) {
		msg := domain.Message{WorkspaceID: ws, Channel: "planner", Author: "system", Kind: "event", Text: line, Delivered: true}
		_ = a.st.Messages.Create(&msg)
		a.emit(actions.EventChanged, actions.ChangedEvent{WorkspaceID: ws, Entities: []string{"messages"}})
		a.chat.Enqueue(ws, "[Hadron] "+line, nil)
	}
	if len(res.Slept) > 0 || res.Warn {
		a.log.Warn("memory guard", "pressure", pty.PressureName(res.Level), "slept", len(res.Slept), "warned", res.Warn)
	}
}

// soundDebounce is how long a burst of board changes may last and still play one sound; soundQuiet
// is the least time between two sounds.
const (
	soundDebounce = 400 * time.Millisecond
	soundQuiet    = 1500 * time.Millisecond
)

// restoreStagger is the pause between two restored sessions, so a dozen claude processes do not
// start at once.
var restoreStagger = time.Second

// autostartPlanner starts the active workspace's planner when planner.autostart allows it. The
// login shell environment is read first, off the UI path, because it is slow.
func (a *App) autostartPlanner(ctx context.Context) {
	if !a.sess.PlannerAutostart(a.st) {
		return
	}
	raw, err := a.st.Settings.Get(actions.SettingActiveWorkspace)
	if err != nil {
		return
	}
	var id string
	if json.Unmarshal(raw, &id) != nil || id == "" {
		return
	}
	if t, err := a.sess.Find(a.st, id, ""); err == nil && t.Live != nil {
		return // a restored planner is already running
	}
	if _, err := a.reg.Invoke(ctx, actions.You, "planner_start", `{"workspace_id":`+strconv.Quote(id)+`}`); err != nil {
		log.Printf("planner autostart: %v", err)
	}
}

func (a *App) shutdown() {
	// Written always: a quit that ends here went through Wails' normal shutdown.
	a.log.Event("shutdown")
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	a.stopRemote()
	a.talk.Stop("")
	a.devices.Close()
	a.voice.Close()
	a.kokoro.Close()
	a.dict.dict.Cancel()
	a.dict.worker.Close()
	a.mcp.Close()
	a.sess.StopAll()
	_ = a.st.Close()
	a.log.Close()
}

// crashOutput sends Go's crash report (an unrecovered panic, a fatal signal in cgo) to path as well
// as stderr. An app opened from Finder has no stderr anyone reads, and macOS writes no crash report
// for a Go crash, so without it a crash looks like Hadron quitting on its own.
func crashOutput(path string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	_ = f.Close() // SetCrashOutput keeps its own duplicate
}

func (a *App) context() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ctx
}

// emitEvent is Wails' event call; tests replace it, because Wails insists on its own context.
var emitEvent = wruntime.EventsEmit

// send hands an event to Wails once the window exists.
func (a *App) send(event string, data any) {
	if c := a.context(); c != nil {
		emitEvent(c, event, data)
	}
}

// emit sends a Wails event once the window exists. Change events are merged over a short window
// first; the menu and the sounds still react to each one at once.
func (a *App) emit(event string, data any) {
	ev, isChange := data.(actions.ChangedEvent)
	if !isChange || event != actions.EventChanged {
		a.send(event, data)
		return
	}
	a.changes.add(ev)
	// What the phone may see changed: a workspace, or whether it is shared (a "remote" change).
	if a.remote != nil && (slices.Contains(ev.Entities, "workspaces") || slices.Contains(ev.Entities, actions.EntityRemote)) {
		a.remote.RefreshManifest()
	}
	if slices.Contains(ev.Entities, "settings") {
		a.refreshMenu()
	}
	// Any change to cards or columns may move a card into or out of needs-you, in any workspace.
	if a.sound != nil && (slices.Contains(ev.Entities, "cards") || slices.Contains(ev.Entities, "columns")) {
		a.sound.Changed()
	}
	if a.needs != nil && (slices.Contains(ev.Entities, "cards") || slices.Contains(ev.Entities, "columns")) {
		a.needs.Changed()
	}
}

// Invoke runs the named action as the user and returns its JSON result.
func (a *App) Invoke(name string, argsJSON string) (string, error) {
	ctx := a.context()
	if ctx == nil {
		ctx = context.Background()
	}
	return a.reg.Invoke(ctx, actions.You, name, argsJSON)
}

// PtyAttach returns what a terminal replays when it mounts, as "<end>:<base64>". end is the byte
// offset the replay stops at; pty:data events carry their own start and end, so the terminal drops
// what the replay already holds and no byte shows twice.
//
// From the attach until the matching PtyDetach, the session's output is sent as events. A session
// no terminal shows sends none: its output waits in the scrollback for the next attach.
func (a *App) PtyAttach(sessionID string) string {
	a.feeds.watch(sessionID)
	a.feeds.flush(sessionID)
	data, end := a.sess.Attach(sessionID)
	return strconv.FormatInt(end, 10) + ":" + base64.StdEncoding.EncodeToString(data)
}

// PtyDetach says a terminal that attached to the session has gone, so its output need not be sent.
func (a *App) PtyDetach(sessionID string) {
	a.feeds.unwatch(sessionID)
}

// PtyWrite sends the user's keystrokes (base64) to a session.
func (a *App) PtyWrite(sessionID, b64 string) error {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return fmt.Errorf("PtyWrite: the data is not base64: %w", err)
	}
	return a.sess.Write(sessionID, data)
}

// PtyResize sets a session's terminal size.
func (a *App) PtyResize(sessionID string, cols, rows int) error {
	return a.sess.Resize(sessionID, cols, rows)
}

// PtyData is the payload of the pty:data:<sessionId> event: output bytes [Start, End) in base64.
type PtyData struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Data  string `json:"data"`
}

// ptyFeeds batches a session's output for a few milliseconds before it becomes an event, so a
// flood of output costs a handful of events rather than thousands.
type ptyFeeds struct {
	emit func(event string, data any)
	mu   sync.Mutex
	byID map[string]*ptyFeed
	// watched counts the terminals attached to each session. Output of a session nobody watches is
	// dropped here; the scrollback holds it for the next attach.
	watched map[string]int
}

func newPtyFeeds(emit func(event string, data any)) *ptyFeeds {
	return &ptyFeeds{emit: emit, byID: map[string]*ptyFeed{}, watched: map[string]int{}}
}

func (f *ptyFeeds) watch(id string) {
	f.mu.Lock()
	f.watched[id]++
	f.mu.Unlock()
}

func (f *ptyFeeds) unwatch(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.watched[id] > 1 {
		f.watched[id]--
		return
	}
	delete(f.watched, id)
	if feed := f.byID[id]; feed != nil && feed.timer != nil {
		feed.timer.Stop()
	}
	delete(f.byID, id)
}

type ptyFeed struct {
	buf   []byte
	end   int64
	timer *time.Timer
}

const ptyBatch = 8 * time.Millisecond

func (f *ptyFeeds) add(id string, data []byte, end int64) {
	f.mu.Lock()
	if f.watched[id] == 0 {
		f.mu.Unlock()
		return
	}
	feed := f.byID[id]
	if feed == nil {
		feed = &ptyFeed{}
		f.byID[id] = feed
	}
	feed.buf = append(feed.buf, data...)
	feed.end = end
	if feed.timer == nil {
		feed.timer = time.AfterFunc(ptyBatch, func() { f.flush(id) })
	}
	f.mu.Unlock()
}

// flush emits what a session has buffered, now.
func (f *ptyFeeds) flush(id string) {
	f.mu.Lock()
	feed := f.byID[id]
	if feed == nil || len(feed.buf) == 0 {
		if feed != nil {
			feed.timer = nil
		}
		f.mu.Unlock()
		return
	}
	if feed.timer != nil {
		feed.timer.Stop()
		feed.timer = nil
	}
	p := PtyData{Start: feed.end - int64(len(feed.buf)), End: feed.end, Data: base64.StdEncoding.EncodeToString(feed.buf)}
	feed.buf = nil
	f.mu.Unlock()
	f.emit("pty:data:"+id, p)
}

// mcpInfo is what the mcp_info action reports. It reads the token each time, so a token replaced
// on disk shows at once.
func (a *App) mcpInfo() actions.MCPInfoOut {
	out := actions.MCPInfoOut{Port: a.mcp.Port(), URL: a.mcp.URL()}
	if tok, err := a.mcp.Token(); err == nil {
		out.Token = tok
	}
	out.Running = out.Port != 0
	return out
}
