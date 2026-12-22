// An in-memory stand-in for api.ts, for component tests. Every function is a vi.fn that behaves
// like the backend enough for the UI to react (rename, move, delete...), so tests can assert both
// the calls made and what the user then sees.
import { vi } from "vitest";
import type { MemCard, MemGroup, MemoryStatus, ConversationView, MicLevel, VoiceModelStatus, VoiceDevices, FreeSession, ChipColors, Routine, ModelOption, Feedback, UIDisplay, FeedbackSharing, SharedFeedbackList, NotificationEvent, NotificationOpen, NotificationSettings, NotificationsOut, DictationStatus, VoiceSettings, VoiceSettingsOut, VoiceState, VoiceStatusOut, VoiceWorkspaceSettings, BlockView, Card, Column, DryRunItem, FieldEntry, FilterSpec, PromptInfo, PromptKind, PromptLayer, Rule, RuleLogEntry, View, LaunchProfile, McpCall, McpInfo, Message, Question, Role, SessionStatus, SlashCommand, FileHit, Workspace, ScriptView, ScriptLog, Link, RemoteSession, RemoteStatus } from "../api";

export interface Fixture {
  workspaces: Workspace[];
  columns: Record<string, Column[]>;
  cards: Record<string, Card[]>;
  settings: Record<string, unknown>;
  version: string;
}

const ts = "2026-11-08T12:00:00Z";
export const ws = (id: string, name: string, over: Partial<Workspace> = {}): Workspace => ({
  id, created_at: ts, updated_at: ts, name, color: "#24408e", root: "/tmp/" + id, position: 0, archived: false,
  integrations: [], filter_bar: [], ui: {}, default_model: "", planner_model: "", ...over,
});
export const col = (id: string, wsId: string, name: string, role: Role, position: number, over: Partial<Column> = {}): Column => ({
  id, workspace_id: wsId, name, role, position, wip: 0, fold: false, color: "", ...over,
});
export const card = (id: string, wsId: string, colId: string, nick: string, position: number, over: Partial<Card> = {}): Card => ({
  id, workspace_id: wsId, column_id: colId, position, nick, key: "", title: "", assignee: "You", stage: "", liveness: "idle",
  return_column_id: "", launch_profile: "", prompt: "", model: "", fields: {}, archived: false, ...over,
});

export function defaultFixture(): Fixture {
  return {
    version: "v0.0.1-test",
    settings: { active_workspace: "w1", "tutorial.seen": true },
    workspaces: [ws("w1", "Acme", { position: 0 }), ws("w2", "Work", { position: 1, color: "#2f7a4b" })],
    columns: {
      w1: [
        col("needs", "w1", "Needs you", "needs-you", 0),
        col("working", "w1", "Working", "active", 1, { wip: 4 }),
        col("done", "w1", "Done", "done", 2),
      ],
      w2: [col("inbox", "w2", "Inbox", "needs-you", 0), col("doing", "w2", "In progress", "active", 1)],
    },
    cards: {
      w1: [
        card("c1", "w1", "needs", "search-console", 0, { key: "ACME-508", liveness: "waiting" }),
        card("c2", "w1", "working", "api-timeouts", 0, { key: "ACME-541", liveness: "working" }),
        card("c3", "w1", "working", "dedupe-records", 1),
        card("c4", "w1", "working", "stale-warning", 2, { assignee: "Ana" }),
      ],
      w2: [card("c5", "w2", "inbox", "invoicing", 0)],
    },
  };
}

export const message = (over: Partial<Message> = {}): Message => ({
  id: "m1", created_at: new Date().toISOString(), updated_at: ts, workspace_id: "w1", channel: "planner", author: "planner", kind: "text",
  report_kind: "", text: "", widget_title: "", widget_html: "", delivered: true, reason: "", question_id: "", ...over,
});
export const question = (over: Partial<Question> = {}): Question => ({
  id: "q1", created_at: ts, updated_at: ts, workspace_id: "w1", card_id: "c1", seq: 1, kind: "decision", text: "Round invoices up or to nearest?", context: "", meanwhile: "",
  options: [{ label: "Nearest", description: "recommended" }, { label: "Up", description: "" }], multi: false, approval: null, status: "open", answer: null, answered_at: null, ...over,
});

export const idleUpdate = (over: Record<string, unknown> = {}) => ({
  version: "v0.0.1-test", repo: "GabiHert/hadron", latest: null, upToDate: false, hasToken: false, state: "idle", message: "",
  lines: [] as string[], seq: 0, installedApp: "/Applications/Hadron.app", ...over,
});
export const profile = (name: string, firstPrompt: string): LaunchProfile => ({
  id: "lp-" + name, workspace_id: "w1", name, command: "claude", args: [], first_prompt: firstPrompt, prompt: "", model: "", env: {}, worktree: false,
});
const defaultCommands = (): SlashCommand[] => [
  { name: "compact", description: "Compact the conversation", source: "built-in", kind: "command" },
  { name: "cost", description: "Show the token usage", source: "built-in", kind: "command" },
  { name: "clear", description: "Clear the conversation", source: "built-in", kind: "command" },
  { name: "billing:close-month", description: "Close the billing month", source: "project", kind: "command" },
  { name: "standup", description: "Write the standup", source: "user", kind: "skill" },
];
const defaultFiles = (): FileHit[] => [
  { path: "src", is_dir: true },
  { path: "src/billing", is_dir: true },
  { path: "src/billing/invoice.go", is_dir: false },
  { path: "docs/release plan.md", is_dir: false },
  { path: "README.md", is_dir: false },
];
const defaultModels = (): ModelOption[] => [{ id: "opus", label: "Opus" }, { id: "sonnet", label: "Sonnet" }, { id: "haiku", label: "Haiku" }];
const defaultProfiles = () => [profile("brief", "/brief {{nick}}"), profile("orchestrate", "/orchestrate {{key}}"), profile("plain", "")];

/** A running session's status, as session_status and planner_get report it. */
export const running = (sessionId: string, over: Partial<SessionStatus> = {}): SessionStatus => ({
  workspace_id: "w1", card_id: "", nick: "", running: true, liveness: "idle", cols: 120, rows: 36, error: "",
  session: {
    id: sessionId, workspace_id: "w1", card_id: "", kind: "card", command: "claude", cwd: "/tmp/w1", pid: 4242, status: "running",
    exit_code: 0, claude_session_id: "", started_at: ts, ended_at: null,
  },
  ...over,
});

export const fieldEntry = (path: string, label: string, over: Partial<FieldEntry> = {}): FieldEntry => ({
  path, label, type: "text", filterable: true, editable: false, card_chip: false, source: "native", ...over,
});
export const defaultSchema = (): FieldEntry[] => [
  fieldEntry("card.column", "Column", { editable: true }),
  fieldEntry("card.assignee", "Assignee", { type: "user", editable: true }),
  fieldEntry("card.liveness", "Liveness", { type: "enum", options: ["working", "idle", "waiting", "ended", "asleep"] }),
  fieldEntry("card.key", "Key", { editable: true }),
  fieldEntry("card.nick", "Nickname", { editable: true }),
  fieldEntry("card.stage", "Stage", { editable: true }),
  fieldEntry("jira.status", "Status", { type: "enum", options: ["To do", "In progress", "Finished"], editable: true, source: "jira" }),
];
const defaultPrompts = (): Record<PromptKind, PromptInfo> => ({
  planner: { kind: "planner", template: "", default: "", core: "Core harness for {{workspace.name}}", core_version: 3, custom: false, variables: ["workspace.name", "columns", "card.nick"], unknown: [] },
  session: { kind: "session", template: "", default: "", core: "Core harness for {{workspace.name}}", core_version: 3, custom: false, variables: ["workspace.name", "columns", "card.nick"], unknown: [] },
  handoff: { kind: "handoff", template: "Continue {{card.nick}} in {{workspace.name}}.", default: "Continue {{card.nick}} in {{workspace.name}}.", core: "", core_version: 3, custom: false, variables: ["card.nick", "workspace.name"], unknown: [] },
  handoff_planner: { kind: "handoff_planner", template: "Continue as the planner of {{workspace.name}}.", default: "Continue as the planner of {{workspace.name}}.", core: "", core_version: 3, custom: false, variables: ["workspace.name"], unknown: [] },
  footer_session: { kind: "footer_session", template: "(Hadron: reply with card_report, ask with question_ask; the user reads the card chat, not this terminal.)", default: "(Hadron: reply with card_report, ask with question_ask; the user reads the card chat, not this terminal.)", core: "", core_version: 3, custom: false, variables: ["channel"], unknown: [] },
  footer_planner: { kind: "footer_planner", template: "(Hadron: reply with chat_post on channel {{channel}}; the user reads the chat, not this terminal.)", default: "(Hadron: reply with chat_post on channel {{channel}}; the user reads the chat, not this terminal.)", core: "", core_version: 3, custom: false, variables: ["channel"], unknown: [] },
});

export const dashBlock = (id: string, over: Partial<BlockView> = {}): BlockView => ({
  id, created_at: ts, updated_at: ts, workspace_id: "w1", position: 0, type: "stats", title: "Block " + id, span: 1, source: {}, html: "", schedule: "", text: "", text_at: null, data: null, ...over,
});
const defaultDash = (): BlockView[] => [
  dashBlock("b1", { position: 0, type: "stats", title: "Cards by column", span: 2, source: { query: "cards.count", args: { by: "column" } },
    data: { query: "cards.count", shape: "groups", groups: [{ key: "needs", label: "Needs you", count: 1 }, { key: "working", label: "Working", count: 3 }], rows: [] } }),
  dashBlock("b2", { position: 1, type: "table", title: "Waiting on you", source: { query: "questions.open" },
    data: { query: "questions.open", shape: "rows", groups: [], rows: [] } }),
  dashBlock("b3", { position: 2, type: "planner", title: "Planner's summary", span: 2 }),
];

const remoteIdle = { available: true, paired: false, enabled: false, state: "unpaired" as const, since: "", remote_workspace_name: "", local_workspace_id: "", local_workspace_name: "", device_id: "", last_error: "", pending: 0 };

export const defaultNotifications = (): NotificationsOut => ({
  settings: { enabled: true, events: { needs_you: true, done: true, blocked: true, planner_reply: true, message: true }, muted_workspaces: [], sound: "off" },
  status: { permission: "allowed", alert_style: "banner" },
  events: ["needs_you", "done", "blocked", "planner_reply", "message"],
});

export const defaultVoice = (): VoiceSettings => ({
  enabled: false, voice: "aria", engines: ["kokoro", "say"], kokoro_url: "", voices: {}, speed: 1, volume: 0.8,
  events: { question: true, gate: true, planner_reply: true, done: true, blocked: true, speak: true },
  reply_mode: "always", quiet_hours: { enabled: false, from: "22:00", to: "08:00" }, workspaces: {},
});

export const defaultDevices = (): Pick<VoiceDevices, "inputs" | "outputs"> => ({
  inputs: [{ uid: "BuiltInMic", name: "MacBook Microphone", transport: "builtin", default: true }, { uid: "usb-1", name: "Acme USB Mic", transport: "usb", default: false }],
  outputs: [{ uid: "BuiltInSpeaker", name: "MacBook Speakers", transport: "builtin", default: true }, { uid: "bt-1", name: "Beta Buds", transport: "bluetooth", default: false, headphones: true }],
});
export const defaultDictation = (): DictationStatus => ({ model: { installed: false, installing: false, done: 0, total: 190983779, dir: "/tmp/voice/models" } });

const MB = 1 << 20;
/** An empty board's memory: Hadron alone on a 16 GB Mac. Tests fill in cards with memCard. */
export function defaultMemory(): MemoryStatus {
  const hadron: MemGroup = { session_id: "", workspace_id: "", kind: "hadron", name: "Hadron", pid: 10, footprint: 95 * MB, peak: 95 * MB, count: 1, procs: [{ pid: 10, ppid: 1, start: 1, name: "Hadron", footprint: 95 * MB, peak: 95 * MB }] };
  return {
    at: ts, system: { total: 16 * 1024 * MB, available: 6 * 1024 * MB, wired: 2 * 1024 * MB, compressed: 1024 * MB, swap_total: 0, swap_used: 0, pressure: "normal" },
    totals: { hadron: 95 * MB, cards: 0, sessions: 0, left: 0, board: 95 * MB, others: 3 * 1024 * MB },
    hadron, cards: [], sessions: [], left: [], others: [{ name: "Acme VM", footprint: 3 * 1024 * MB, count: 2 }],
  };
}
/** A card's memory entry: a running session of mb megabytes in one claude process. */
export const memCard = (cardId: string, nick: string, mb: number, over: Partial<MemCard> = {}): MemCard => ({
  card_id: cardId, workspace_id: "w1", nick, priority: "normal", liveness: "idle", footprint: mb * MB, left: 0,
  session: { session_id: "s-" + cardId, workspace_id: "w1", card_id: cardId, kind: "card", name: nick, pid: 100, footprint: mb * MB, peak: mb * MB, count: 1, procs: [{ pid: 100, ppid: 10, start: 5, name: "claude", footprint: mb * MB, peak: mb * MB }] },
  ...over,
});

export const state: {
  dash: BlockView[];
  fx: Fixture;
  schema: FieldEntry[];
  views: View[];
  rules: Rule[];
  routines: Routine[];
  chipColors: ChipColors;
  ruleLog: RuleLogEntry[];
  dryRun: DryRunItem[];
  prompts: Record<PromptKind, PromptInfo>;
  /** what filter_eval answers; null means "every card matching the vals and q" */
  filterError: string;
  update: ReturnType<typeof idleUpdate>;
  /** what changelog_get answers as `show` */
  changelogShow: boolean;
  attachSeq?: number;
  profiles: LaunchProfile[];
  /** the planner's launch profile name, by workspace id */
  plannerProfile: Record<string, string>;
  policyGlobal: string;
  /** a workspace's own planner policy, by workspace id */
  policyOverride: Record<string, string>;
  /** what sessions_running answers: the running sessions ("planner" or a nick) and the restore setting */
  running: { sessions: string[]; restore_on_launch: boolean };
  /** session_status by card id; planner_get reads "planner". A card with no entry has never run. */
  sessions: Record<string, SessionStatus>;
  mcp: McpInfo;
  mcpCalls: McpCall[];
  /** every message, any channel */
  messages: Message[];
  questions: Question[];
  chips: Record<string, { path: string; label: string; value: unknown }[]>;
  integrations: ScriptView[];
  integrationLogs: ScriptLog[];
  links: Link[];
  remoteSessions: RemoteSession[];
  /** what remote_status answers; the remote_* fakes change it */
  remote: RemoteStatus;
  models: ModelOption[];
  /** what session_commands_list answers */
  commands: SlashCommand[];
  /** the folder files_search searches, filtered by a plain substring */
  files: FileHit[];
  /** the Sessions space's free sessions */
  free: FreeSession[];
  notifications: NotificationsOut;
  voice: VoiceSettings;
  dictation: DictationStatus;
  /** the Mac's microphones and speakers, as voice_devices lists them */
  devices: Pick<VoiceDevices, "inputs" | "outputs">;
  /** what dictationStop answers */
  dictationText: string;
  reduceTransparency: boolean;
  /** what memory_status answers */
  memory: MemoryStatus;
} = { memory: defaultMemory(), reduceTransparency: false, notifications: defaultNotifications(), voice: defaultVoice(), dictation: defaultDictation(), devices: defaultDevices(), dictationText: "", free: [], dash: defaultDash(), fx: defaultFixture(), schema: defaultSchema(), views: [], rules: [], routines: [], chipColors: { palette: [], rules: [], plain: [] }, ruleLog: [], dryRun: [], prompts: defaultPrompts(), filterError: "", update: idleUpdate(), changelogShow: false, profiles: defaultProfiles(), plannerProfile: {}, policyGlobal: "decisions_only", policyOverride: {}, running: { sessions: [], restore_on_launch: true }, sessions: {},
  mcp: { running: true, url: "http://127.0.0.1:47820/mcp", port: 47820, token: "tok-0123456789abcdef", tool_count: 61, connect_command: "" },
  mcpCalls: [],
  messages: [],
  questions: [],
  chips: {},
  integrations: [],
  integrationLogs: [],
  links: [],
  remoteSessions: [],
  remote: { ...remoteIdle },
  models: defaultModels(),
  commands: defaultCommands(),
  files: defaultFiles(),
};
// Themes: a few built-ins with a handful of tokens, and the choice.
type FakeTheme = { id: string; name: string; mode: "light" | "dark"; builtin: boolean; tokens: Record<string, string> };
const fakeTheme = (id: string, name: string, mode: "light" | "dark", bg: string, fg: string, acc: string): FakeTheme => ({ id, name, mode, builtin: true, tokens: { bg, fg, acc, card: bg, term: "#101010", tfg: "#fefefe" } });
const defaultThemes = (): { themes: FakeTheme[]; active: { theme: string; light: string; dark: string } } => ({
  themes: [
    fakeTheme("classic-light", "Classic Light", "light", "#fbfbf8", "#1d2330", "#24408e"),
    fakeTheme("classic-dark", "Classic Dark", "dark", "#1b1a18", "#ece8df", "#8fa3e8"),
    fakeTheme("nucleus", "Nucleus", "light", "#f7f8fb", "#121726", "#2346c8"),
    fakeTheme("deep-space", "Deep Space", "dark", "#0b0e17", "#e6e9f5", "#7c9cff"),
  ],
  active: { theme: "system", light: "classic-light", dark: "classic-dark" },
});
export const themes = defaultThemes();
const SETTING_GLASS = "ui.glass_chats";
const THEME_GROUPS = [{ name: "Surfaces", tokens: ["bg", "card"] }, { name: "Text", tokens: ["fg"] }, { name: "Accent and states", tokens: ["acc"] }, { name: "Glass chats", tokens: ["glass", "bubble-me"], alpha: true }, { name: "Terminal", tokens: ["term", "tfg"] }];

export const reset = (fx: Fixture = defaultFixture()) => {
  Object.assign(themes, defaultThemes());
  state.update = idleUpdate();
  state.changelogShow = false;
  state.attachSeq = 0;
  state.dash = defaultDash();
  state.schema = defaultSchema();
  state.views = [];
  state.rules = [];
  state.routines = [];
  state.chipColors = { palette: [], rules: [], plain: [] };
  state.ruleLog = [];
  state.dryRun = [];
  state.prompts = defaultPrompts();
  state.filterError = "";
  state.mcpCalls = [];
  state.messages = [];
  state.questions = [];
  state.chips = {};
  state.integrations = [];
  state.integrationLogs = [];
  state.links = [];
  state.remoteSessions = [];
  state.remote = { ...remoteIdle };
  state.models = defaultModels();
  state.commands = defaultCommands();
  state.files = defaultFiles();
  state.profiles = defaultProfiles();
  state.plannerProfile = {};
  state.policyGlobal = "decisions_only";
  state.policyOverride = {};
  state.running = { sessions: [], restore_on_launch: true };
  state.sessions = { planner: running("sess-planner", { liveness: "working" }) };
  state.fx = fx;
  state.free = [];
  state.memory = defaultMemory();
  state.reduceTransparency = false;
  state.notifications = defaultNotifications();
  state.voice = defaultVoice();
  state.dictation = defaultDictation();
  state.devices = defaultDevices();
  state.dictationText = "";
  freeSeq = 0;
  for (const f of Object.values(fns)) f.mockClear();
};

const allCols = () => Object.values(state.fx.columns).flat();
const allCards = () => Object.values(state.fx.cards).flat();
const clone = <T,>(v: T): T => structuredClone(v);

const policyInfo = (id: string) => {
  const override = state.policyOverride[id];
  return {
    policy: override ?? state.policyGlobal, source: override ? "workspace" : "global", global: state.policyGlobal,
    ...(override ? { override } : {}), options: ["allow_all", "decisions_only", "ask_for_prd", "user_only"],
  } as never;
};

let freeSeq = 0;
export const freeRow = (id: string, over: Partial<FreeSession> = {}): FreeSession => ({
  id, created_at: ts, updated_at: ts, name: "", kind: "shell", command: "/bin/zsh", cwd: "/Users/you/code", workspace_id: "", pid: 100, status: "running", exit_code: 0,
  claude_session_id: "", started_at: ts, ended_at: null, restore: true, running: true, liveness: "idle", program: "zsh", ...over,
});
const findFree = (ref: string) => {
  const f = state.free.find((x) => x.id === ref || x.name === ref);
  if (!f) throw new Error(`no free session is called "${ref}"`);
  return f;
};

// ---- card groups: dashboard blocks of type "group" whose source.cards lists card ids ----
const groupBlock = (ref: string) => {
  const b = state.dash.find((x) => x.type === "group" && (x.id === ref || x.title.toLowerCase() === ref.toLowerCase()));
  if (!b) throw new Error(`no card group "${ref}"`);
  return b;
};
const groupOut = (b: BlockView) => ({ id: b.id, title: b.title, span: b.span, position: b.position, cards: (b.source.cards ?? []).map((id) => ({ id })) });
const setCards = (b: BlockView, cards: string[]) => {
  b.source = { ...b.source, cards };
};
const place = (list: string[], id: string, pos?: number) => {
  const rest = list.filter((x) => x !== id);
  const at = pos === undefined || pos < 0 || pos > rest.length ? rest.length : pos;
  return [...rest.slice(0, at), id, ...rest.slice(at)];
};
const fns = {
  card_group_list: vi.fn(async (a: { card?: string } = {}) => state.dash.filter((b) => b.type === "group" && (!a.card || (b.source.cards ?? []).includes(a.card))).map(groupOut)),
  card_group_create: vi.fn(async (a: { title: string; cards?: string[] }) => {
    const b = dashBlock("g" + (state.dash.length + 1), { type: "group", title: a.title, source: { cards: a.cards ?? [] }, position: state.dash.length, data: { query: "group.cards", shape: "rows", groups: [], rows: [] } });
    state.dash.push(b);
    return groupOut(b);
  }),
  card_group_add: vi.fn(async (a: { group: string; cards: string[]; position?: number }) => {
    const b = groupBlock(a.group);
    let list = b.source.cards ?? [];
    for (const c of a.cards) list = place(list, c, a.position);
    setCards(b, list);
    return groupOut(b);
  }),
  card_group_remove: vi.fn(async (a: { group: string; cards: string[] }) => {
    const b = groupBlock(a.group);
    setCards(b, (b.source.cards ?? []).filter((x) => !a.cards.includes(x)));
    return groupOut(b);
  }),
  card_group_move: vi.fn(async (a: { card: string; from?: string; to: string; position?: number; copy?: boolean }) => {
    const to = groupBlock(a.to);
    setCards(to, place(to.source.cards ?? [], a.card, a.position));
    if (a.from && a.from !== a.to && !a.copy) {
      const from = groupBlock(a.from);
      setCards(from, (from.source.cards ?? []).filter((x) => x !== a.card));
    }
    return [groupOut(to)];
  }),
  free_session_list: vi.fn(async () => ({ sessions: clone(state.free), default_cwd: "/Users/you/code" })),
  free_session_start: vi.fn(async (a: { kind?: "shell" | "claude"; cwd?: string; name?: string; workspace_id?: string }) => {
    const f = freeRow(`f${++freeSeq}`, { kind: a.kind ?? "shell", cwd: a.cwd ?? "/Users/you/code", name: a.name ?? "", workspace_id: a.workspace_id ?? "", program: a.kind === "claude" ? "claude" : "zsh" });
    state.free.push(f);
    return clone(f);
  }),
  free_session_send: vi.fn(async (a: { session: string }) => clone(findFree(a.session))),
  free_session_read_screen: vi.fn(async () => ({ running: true, liveness: "idle", screen: "" })),
  free_session_stop: vi.fn(async (a: { session: string; close?: boolean }) => {
    const f = findFree(a.session);
    if (a.close) state.free = state.free.filter((x) => x !== f);
    else Object.assign(f, { running: false, status: "exited", liveness: "ended" });
    return { id: f.id, stopped: true, closed: !!a.close };
  }),
  free_session_restart: vi.fn(async (a: { session: string }) => clone(Object.assign(findFree(a.session), { running: true, status: "running", liveness: "idle" }))),
  free_session_update: vi.fn(async (a: { session: string; name?: string; workspace_id?: string }) => {
    const f = findFree(a.session);
    if (a.name !== undefined) f.name = a.name;
    if (a.workspace_id !== undefined) f.workspace_id = a.workspace_id;
    return clone(f);
  }),
  free_session_to_card: vi.fn(async (a: { session: string; nick: string; workspace_id?: string }) => {
    const f = findFree(a.session);
    state.free = state.free.filter((x) => x !== f);
    const w = a.workspace_id ?? "w1";
    const c = card(`c-${f.id}`, w, state.fx.columns[w][0].id, a.nick, 99);
    (state.fx.cards[w] ??= []).push(c);
    return { card: clone(c), status: running(f.id), warning: "" };
  }),
  app_status: vi.fn(async () => ({ version: state.fx.version, home: "/tmp", actions: 25, schema_version: 1 })),
  settings_get: vi.fn(async () => clone(state.fx.settings)),
  app_quit: vi.fn(async () => ({ quitting: true })),
  sound_preview: vi.fn(async (a: { sound: string; volume?: number }) => ({ played: a.sound, volume: a.volume ?? 0.6 })),
  settings_update: vi.fn(async (a: { values: Record<string, unknown> }) => {
    Object.assign(state.fx.settings, a.values);
    return clone(state.fx.settings);
  }),
  sessions_running: vi.fn(async () => ({ count: state.running.sessions.length, sessions: [...state.running.sessions], restore_on_launch: state.running.restore_on_launch })),
  workspace_list: vi.fn(async (a: { include_archived?: boolean } = {}) => clone(state.fx.workspaces.filter((w) => a.include_archived || !w.archived))),
  workspace_get: vi.fn(async (a: { workspace_id: string }) => clone(state.fx.workspaces.find((w) => w.id === a.workspace_id)!)),
  workspace_create: vi.fn(async (a: { name: string; template?: string }) => {
    const w = ws("new-" + a.name, a.name, { position: state.fx.workspaces.length });
    state.fx.workspaces.push(w);
    state.fx.columns[w.id] = [col("n1-" + w.id, w.id, "To do", "backlog", 0)];
    state.fx.cards[w.id] = [];
    return clone(w);
  }),
  workspace_update: vi.fn(async (a: { workspace_id?: string; default_model?: string; name?: string; position?: number } = {}) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    if (a.default_model !== undefined) w.default_model = a.default_model;
    if (a.name !== undefined) w.name = a.name;
    if (a.position !== undefined) {
      const live = state.fx.workspaces.filter((x) => !x.archived && x.id !== w.id);
      live.splice(Math.min(a.position, live.length), 0, w);
      const order = [...live, ...state.fx.workspaces.filter((x) => x.archived && x.id !== w.id)];
      order.forEach((x, i) => (x.position = i));
      state.fx.workspaces = order;
    }
    return clone(w);
  }),
  workspace_archive: vi.fn(async (a: { workspace_id: string; archived?: boolean }) => {
    const live = state.fx.workspaces.filter((x) => !x.archived);
    const w = state.fx.workspaces.find((x) => x.id === a.workspace_id)!;
    const archived = a.archived ?? true;
    if (archived && live.length < 2) throw new Error(`workspace "${w.name}" is the only one in the tab bar, and Hadron needs one. Create another workspace first`);
    if (archived && state.fx.settings.active_workspace === w.id) {
      const at = live.findIndex((x) => x.id === w.id);
      state.fx.settings.active_workspace = (live[at + 1] ?? live[at - 1]).id;
    }
    w.archived = archived;
    if (!archived) state.fx.workspaces = [...state.fx.workspaces.filter((x) => x.id !== w.id), w];
    return clone(w);
  }),
  workspace_delete: vi.fn(async (a: { workspace_id: string; dry_run?: boolean }) => {
    const live = state.fx.workspaces.filter((x) => !x.archived);
    const w = state.fx.workspaces.find((x) => x.id === a.workspace_id)!;
    if (live.length < 2) throw new Error(`workspace "${w.name}" is the only one in the tab bar, and Hadron needs one. Create another workspace first`);
    const counts = {
      cards: (state.fx.cards[w.id] ?? []).length,
      sessions: Object.values(state.sessions).filter((x) => x.workspace_id === w.id).length,
      running_sessions: state.running.sessions.length,
      messages: state.messages.filter((m) => m.workspace_id === w.id).length,
      questions: state.questions.filter((q) => q.workspace_id === w.id).length,
    };
    const active = typeof state.fx.settings.active_workspace === "string" ? state.fx.settings.active_workspace : "w1";
    if (a.dry_run) return { workspace: clone(w), deleted: false, active_id: active, ...counts };
    if (active === w.id) {
      const at = live.findIndex((x) => x.id === w.id);
      state.fx.settings.active_workspace = (live[at + 1] ?? live[at - 1]).id;
    }
    state.fx.workspaces = state.fx.workspaces.filter((x) => x.id !== w.id);
    return { workspace: clone(w), deleted: true, active_id: state.fx.settings.active_workspace as string, ...counts };
  }),
  workspace_switch: vi.fn(async (a: { workspace_id: string }) => {
    state.fx.settings.active_workspace = a.workspace_id;
    return clone(state.fx.workspaces.find((w) => w.id === a.workspace_id)!);
  }),
  column_list: vi.fn(async (a: { workspace_id?: string } = {}) => clone([...(state.fx.columns[a.workspace_id ?? "w1"] ?? [])].sort((x, y) => x.position - y.position))),
  column_create: vi.fn(async (a: { workspace_id?: string; name: string; role?: Role }) => {
    const wsId = a.workspace_id ?? "w1";
    const c = col("new-col", wsId, a.name, a.role ?? "", state.fx.columns[wsId].length);
    state.fx.columns[wsId].push(c);
    return clone(c);
  }),
  column_update: vi.fn(async (a: { column_id: string; name?: string; role?: Role; wip?: number; fold?: boolean }) => {
    const c = allCols().find((x) => x.id === a.column_id)!;
    const { column_id: _id, ...patch } = a;
    void _id;
    Object.assign(c, patch);
    return clone(c);
  }),
  column_reorder: vi.fn(async (a: { workspace_id?: string; column_ids: string[] }) => {
    const wsId = a.workspace_id ?? "w1";
    state.fx.columns[wsId] = a.column_ids.map((id, i) => ({ ...state.fx.columns[wsId].find((c) => c.id === id)!, position: i }));
    return clone(state.fx.columns[wsId]);
  }),
  column_delete: vi.fn(async (a: { column_id: string }) => {
    const c = allCols().find((x) => x.id === a.column_id)!;
    const list = state.fx.columns[c.workspace_id];
    const target = list.find((x) => x.id !== c.id)!;
    const moved = state.fx.cards[c.workspace_id].filter((k) => k.column_id === c.id);
    moved.forEach((k) => (k.column_id = target.id));
    state.fx.columns[c.workspace_id] = list.filter((x) => x.id !== c.id);
    return { deleted: clone(c), moved_to: clone(target), card_count: moved.length };
  }),
  card_list: vi.fn(async (a: { workspace_id?: string } = {}) => clone((state.fx.cards[a.workspace_id ?? "w1"] ?? []).filter((c) => !c.archived))),
  card_get: vi.fn(async (a: { card_id: string }) => clone(allCards().find((c) => c.id === a.card_id)!)),
  card_create: vi.fn(async (a: { workspace_id?: string; nick: string; key?: string; column_id?: string; launch_profile?: string; prompt?: string; model?: string }) => {
    const wsId = a.workspace_id ?? "w1";
    const c = card("new-card", wsId, a.column_id ?? state.fx.columns[wsId][0].id, a.nick, 99, { key: a.key ?? "", launch_profile: a.launch_profile ?? "", prompt: a.prompt ?? "", model: a.model ?? "" });
    state.fx.cards[wsId].push(c);
    return clone(c);
  }),
  card_update: vi.fn(async (a: { card_id: string } & Partial<Card>) => {
    const c = allCards().find((x) => x.id === a.card_id)!;
    const { card_id: _id, ...patch } = a;
    void _id;
    Object.assign(c, patch);
    return clone(c);
  }),
  card_move: vi.fn(async (a: { card_id: string; column_id: string; position?: number }) => {
    const c = allCards().find((x) => x.id === a.card_id)!;
    const list = state.fx.cards[c.workspace_id];
    const rest = list.filter((x) => x.column_id === a.column_id && x.id !== c.id).sort((x, y) => x.position - y.position);
    rest.splice(a.position ?? rest.length, 0, c);
    c.column_id = a.column_id;
    rest.forEach((x, i) => (x.position = i));
    return clone(c);
  }),
  card_archive: vi.fn(async (a: { card_id: string }) => {
    const c = allCards().find((x) => x.id === a.card_id)!;
    c.archived = true;
    return clone(c);
  }),
  card_delete: vi.fn(async (a: { card_id: string }) => {
    const c = allCards().find((x) => x.id === a.card_id)!;
    state.fx.cards[c.workspace_id] = state.fx.cards[c.workspace_id].filter((x) => x.id !== c.id);
    return clone(c);
  }),
  ui_panel_collapse: vi.fn(async (a: { workspace_id?: string; panel: "planner" | "card"; collapsed: boolean }) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    w.ui = { ...w.ui, collapsed: { ...w.ui.collapsed, [a.panel]: a.collapsed } };
    if (a.collapsed && w.ui.full === a.panel) delete w.ui.full;
    return clone(w);
  }),
  ui_fullscreen: vi.fn(async (a: { workspace_id?: string; panel?: "planner" | "card" | "" }) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    if (a.panel) w.ui = { ...w.ui, full: a.panel };
    else delete w.ui.full;
    return clone(w);
  }),
  ui_main_view: vi.fn(async (a: { workspace_id?: string; view: "board" | "dashboard" | "sessions" }) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    w.ui = { ...w.ui, main_view: a.view };
    return clone(w);
  }),
  models_list: vi.fn(async (a: { workspace_id?: string } = {}) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    return { models: clone(state.models), workspace_id: w.id, default_model: w.default_model, planner_model: w.planner_model, order: "card, launch profile, workspace default, Claude's own default" };
  }),
  models_set: vi.fn(async (a: { models: ModelOption[] }) => {
    state.models = clone(a.models);
    const w = state.fx.workspaces[0];
    return { models: clone(state.models), workspace_id: w.id, default_model: w.default_model, planner_model: w.planner_model, order: "" };
  }),
  card_set_model: vi.fn(async (a: { card: string; model: string }) => {
    const c = allCards().find((x) => x.id === a.card || x.nick === a.card)!;
    c.model = a.model;
    return { card: clone(c), model: a.model, source: "card", typed: false, note: "It applies the next time the session starts." };
  }),
  planner_set_model: vi.fn(async (a: { workspace_id?: string; model: string }) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    w.planner_model = a.model;
    return { model: a.model, source: "planner", typed: false, note: "It applies the next time the planner starts." };
  }),
  launch_profile_list: vi.fn(async () => clone(state.profiles)),
  planner_get: vi.fn(async (a: { workspace_id?: string } = {}) => ({ ...clone(state.sessions.planner ?? { ...running("", { liveness: "none", running: false }), session: null }), launch_profile: state.plannerProfile[a.workspace_id ?? "w1"] ?? "" })),
  planner_set_profile: vi.fn(async (a: { workspace_id?: string; launch_profile?: string }) => {
    state.plannerProfile[a.workspace_id ?? "w1"] = a.launch_profile ?? "";
    return { ...clone(state.sessions.planner), launch_profile: a.launch_profile ?? "" };
  }),
  planner_stop: vi.fn(async () => clone(state.sessions.planner)),
  planner_policy_get: vi.fn(async (a: { workspace_id?: string } = {}) => policyInfo(a.workspace_id ?? "w1")),
  planner_policy_set: vi.fn(async (a: { policy: string; workspace_id?: string }) => {
    const id = a.workspace_id ?? "w1";
    if (a.policy === "inherit") delete state.policyOverride[id];
    else state.policyOverride[id] = a.policy;
    return policyInfo(id);
  }),
  planner_start: vi.fn(async () => clone(state.sessions.planner)),
  planner_restart: vi.fn(async () => clone(state.sessions.planner)),
  session_status: vi.fn(async (a: { card: string }) => clone(state.sessions[a.card] ?? { ...running("", { liveness: "none", running: false, card_id: a.card }), session: null })),
  session_start: vi.fn(async (a: { card: string }) => clone(state.sessions[a.card] ?? running("sess-" + a.card))),
  session_restart: vi.fn(async (a: { card: string }) => clone(state.sessions[a.card] ?? running("sess-" + a.card))),
  session_stop: vi.fn(async (a: { card: string }) => clone(state.sessions[a.card] ?? running("sess-" + a.card, { running: false }))),
  session_sleep: vi.fn(async (a: { card: string }) => clone(running("sess-" + a.card, { card_id: a.card, running: false, liveness: "asleep", asleep: true }))),
  session_wake: vi.fn(async (a: { card: string }) => clone(running("sess-" + a.card + "-awake", { card_id: a.card }))),
  session_sleep_status: vi.fn(async () => ({ sleep_after_minutes: 30, memory_guard: true, pressure: "normal", awake: [], asleep: [] })),
  memory_status: vi.fn(async () => clone(state.memory)),
  process_stop: vi.fn(async (a: { pid: number; start: number }) => {
    const l = state.memory.left.find((x) => x.pid === a.pid && x.start === a.start);
    if (!l) throw new Error(`process ${a.pid} is not a process a card left running`);
    state.memory.left = state.memory.left.filter((x) => x !== l);
    return { stopped: clone(l), note: `Stopped ${l.name} (${l.pid}), left running by ${l.owner}.` };
  }),
  session_menu: vi.fn(async () => ({ open: false })),
  session_menu_answer: vi.fn(async () => ({ keys: [] })),
  chat_read: vi.fn(async (a: { channel: string; limit?: number }) => {
    const all = state.messages.filter((m) => m.channel === a.channel);
    return clone(a.limit && all.length > a.limit ? all.slice(-a.limit) : all);
  }),
  chat_send: vi.fn(async (a: { workspace_id?: string; channel: string; text: string }) => {
    const m = message({ id: "m" + (state.messages.length + 1), workspace_id: a.workspace_id ?? "w1", channel: a.channel, author: "you", text: a.text });
    state.messages.push(m);
    return clone(m);
  }),
  chat_command: vi.fn(async (a: { workspace_id?: string; channel: string; text: string }) => {
    const key = a.channel === "planner" ? "planner" : a.channel.slice("card:".length);
    if (!state.sessions[key]?.running) throw new Error(`${key === "planner" ? "the planner" : `card "${key}"`} has no session yet. Start it with ${key === "planner" ? "planner_start" : "session_start"}`);
    const m = message({ id: "m" + (state.messages.length + 1), workspace_id: a.workspace_id ?? "w1", channel: a.channel, author: "you", kind: "command", text: a.text });
    state.messages.push(m);
    return clone(m);
  }),
  session_commands_list: vi.fn(async () => clone(state.commands)),
  files_search: vi.fn(async (a: { q?: string; limit?: number }) => {
    const q = (a.q ?? "").toLowerCase();
    return clone(state.files.filter((f) => [...q].every((ch) => f.path.toLowerCase().includes(ch))).slice(0, a.limit ?? 50));
  }),
  question_list: vi.fn(async (a: { workspace_id?: string; card?: string; status?: string }) =>
    clone(state.questions.filter((q) => (!a.workspace_id || q.workspace_id === a.workspace_id) && (!a.card || q.card_id === a.card) && (!a.status || q.status === a.status))),
  ),
  question_answer: vi.fn(async (a: { question_id: string; selections?: string[]; notes?: string }) => {
    const q = state.questions.find((x) => x.id === a.question_id)!;
    q.status = "answered";
    q.answer = { selections: a.selections ?? [], notes: a.notes ?? "", via: "you" };
    return clone(q);
  }),
  field_schema_get: vi.fn(async () => ({ fields: clone(state.schema), namespaces: ["card", "custom"] })),
  filter_eval: vi.fn(async (a: { workspace_id?: string; expr?: string; vals?: Record<string, string>; q?: string }) => {
    if (state.filterError && a.expr) throw new Error(state.filterError);
    const cards = state.fx.cards[a.workspace_id ?? "w1"] ?? [];
    const ids = cards.filter((c) => (!a.vals || Object.entries(a.vals).every(([p, v]) => !v || (p === "card.assignee" ? c.assignee === v : String(c.fields[p.split(".")[1]] ?? "") === v))) && (!a.q || c.nick.includes(a.q))).map((c) => c.id);
    return { card_ids: ids };
  }),
  filter_bar_set: vi.fn(async (a: { workspace_id?: string; fields: string[] }) => {
    const w = state.fx.workspaces.find((x) => x.id === (a.workspace_id ?? "w1"))!;
    w.filter_bar = a.fields;
    return clone(w);
  }),
  view_list: vi.fn(async () => clone(state.views)),
  view_save: vi.fn(async (a: { workspace_id?: string; name: string; filters: FilterSpec }) => {
    const v: View = { id: "v" + (state.views.length + 1), created_at: ts, updated_at: ts, workspace_id: a.workspace_id ?? "w1", name: a.name, filters: a.filters, position: state.views.length };
    state.views.push(v);
    return clone(v);
  }),
  view_delete: vi.fn(async (a: { view_id: string }) => {
    const v = state.views.find((x) => x.id === a.view_id)!;
    state.views = state.views.filter((x) => x.id !== a.view_id);
    return clone(v);
  }),
  chip_color_list: vi.fn(async () => clone(state.chipColors)),
  sound_play: vi.fn(async (_a: { sound: string }) => ({ played: true, volume: 0.6 })),
  ui_display_get: vi.fn(async (): Promise<UIDisplay> => {
    const on = state.fx.settings[SETTING_GLASS] !== false;
    const t = typeof state.fx.settings["ui.glass_transparency"] === "number" ? (state.fx.settings["ui.glass_transparency"] as number) : 60;
    const glass_scale = Math.round((1 - (0.6 * t) / 100) * 1000) / 1000;
    return { glass_chats: on, reduce_transparency: state.reduceTransparency, glass: !on ? "off" : state.reduceTransparency ? "solid" : "on", glass_transparency: t, glass_scale };
  }),
  theme_list: vi.fn(async () => clone({ themes: themes.themes, groups: THEME_GROUPS, active: themes.active })),
  theme_set: vi.fn(async (a: { theme?: string; light?: string; dark?: string }) => {
    for (const id of [a.theme, a.light, a.dark]) if (id && id !== "system" && !themes.themes.some((t) => t.id === id)) throw new Error(`no such theme "${id}"`);
    themes.active = { ...themes.active, ...Object.fromEntries(Object.entries(a).filter(([, v]) => v)) };
    return clone(themes.active);
  }),
  theme_save: vi.fn(async (a: { theme: { id?: string; name: string; mode: "light" | "dark"; tokens: Record<string, string> } }) => {
    const id = a.theme.id || a.theme.name.toLowerCase().replace(/[^a-z0-9]+/g, "-");
    const t: FakeTheme = { ...a.theme, id, builtin: false };
    themes.themes = [...themes.themes.filter((x) => x.id !== id), t];
    return clone(t);
  }),
  theme_import: vi.fn(async (a: { json?: string; name?: string }) => {
    const v = JSON.parse(a.json ?? "{}") as { name?: string; type?: string; colors?: Record<string, string> };
    if (!v.colors) throw new Error("this file is not a VS Code colour theme");
    const t: FakeTheme = { id: (a.name || v.name || "imported").toLowerCase().replace(/[^a-z0-9]+/g, "-"), name: a.name || v.name || "Imported", mode: v.type === "light" ? "light" : "dark", builtin: false, tokens: { bg: v.colors["editor.background"] ?? "#000000", fg: v.colors["editor.foreground"] ?? "#ffffff" } };
    themes.themes.push(t);
    return clone(t);
  }),
  theme_export: vi.fn(async (a: { id: string }) => ({ path: `/Users/me/Downloads/${a.id}.hadron-theme.json`, json: "{}" })),
  theme_delete: vi.fn(async (a: { id: string }) => {
    themes.themes = themes.themes.filter((t) => t.id !== a.id);
    if (themes.active.theme === a.id) themes.active.theme = "system";
    return clone(themes.active);
  }),
  chip_color_set: vi.fn(async (a: { path: string; value: string; color?: string }) => {
    const cc = state.chipColors;
    cc.rules = cc.rules.filter((r) => !(r.path === a.path && r.value === a.value));
    if (a.color) cc.rules.push({ path: a.path, value: a.value, color: a.color as ChipColors["rules"][number]["color"] });
    return clone(cc);
  }),
  chip_color_auto_set: vi.fn(async (a: { path: string; auto: boolean }) => {
    const cc = state.chipColors;
    cc.plain = cc.plain.filter((p) => p !== a.path);
    if (!a.auto) cc.plain.push(a.path);
    return clone(cc);
  }),
  routine_list: vi.fn(async () => clone(state.routines)),
  routine_create: vi.fn(async (a: { workspace_id?: string; name: string; cron?: string; every_minutes?: number; target?: Routine["target"]; card?: string; prompt: string; enabled?: boolean; catch_up?: boolean }) => {
    const r: Routine = { id: "rt" + (state.routines.length + 1), created_at: ts, updated_at: ts, workspace_id: a.workspace_id ?? "w1", name: a.name, enabled: a.enabled ?? true,
      cron: a.cron ?? "", every_minutes: a.every_minutes ?? 0, target: a.target ?? (a.card ? "card" : "planner"), card_id: a.card ?? "", prompt: a.prompt, catch_up: a.catch_up ?? true,
      next_run_at: "2026-11-11T12:00:00Z", last_run_at: null, last_result: "" };
    state.routines.push(r);
    return clone(r);
  }),
  routine_update: vi.fn(async (a: { routine_id: string; name?: string; cron?: string; every_minutes?: number; target?: Routine["target"]; card?: string; prompt?: string; enabled?: boolean; catch_up?: boolean }) => {
    const r = state.routines.find((x) => x.id === a.routine_id)!;
    if (a.name !== undefined) r.name = a.name;
    if (a.cron) [r.cron, r.every_minutes] = [a.cron, 0];
    if (a.every_minutes) [r.cron, r.every_minutes] = ["", a.every_minutes];
    if (a.target) [r.target, r.card_id] = [a.target, a.target === "card" ? (a.card ?? r.card_id) : ""];
    if (a.prompt !== undefined) r.prompt = a.prompt;
    if (a.catch_up !== undefined) r.catch_up = a.catch_up;
    if (a.enabled !== undefined) [r.enabled, r.next_run_at] = [a.enabled, a.enabled ? "2026-11-11T12:00:00Z" : null];
    return clone(r);
  }),
  routine_delete: vi.fn(async (a: { routine_id: string }) => {
    state.routines = state.routines.filter((x) => x.id !== a.routine_id);
    return { deleted: a.routine_id };
  }),
  routine_run: vi.fn(async (a: { routine_id: string }) => {
    const r = state.routines.find((x) => x.id === a.routine_id)!;
    [r.last_run_at, r.last_result] = ["2026-11-10T12:00:00Z", "sent the prompt to the running session"];
    return clone(r);
  }),
  rule_list: vi.fn(async () => clone(state.rules)),
  rule_create: vi.fn(async (a: { workspace_id?: string; name: string; trigger: Rule["trigger"]; condition?: string; actions: Rule["actions"] }) => {
    const r: Rule = { id: "r" + (state.rules.length + 1), created_at: ts, updated_at: ts, workspace_id: a.workspace_id ?? "w1", position: state.rules.length, name: a.name, enabled: true, trigger: a.trigger, condition: a.condition ?? "", actions: a.actions, builtin: false };
    state.rules.push(r);
    return clone(r);
  }),
  rule_update: vi.fn(async (a: { rule_id: string; enabled?: boolean }) => {
    const r = state.rules.find((x) => x.id === a.rule_id)!;
    if (a.enabled !== undefined) r.enabled = a.enabled;
    return clone(r);
  }),
  rule_reorder: vi.fn(async (a: { rule_ids: string[] }) => {
    state.rules = a.rule_ids.map((id, i) => ({ ...state.rules.find((r) => r.id === id)!, position: i }));
    return clone(state.rules);
  }),
  rule_delete: vi.fn(async (a: { rule_id: string }) => {
    const r = state.rules.find((x) => x.id === a.rule_id)!;
    state.rules = state.rules.filter((x) => x.id !== a.rule_id);
    return clone(r);
  }),
  rule_dry_run: vi.fn(async () => clone(state.dryRun)),
  rule_log: vi.fn(async () => clone(state.ruleLog)),
  prompt_get: vi.fn(async (a: { kind: PromptKind }) => clone(state.prompts[a.kind])),
  prompt_set: vi.fn(async (a: { kind: PromptKind; template: string }) => {
    const unknown = [...a.template.matchAll(/\{\{([a-z.]+)\}\}/g)].map((m) => m[1]).filter((v) => !state.prompts[a.kind].variables.includes(v));
    state.prompts[a.kind] = { ...state.prompts[a.kind], template: a.template, custom: true, unknown, warning: unknown.length ? "unknown variable(s) " + unknown.join(", ") : undefined };
    return clone(state.prompts[a.kind]);
  }),
  prompt_reset: vi.fn(async (a: { kind: PromptKind }) => {
    const p = state.prompts[a.kind];
    state.prompts[a.kind] = { ...p, template: p.default, custom: false, unknown: [], warning: undefined };
    return clone(state.prompts[a.kind]);
  }),
  prompt_render: vi.fn(async (a: { kind: PromptKind; template?: string; card?: string }) => {
    const p = state.prompts[a.kind];
    const fill = (t: string) => t.replaceAll("{{workspace.name}}", "Acme").replaceAll("{{card.nick}}", a.card ?? "example-card");
    const tpl = fill(a.template ?? p.template);
    return { text: p.core ? fill(p.core) + "\n\n## Workspace instructions\n\n" + tpl : tpl, unknown: [] as string[] };
  }),
  prompt_layers_get: vi.fn(async (a: { kind: PromptKind; card?: string }) => {
    const p = state.prompts[a.kind];
    const c = a.card ? allCards().find((x) => x.id === a.card || x.nick === a.card) : undefined;
    const fill = (t: string) => t.replaceAll("{{workspace.name}}", "Acme").replaceAll("{{card.nick}}", c?.nick ?? "example-card");
    const layers: PromptLayer[] = [];
    if (p.core) layers.push({ name: "core", title: "Core harness", editable: false, template: p.core, rendered: fill(p.core) });
    layers.push({ name: "workspace", title: "Workspace prompt", editable: true, template: p.template, rendered: fill(p.template) });
    if (c?.prompt) layers.push({ name: "card", title: "Card prompt", editable: true, template: c.prompt, rendered: c.prompt });
    return { kind: a.kind, core_version: p.core_version, layers, text: layers.map((l) => l.rendered ?? "").filter(Boolean).join("\n\n") };
  }),
  hadron_guide: vi.fn(async () => ({ topic: "index", text: "Guide", topics: ["index"], core_version: 3 })),
  mcp_info: vi.fn(async () => clone(state.mcp)),
  mcp_calls: vi.fn(async () => clone(state.mcpCalls)),
  card_chips: vi.fn(async () => clone(state.chips)),
  integration_list: vi.fn(async () => clone(state.integrations)),
  integration_templates: vi.fn(async () => [{ name: "rest", description: "A REST API" }]),
  integration_logs: vi.fn(async () => clone(state.integrationLogs)),
  integration_scaffold: vi.fn(async () => ({})),
  integration_approve: vi.fn(async () => ({})),
  integration_disable: vi.fn(async () => ({})),
  integration_remove: vi.fn(async () => ({})),
  integration_test: vi.fn(async () => ({ ok: true, passed: 0, failed: 0, cases: [], ran_at: "" })),
  integration_read_file: vi.fn(async (a: { path: string }) => ({ path: a.path, content: "// " + a.path })),
  integration_config_set: vi.fn(async () => ({})),
  integration_secret_set: vi.fn(async () => ({})),
  integration_secret_clear: vi.fn(async () => ({})),
  integration_use: vi.fn(async () => ({})),
  integration_discover_set: vi.fn(async (a: { name: string; enabled?: boolean; column?: string; max_per_run?: number; forget?: boolean }) => {
    const i = state.integrations.find((x) => x.name === a.name)!;
    if (i.discover) {
      if (a.enabled !== undefined) i.discover.enabled = a.enabled;
      if (a.column !== undefined) i.discover.column = a.column;
      if (a.max_per_run !== undefined) i.discover.max_per_run = a.max_per_run;
      if (a.forget) i.discover.discovered = 0;
    }
    return clone(i);
  }),
  integration_discover_run: vi.fn(async () => ({ created: [card("d1", "w1", "needs", "acme-20", 9)], known: 2, left: 1 })),
  link_list: vi.fn(async () => clone(state.links)),
  link_search: vi.fn(async () => ({ items: [] as { item_id: string; title: string; url: string; fields: Record<string, unknown> }[] })),
  link_add: vi.fn(async () => ({})),
  link_remove: vi.fn(async () => ({})),
  link_refresh: vi.fn(async () => ({ links: [], changed: [] })),
  link_action_run: vi.fn(async () => ({ output: null, logs: [], duration_ms: 0 })),
  remote_session_list: vi.fn(async () => clone(state.remoteSessions)),
  remote_session_start: vi.fn(async () => ({})),
  remote_session_stop: vi.fn(async () => ({})),
  card_field_set: vi.fn(async (a: { path: string; value: unknown }) => ({ path: a.path, value: a.value })),
  dash_get: vi.fn(async () => ({ blocks: clone(state.dash), queries: [] })),
  dash_set: vi.fn(async () => [] as never[]),
  dash_block_add: vi.fn(async (a: { type: BlockView["type"]; title: string; span?: 1 | 2; source?: BlockView["source"] }) => {
    const b = dashBlock("nb" + (state.dash.length + 1), { type: a.type, title: a.title, span: a.span ?? 1, source: a.source ?? {}, position: state.dash.length });
    state.dash.push(b);
    return clone(b);
  }),
  dash_block_update: vi.fn(async (a: { block_id: string; span?: 1 | 2; title?: string }) => {
    const b = state.dash.find((x) => x.id === a.block_id)!;
    if (a.span) b.span = a.span;
    if (a.title) b.title = a.title;
    return clone(b);
  }),
  dash_block_move: vi.fn(async (a: { block_id: string; position: number }) => {
    const i = state.dash.findIndex((x) => x.id === a.block_id);
    const [b] = state.dash.splice(i, 1);
    state.dash.splice(a.position, 0, b);
    return clone(state.dash);
  }),
  dash_block_remove: vi.fn(async (a: { block_id: string }) => {
    const b = state.dash.find((x) => x.id === a.block_id)!;
    state.dash = state.dash.filter((x) => x.id !== a.block_id);
    return clone(b);
  }),
  dash_block_refresh: vi.fn(async (a: { block_id: string }) => clone(state.dash.find((x) => x.id === a.block_id)!)),
  dash_query_run: vi.fn(async (a: { query: string }) => ({ query: a.query, shape: "rows" as const, groups: [], rows: [] })),
  widget_pin: vi.fn(async (a: { message_id: string }) => {
    const b = dashBlock("pin-" + a.message_id, { type: "custom", title: "Pinned", source: { from: a.message_id }, position: state.dash.length });
    state.dash.push(b);
    return clone(b);
  }),
  config_history: vi.fn(async (): Promise<unknown[]> => []),
  config_diff: vi.fn(async (): Promise<{ change: unknown; diff: { field: string; before: unknown; after: unknown }[] }> => ({ change: {}, diff: [] })),
  config_revert: vi.fn(async () => ({ reverted: {}, summary: "restored the column to its earlier state" })),
  session_adoptable_list: vi.fn(async (): Promise<unknown[]> => []),
  session_adopt: vi.fn(async (): Promise<unknown> => ({ card: card("adopted", "w1", "working", "adopted", 0), status: {}, warning: "Exit that conversation in its terminal first." })),
  workspace_import_planner_dir: vi.fn(async (a: { dir?: string; dry_run?: boolean } = {}): Promise<unknown> => ({
    dir: a.dir ?? "", dry_run: a.dry_run !== false, cards: [], created: 0, skipped: 0, messages: 0, questions: 0, gates: 0, unmatched_log_lines: 0, warnings: [],
  })),
  planner_adopt: vi.fn(async (): Promise<unknown> => ({ status: {}, warning: "Exit that conversation in its terminal first." })),
  logs_tail: vi.fn(async (): Promise<unknown[]> => []),
  diagnostics_get: vi.fn(async () => ({ version: state.fx.version, macos: "15.0", arch: "arm64", home: "/tmp", log_dir: "/tmp/hadron/logs", debug_logging: false, actions: 25, settings: {}, recent_log_lines: [] as string[] })),
  debug_logging_set: vi.fn(async (a: { enabled: boolean }) => ({ enabled: a.enabled, log_dir: "/tmp/hadron/logs" })),
  feedback_list: vi.fn(async (_a: { status?: string } = {}): Promise<Feedback[]> => []),
  feedback_create: vi.fn(async (a: { kind: string; text: string; area?: string; attach_diagnostics?: boolean }) => ({ id: "f1", created_at: ts, kind: a.kind, text: a.text, area: a.area ?? "", version: "v0.0.1-test", diagnostics: null, status: "new", note: "", github_url: "", shared: false }) as Feedback),
  feedback_send: vi.fn(async (a: { id: string; preview?: boolean; title?: string; body?: string; keep_details?: boolean }) => ({
    draft: { title: a.title ?? "[bug] A note", body: a.body ?? (a.keep_details ? "At /Users/jdoe/x\n\n---\nKind: bug" : "At <path>\n\n---\nKind: bug"), labels: ["feedback", "bug"], removed: a.keep_details ? [] : ["paths"] },
    private_hits: [], via: "browser" as const, note: { id: a.id } as Feedback,
  })),
  feedback_list_shared: vi.fn(async (_a: { refresh?: boolean } = {}): Promise<SharedFeedbackList> => ({ issues: [], fetched_at: ts })),
  feedback_import_shared: vi.fn(async (a: { number: number }) => ({ id: "imp" + a.number }) as Feedback),
  feedback_sharing_get: vi.fn(async (): Promise<FeedbackSharing> => ({ repo: "GabiHert/hadron", has_token: false, private_words: [] })),
  feedback_sharing_set: vi.fn(async (a: { private_words: string[] }) => ({ repo: "GabiHert/hadron", has_token: false, private_words: a.private_words.map((w) => w.trim()).filter(Boolean) })),
  set_feedback_token: vi.fn(async (a: { token: string }) => ({ repo: "GabiHert/hadron", has_token: !!a.token, private_words: [] as string[] })),
  feedback_update: vi.fn(async (a: { id: string }) => ({ id: a.id }) as Feedback),
  changelog_get: vi.fn(async (a: { version?: string } = {}) => {
    const releases = [
      { version: "0.1.1", date: "2026-10-20", summary: "Fixes to the board." },
      { version: "0.1.0", date: "2026-10-01", summary: "First release." },
    ];
    const cur = {
      version: "0.2.0", date: "2026-11-08",
      sections: [
        { title: "Added", items: ["A board for your sessions", "Run `hadron --help` to see commands", "Dark mode"] },
        { title: "Changed", items: ["Faster startup"] },
      ],
      body: "",
    };
    const older = a.version && a.version !== "0.2.0" ? releases.find((r) => r.version === a.version) : undefined;
    const release = older ? { version: older.version, date: older.date, sections: [{ title: "Fixed", items: [older.summary] }], body: "" } : cur;
    return {
      running: "0.2.0", found: true, release,
      highlights: ["A board for your sessions", "Run `hadron --help` to see commands", "Dark mode"],
      releases, seen: "", show: state.changelogShow,
    };
  }),
  attachment_save: vi.fn(async (a: { name?: string; data: string }) => {
    state.attachSeq = (state.attachSeq ?? 0) + 1;
    const id = `00000000-0000-4000-8000-${String(state.attachSeq).padStart(12, "0")}`;
    const pdf = (a.name ?? "").endsWith(".pdf");
    const file = `${id}.${pdf ? "pdf" : "png"}`;
    return { path: `/Users/you/.hadron/attachments/2026-11-09/${file}`, url: pdf ? "" : `/attachments/2026-11-09/${file}`, mime: pdf ? "application/pdf" : "image/png", size: atob(a.data).length, name: a.name ?? "" };
  }),
  remote_status: vi.fn(async () => ({ ...state.remote })),
  remote_pair: vi.fn(async (a: { code: string; workspace_id: string }) => {
    if (a.code === "BAD") throw new Error("the pairing code is not valid or has expired");
    const w = state.fx.workspaces.find((x) => x.id === a.workspace_id);
    state.remote = { ...remoteIdle, paired: true, enabled: true, state: "online" as const, remote_workspace_name: "Pessoal", local_workspace_id: a.workspace_id, local_workspace_name: w?.name ?? "", device_id: "device-1" };
    return { ...state.remote };
  }),
  remote_unpair: vi.fn(async () => {
    state.remote = { ...remoteIdle };
    return { ...state.remote };
  }),
  remote_enable: vi.fn(async (a: { enabled: boolean }) => {
    state.remote = { ...state.remote, enabled: a.enabled, state: a.enabled ? ("online" as const) : ("off" as const) };
    return { ...state.remote };
  }),
  remote_workspaces: vi.fn(async () =>
    state.fx.workspaces.map((w) => ({ workspace_id: w.id, name: w.name, shared: true, default: w.id === state.remote.local_workspace_id })),
  ),
  remote_workspace_share: vi.fn(async (a: { workspace_id: string; shared: boolean }) => ({
    workspace_id: a.workspace_id,
    name: state.fx.workspaces.find((w) => w.id === a.workspace_id)?.name ?? "",
    shared: a.shared,
    default: a.workspace_id === state.remote.local_workspace_id,
  })),
  remote_file_send: vi.fn(async () => ({ file_id: "file-1", name: "out.txt", size: 3, sha256: "abc" })),
  remote_approval_request: vi.fn(async () => ({ approval_id: "approval-1", status: "awaiting_approval" })),
  client_log: vi.fn(async () => ({})),
  chooseFolder: vi.fn(async (_start: string) => ""),
  onChanged: vi.fn(() => () => {}),
  onEvent: vi.fn(() => () => {}),
  onNotify: vi.fn(() => () => {}),
  onNotificationOpen: vi.fn((cb: (e: NotificationOpen) => void) => {
    notificationOpen.add(cb);
    return () => void notificationOpen.delete(cb);
  }),
  notifications_settings_get: vi.fn(async (): Promise<NotificationsOut> => clone(state.notifications)),
  notifications_settings_set: vi.fn(async (a: { enabled?: boolean; events?: Partial<Record<NotificationEvent, boolean>>; muted_workspaces?: string[]; sound?: NotificationSettings["sound"] }): Promise<NotificationsOut> => {
    const st = state.notifications.settings;
    if (a.enabled !== undefined) st.enabled = a.enabled;
    if (a.events) Object.assign(st.events, a.events);
    if (a.muted_workspaces) st.muted_workspaces = [...a.muted_workspaces];
    if (a.sound) st.sound = a.sound;
    return clone(state.notifications);
  }),
  notifications_test: vi.fn(async () => ({ title: "Hadron", body: "Notifications work.", sent: true })),
  notifications_open_system_settings: vi.fn(async () => ({})),
  ui_presence: vi.fn(async () => ({})),
  voice_settings_get: vi.fn(async (): Promise<VoiceSettingsOut> => ({ settings: clone(state.voice), events: ["question", "gate", "planner_reply", "done", "blocked", "speak"], reply_modes: ["always", "unfocused", "on_press"], engine_names: ["kokoro", "say"] })),
  voice_settings_set: vi.fn(async (a: Partial<VoiceSettings> & { mute?: "off" | "1h" | "tomorrow"; workspaces?: Record<string, VoiceWorkspaceSettings | null> }): Promise<VoiceSettingsOut> => {
    const v = state.voice;
    const { mute, workspaces, events, voices, helper, ...rest } = a as typeof a & { helper?: boolean };
    Object.assign(v, rest);
    if (helper !== undefined) v.helper_off = !helper;
    if (events) Object.assign(v.events, events);
    if (voices) Object.assign(v.voices, voices);
    if (workspaces) for (const [id, w] of Object.entries(workspaces)) { if (w) v.workspaces[id] = w; else delete v.workspaces[id]; }
    if (mute === "off") delete v.muted_until;
    if (mute === "1h" || mute === "tomorrow") v.muted_until = new Date(Date.now() + 3600_000).toISOString();
    return fns.voice_settings_get();
  }),
  voice_status: vi.fn(async (): Promise<VoiceStatusOut> => ({ speaking: false, queue: 0, waiting: [], muted: false, quiet_hours_now: false, settings: clone(state.voice), dictation: clone(state.dictation),
    events: ["question", "gate", "planner_reply", "done", "blocked", "speak"], reply_modes: ["always", "unfocused", "on_press"],
    engines: [{ name: "kokoro", enabled: true, available: true, detail: "54 voices" }, { name: "say", enabled: true, available: true, detail: "macOS say" }] })),
  voice_speak: vi.fn(async (_a: { text?: string; message_id?: string }) => ({ id: "v1", position: 1, queued: true })),
  voice_stop: vi.fn(async (_a: { keep_queue?: boolean } = {}) => ({ stopped: true })),
  voice_test: vi.fn(async (_a: { engine?: string; text?: string; voice?: string; wait?: boolean } = {}): Promise<{ id: string; position: number; queued: boolean; outcome?: "spoken" | "failed"; engine?: string; error?: string; note?: string }> => ({ id: "t1", position: 1, queued: true, outcome: "spoken", engine: "kokoro" })),
  voice_voices: vi.fn(async () => ({ chosen: state.voice.voice, voices: [
    { id: "aria", name: "Aria", ready: true }, { id: "theo", name: "Theo", ready: false, downloading: true, progress: 0.4 }, { id: "mac", name: "Mac voice", ready: true },
  ] })),
  onVoiceLevel: vi.fn(() => () => {}),
  onVoicePrep: vi.fn(() => () => {}),
  voice_history: vi.fn(async () => []),
  voice_model_status: vi.fn(async () => clone(state.dictation)),
  voice_model_install: vi.fn(async () => { state.dictation.model.installing = true; return clone(state.dictation); }),
  voice_model_remove: vi.fn(async () => { state.dictation.model.installed = false; return clone(state.dictation); }),
  onVoiceModel: vi.fn((cb: (s: VoiceModelStatus) => void) => {
    models.add(cb);
    return () => void models.delete(cb);
  }),
  micTest: vi.fn(async () => {}),
  micTestStop: vi.fn(async () => {}),
  onMicLevel: vi.fn((cb: (l: MicLevel) => void) => {
    micLevels.add(cb);
    return () => void micLevels.delete(cb);
  }),
  voice_devices: vi.fn(async () => ({ ...clone(state.devices), input: state.voice.input_device ?? "", output: state.voice.output_device ?? "" })),
  voiceDevicesWatch: vi.fn(async (_on: boolean) => {}),
  onVoiceDevices: vi.fn((cb: (d: VoiceDevices) => void) => {
    devices.add(cb);
    return () => void devices.delete(cb);
  }),
  conversationStart: vi.fn(async (workspaceId: string, cardId: string, label: string) => { fireConversation({ state: "listening", level: 0, binding: { workspace_id: workspaceId, card_id: cardId || undefined, label } }); }),
  conversationStop: vi.fn(async () => { fireConversation({ state: "off", level: 0 }); }),
  conversationState: vi.fn(async () => ({ state: "off", level: 0 }) as ConversationView),
  onConversation: vi.fn((cb: (s: ConversationView) => void) => {
    conversation.add(cb);
    return () => void conversation.delete(cb);
  }),
  dictationStart: vi.fn(async () => {}),
  dictationStop: vi.fn(async () => state.dictationText),
  dictationCancel: vi.fn(async () => {}),
  onDictation: vi.fn(() => () => {}),
  onVoiceState: vi.fn((cb: (s: VoiceState) => void) => {
    voiceState.add(cb);
    return () => void voiceState.delete(cb);
  }),
  get_update_status: vi.fn(async () => clone(state.update)),
  check_for_update: vi.fn(async () => clone(state.update)),
  start_update: vi.fn(async () => ({})),
  set_update_token: vi.fn(async () => clone(state.update)),
};

export const apiMock = fns;

/** Listeners of notification clicks; fireNotificationOpen plays one. */
const notificationOpen = new Set<(e: NotificationOpen) => void>();
export const fireNotificationOpen = (e: NotificationOpen) => notificationOpen.forEach((cb) => cb(e));
export const mocks = fns;

/** Listeners of voice:state; fireVoiceState plays one. */
const voiceState = new Set<(s: VoiceState) => void>();
const conversation = new Set<(s: ConversationView) => void>();
const models = new Set<(s: VoiceModelStatus) => void>();
const micLevels = new Set<(l: MicLevel) => void>();
/** Pushes the listening model's status, as Go's voice:model event does. */
export function fireVoiceModel(s: VoiceModelStatus) {
  state.dictation.model = s;
  for (const cb of [...models]) cb(s);
}
/** Pushes a microphone test reading, as Go's voice:miclevel event does. */
export function fireMicLevel(l: MicLevel) {
  for (const cb of [...micLevels]) cb(l);
}
const devices = new Set<(d: VoiceDevices) => void>();
/** Pushes a new device list, as Go's voice:devices event does when a device is plugged in. */
export function fireDevices(d: VoiceDevices) {
  for (const cb of [...devices]) cb(d);
}
/** Pushes a conversation state to the orb, as Go's voice:conversation event does. */
export function fireConversation(s: ConversationView) {
  for (const cb of [...conversation]) cb(s);
}
export const fireVoiceState = (s: VoiceState) => voiceState.forEach((cb) => cb(s));
