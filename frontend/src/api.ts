// Typed client for the action registry. Every UI mutation goes through here, and so through
// App.Invoke. The types are hand-written to match internal/domain and internal/actions; a Vitest
// test checks that every action in internal/actions/testdata/actions.json has a wrapper below.
import { ChooseFolder, ConversationStart, ConversationState, ConversationStop, DictationCancel, DictationStart, DictationStop, Invoke, MicTest, MicTestStop, VoiceDevicesWatch } from "../wailsjs/go/app/App";
import { EventsOn } from "../wailsjs/runtime/runtime";

export type Role = "needs-you" | "active" | "blocked" | "done" | "backlog" | "";
export type Liveness = "working" | "idle" | "waiting" | "ended" | "asleep";

export interface Workspace {
  id: string;
  created_at: string;
  updated_at: string;
  name: string;
  color: string;
  root: string;
  position: number;
  archived: boolean;
  integrations: string[];
  filter_bar: string[];
  /** The model cards use when neither the card nor its launch profile names one; empty means claude's own default. */
  default_model: string;
  /** The planner's model; empty falls back to default_model. */
  planner_model: string;
  /** The folder the planner runs in; empty means root. */
  planner_cwd?: string;
  ui: {
    collapsed?: { planner?: boolean; card?: boolean };
    full?: "planner" | "card";
    main_view?: MainView;
    [k: string]: unknown;
  };
}

export interface Column {
  id: string;
  workspace_id: string;
  name: string;
  role: Role;
  position: number;
  wip: number;
  fold: boolean;
  color: string;
}

export interface Card {
  id: string;
  workspace_id: string;
  column_id: string;
  position: number;
  nick: string;
  key: string;
  title: string;
  assignee: string;
  stage: string;
  liveness: Liveness;
  return_column_id: string;
  launch_profile: string;
  fields: Record<string, unknown>;
  archived: boolean;
  /** The card layer of its session prompt. */
  prompt: string;
  /** The Claude model of this card's session; empty falls back to the launch profile's, then the workspace default. */
  model: string;
  /** The folder the card's session runs in; empty means the workspace root. */
  cwd?: string;
  /** high never sleeps on its own; low sleeps after 10 idle minutes and first under memory pressure. */
  priority?: Priority;
}

export type Priority = "high" | "normal" | "low";

export interface AppStatus {
  version: string;
  home: string;
  actions: number;
  schema_version: number;
}

export interface ColumnDeleteOut {
  deleted: Column;
  moved_to: Column;
  card_count: number;
}

/** The workspace's main area: the board, the dashboard, or the Sessions space (the same in every workspace). */
export type MainView = "board" | "dashboard" | "sessions";

export interface ChangedEvent {
  workspace_id: string;
  entities: string[];
}

export async function call<T>(name: string, args: object = {}): Promise<T> {
  const out = await Invoke(name, JSON.stringify(args));
  return (out ? JSON.parse(out) : null) as T;
}

/** Subscribes to the backend's `changed` event. Returns the unsubscribe function. */
export function onChanged(cb: (e: ChangedEvent) => void): () => void {
  return EventsOn("changed", (e: ChangedEvent) => cb(e));
}

/**
 * Opens the macOS folder picker at start (or its nearest existing parent, else home) and returns
 * the chosen folder, or "" when cancelled. A window binding, not an action: no MCP tool.
 */
export const chooseFolder = (start: string): Promise<string> => ChooseFolder(start);

// ---- app and settings ----
export const app_status = () => call<AppStatus>("app_status");
export const settings_get = (a: { key?: string } = {}) => call<Record<string, unknown>>("settings_get", a);
export const settings_update = (a: { values: Record<string, unknown> }) => call<Record<string, unknown>>("settings_update", a);
/** Quits Hadron past the quit guard: the quit confirmation's Quit button. */
export const app_quit = () => call<{ quitting: boolean }>("app_quit", {});

// ---- workspaces ----
export const workspace_list = (a: { include_archived?: boolean } = {}) => call<Workspace[]>("workspace_list", a);
export const workspace_get = (a: { workspace_id: string }) => call<Workspace>("workspace_get", a);
export const workspace_create = (a: {
  name: string;
  root?: string;
  color?: string;
  template?: "planner" | "simple" | "copy";
  copy_from?: string;
  integrations?: string[];
}) => call<Workspace>("workspace_create", a);
export const workspace_update = (a: {
  workspace_id: string;
  name?: string;
  root?: string;
  color?: string;
  integrations?: string[];
  filter_bar?: string[];
  default_model?: string;
  planner_cwd?: string;
  /** the place in the tab bar, 0 first; archived workspaces are not counted */
  position?: number;
}) => call<Workspace>("workspace_update", a);
export const workspace_archive = (a: { workspace_id: string; archived?: boolean }) => call<Workspace>("workspace_archive", a);
/** What workspace_delete removed, or with dry_run would remove. */
export interface WorkspaceDeleteOut {
  workspace: Workspace;
  deleted: boolean;
  /** the active workspace afterwards */
  active_id: string;
  cards: number;
  sessions: number;
  running_sessions: number;
  messages: number;
  questions: number;
}
export const workspace_delete = (a: { workspace_id: string; dry_run?: boolean }) => call<WorkspaceDeleteOut>("workspace_delete", a);
export const workspace_switch = (a: { workspace_id: string }) => call<Workspace>("workspace_switch", a);

// ---- columns ----
export const column_list = (a: { workspace_id?: string } = {}) => call<Column[]>("column_list", a);
export const column_create = (a: { workspace_id?: string; name: string; role?: Role; wip?: number; color?: string }) =>
  call<Column>("column_create", a);
export const column_update = (a: { column_id: string; name?: string; role?: Role; wip?: number; fold?: boolean; collapsed?: boolean; color?: string }) =>
  call<Column>("column_update", a);
export const column_reorder = (a: { workspace_id?: string; column_ids: string[] }) => call<Column[]>("column_reorder", a);
export const column_delete = (a: { column_id: string; move_to?: string }) => call<ColumnDeleteOut>("column_delete", a);

// ---- cards ----
export const card_list = (a: {
  workspace_id?: string;
  column_id?: string;
  role?: Role;
  liveness?: Liveness;
  expr?: string;
  include_archived?: boolean;
} = {}) => call<Card[]>("card_list", a);
export const card_get = (a: { card_id: string }) => call<Card>("card_get", a);
export const card_create = (a: {
  workspace_id?: string;
  nick: string;
  key?: string;
  title?: string;
  column_id?: string;
  assignee?: string;
  launch_profile?: string;
  start?: boolean;
  prompt?: string;
  model?: string;
  cwd?: string;
  priority?: Priority;
}) => call<Card>("card_create", a);
export const card_update = (a: {
  card_id: string;
  nick?: string;
  key?: string;
  title?: string;
  assignee?: string;
  stage?: string;
  launch_profile?: string;
  prompt?: string;
  model?: string;
  cwd?: string;
  priority?: Priority;
}) => call<Card & { note?: string }>("card_update", a);
export const card_move = (a: { card_id: string; column_id: string; position?: number }) => call<Card>("card_move", a);
export const card_archive = (a: { card_id: string; archived?: boolean }) => call<Card>("card_archive", a);
export const card_delete = (a: { card_id: string }) => call<Card>("card_delete", a);

// ---- sessions, planner and launch profiles ----
export interface Session {
  id: string;
  workspace_id: string;
  card_id: string;
  kind: "planner" | "card";
  command: string;
  cwd: string;
  pid: number;
  status: "running" | "exited";
  exit_code: number;
  claude_session_id: string;
  codex_thread_id?: string;
  started_at: string;
  ended_at: string | null;
  /** Hadron stopped it to save memory; the next message resumes its conversation */
  asleep?: boolean;
}
export interface SessionStatus {
  workspace_id: string;
  card_id: string;
  nick: string;
  running: boolean;
  /** "none" when the card has never had a session */
  liveness: Liveness | "none";
  session: Session | null;
  /** the planner's launch profile name (planner_get only); empty for none */
  launch_profile?: string;
  cols: number;
  rows: number;
  error: string;
  /** the session sleeps: Hadron stopped it to save memory, and a message wakes it */
  asleep?: boolean;
  /** how long a running session has been quiet */
  idle_seconds?: number;
}
export interface ScreenOut {
  running: boolean;
  liveness: Liveness;
  screen: string;
}
export interface LaunchProfile {
  id: string;
  workspace_id: string;
  name: string;
  command: string;
  args: string[];
  first_prompt: string;
  env: Record<string, string>;
  worktree: boolean;
  /** The launch profile layer of the session prompt. */
  prompt: string;
  /** The Claude model of sessions that use this profile, unless their card names one. */
  model: string;
}
/** A card is addressed by its id, nickname or key. */
export const session_start = (a: { card: string; launch_profile?: string }) => call<SessionStatus>("session_start", a);
export const session_restart = (a: { card: string; launch_profile?: string; fresh?: boolean }) => call<SessionStatus>("session_restart", a);
export const session_stop = (a: { card: string }) => call<SessionStatus>("session_stop", a);
export const session_send = (a: { card: string; text: string; enter?: boolean }) => call<SessionStatus>("session_send", a);
export const session_keys = (a: { card: string; keys: string[] }) => call<SessionStatus>("session_keys", a);
export const session_interrupt = (a: { card: string }) => call<SessionStatus>("session_interrupt", a);
export const session_read_screen = (a: { card: string; lines?: number; scrollback?: boolean }) => call<ScreenOut>("session_read_screen", a);
export const session_status = (a: { card: string }) => call<SessionStatus>("session_status", a);
/** Puts a card's idle session to sleep now (its process stops; the conversation is kept). */
export const session_sleep = (a: { card: string }) => call<SessionStatus>("session_sleep", a);
/** Wakes a card's sleeping session: resumes its conversation and returns once Claude's prompt shows. */
export const session_wake = (a: { card: string }) => call<SessionStatus>("session_wake", a);
export interface SleepEntry {
  workspace_id: string;
  card_id: string;
  nick: string;
  liveness: string;
  idle_seconds?: number;
  blocker?: string;
  priority?: Priority;
  /** bytes its process tree uses */
  footprint?: number;
}
export interface SleepStatus {
  sleep_after_minutes: number;
  memory_guard: boolean;
  pressure: "normal" | "warning" | "critical" | "unknown";
  awake: SleepEntry[];
  asleep: SleepEntry[];
}
/** The sleep settings, the Mac's memory pressure, and every card session awake or asleep. */
export const session_sleep_status = (a: { children?: boolean } = {}) => call<SleepStatus>("session_sleep_status", a);

// ---- memory ----
/** One measured process; sizes are physical footprint in bytes. */
export interface MemProc {
  pid: number;
  ppid: number;
  /** start time in microseconds: with the pid it names the process */
  start: number;
  name: string;
  footprint: number;
  peak: number;
}
/** A session's (or Hadron's) processes and their total. */
export interface MemGroup {
  session_id: string;
  workspace_id: string;
  card_id?: string;
  kind: "card" | "planner" | "free" | "hadron";
  name: string;
  pid: number;
  footprint: number;
  peak: number;
  procs: MemProc[];
  count: number;
}
/** A process a session started that runs outside it now. */
export interface MemLeftover extends MemProc {
  session_id: string;
  workspace_id: string;
  card_id?: string;
  kind: "card" | "planner" | "free";
  owner: string;
  total: number;
  count: number;
}
export interface MemCard {
  card_id: string;
  workspace_id: string;
  nick: string;
  priority: Priority;
  liveness: string;
  footprint: number;
  session?: MemGroup;
  left: number;
}
export interface MemoryStatus {
  at: string;
  system: { total: number; available: number; wired: number; compressed: number; swap_total: number; swap_used: number; pressure: "normal" | "warning" | "critical" | "unknown" };
  totals: { hadron: number; cards: number; sessions: number; left: number; board: number; others: number };
  hadron: MemGroup;
  cards: MemCard[];
  sessions: MemGroup[];
  left: MemLeftover[];
  others: { name: string; footprint: number; count: number }[];
}
/** Where the Mac's memory goes: Hadron itself, each card, what cards left running, other apps. */
export const memory_status = (a: { fresh?: boolean } = {}) => call<MemoryStatus>("memory_status", a);
/** Stops one process a session left running, by its pid and start time. */
export const process_stop = (a: { pid: number; start: number }) => call<{ stopped: MemLeftover; note: string }>("process_stop", a);
/** One row of a Claude Code menu on a card's terminal. */
export interface MenuOption {
  number?: number;
  label: string;
  description?: string;
  checked?: boolean;
  free_text?: boolean;
  submit?: boolean;
  box?: boolean;
}
/** A Claude Code menu as a card's terminal shows it. */
export interface TerminalMenu {
  kind: string;
  header?: string;
  title: string;
  body?: string;
  options: MenuOption[];
  cursor: number;
  multi: boolean;
  footer?: string;
  cancel: boolean;
  sig: string;
}
export interface SessionMenuOut {
  open: boolean;
  menu?: TerminalMenu;
  question_id?: string;
}
export interface SessionMenuAnswerOut {
  keys: string[];
  next?: TerminalMenu;
  text_sent?: boolean;
  question_id?: string;
}
/** The Claude Code menu open on a card's terminal, if any. */
export const session_menu = (a: { card: string }) => call<SessionMenuOut>("session_menu", a);
/** Answer the menu open on a card's terminal by pressing its keys. */
export const session_menu_answer = (a: { card: string; choices?: string[]; text?: string; cancel?: boolean }) =>
  call<SessionMenuAnswerOut>("session_menu_answer", a);
export const planner_get = (a: { workspace_id?: string } = {}) => call<SessionStatus>("planner_get", a);
export const planner_set_profile = (a: { workspace_id?: string; launch_profile?: string }) => call<SessionStatus>("planner_set_profile", a);
export const planner_start = (a: { workspace_id?: string } = {}) => call<SessionStatus>("planner_start", a);
export interface RunningSessions {
  count: number;
  /** "planner" or a card nickname */
  sessions: string[];
  restore_on_launch: boolean;
}
export const sessions_running = () => call<RunningSessions>("sessions_running", {});
export const planner_stop = (a: { workspace_id?: string } = {}) => call<SessionStatus>("planner_stop", a);
export const planner_restart = (a: { workspace_id?: string; fresh?: boolean } = {}) => call<SessionStatus>("planner_restart", a);
export const planner_send = (a: { workspace_id?: string; text: string; enter?: boolean }) => call<SessionStatus>("planner_send", a);
export const planner_keys = (a: { workspace_id?: string; keys: string[] }) => call<SessionStatus>("planner_keys", a);
export const planner_read_screen = (a: { workspace_id?: string; lines?: number; scrollback?: boolean }) =>
  call<ScreenOut>("planner_read_screen", a);
export const launch_profile_list = (a: { workspace_id?: string } = {}) => call<LaunchProfile[]>("launch_profile_list", a);
export const launch_profile_create = (a: {
  workspace_id?: string;
  name: string;
  command?: string;
  args?: string[];
  first_prompt?: string;
  env?: Record<string, string>;
  worktree?: boolean;
  prompt?: string;
  model?: string;
}) => call<LaunchProfile>("launch_profile_create", a);
export const launch_profile_update = (a: {
  profile_id: string;
  name?: string;
  command?: string;
  args?: string[];
  first_prompt?: string;
  env?: Record<string, string>;
  worktree?: boolean;
  prompt?: string;
  model?: string;
}) => call<LaunchProfile>("launch_profile_update", a);
export const launch_profile_delete = (a: { profile_id: string }) => call<LaunchProfile>("launch_profile_delete", a);

// ---- changelog ----
export interface ChangelogSection {
  title: string;
  items: string[];
}
export interface ChangelogRelease {
  /** 0.2.0, or Unreleased */
  version: string;
  date: string;
  sections: ChangelogSection[];
  /** The section as markdown. */
  body: string;
}
export interface ChangelogInfo {
  running: string;
  found: boolean;
  release: ChangelogRelease;
  highlights: string[];
  releases: { version: string; date: string; summary: string }[];
  /** The version whose notes the user already saw. */
  seen: string;
  /** True when What's new should open now: a new release nobody has seen, never a dev build. */
  show: boolean;
}
export const changelog_get = (a: { version?: string } = {}) => call<ChangelogInfo>("changelog_get", a);

// ---- attachments ----
/** A file kept under ~/.hadron/attachments. url is set for an image: the window loads its thumbnail from it. */
export interface Attachment {
  path: string;
  url: string;
  mime: string;
  size: number;
  name: string;
}
/** data is the file's bytes in base64. Only the user attaches files. */
export const attachment_save = (a: { name?: string; data: string }) => call<Attachment>("attachment_save", a);

// ---- models ----
export interface ModelOption {
  id: string;
  label: string;
}
export interface ModelsInfo {
  models: ModelOption[];
  workspace_id: string;
  default_model: string;
  planner_model: string;
  order: string;
}
export interface ModelSetResult {
  card?: Card;
  model: string;
  source: string;
  typed: boolean;
  note: string;
}
export const models_list = (a: { workspace_id?: string } = {}) => call<ModelsInfo>("models_list", a);
export const models_set = (a: { models: ModelOption[] }) => call<ModelsInfo>("models_set", a);
export const card_set_model = (a: { card: string; model: string }) => call<ModelSetResult>("card_set_model", a);
export const planner_set_model = (a: { workspace_id?: string; model: string }) => call<ModelSetResult>("planner_set_model", a);

// ---- ui state ----
export const ui_panel_collapse = (a: { workspace_id?: string; panel: "planner" | "card"; collapsed: boolean }) =>
  call<Workspace>("ui_panel_collapse", a);
export const ui_fullscreen = (a: { workspace_id?: string; panel?: "planner" | "card" | "" }) => call<Workspace>("ui_fullscreen", a);
export const ui_main_view = (a: { workspace_id?: string; view: MainView }) => call<Workspace>("ui_main_view", a);

// ---- chat ----
export type ReportKind = "progress" | "question" | "blocked" | "done";
/** command: a slash command you sent from the chat straight to the session's terminal (chat_command). */
export type MessageKind = "text" | "report" | "widget" | "event" | "answer" | "command";
export interface Message {
  id: string;
  created_at: string;
  updated_at: string;
  workspace_id: string;
  /** "planner" or "card:<card id>" */
  channel: string;
  author: "you" | "planner" | "session" | "rule" | "system";
  kind: MessageKind;
  report_kind: ReportKind | "";
  text: string;
  widget_title: string;
  widget_html: string;
  delivered: boolean;
  /** the user message a planner reply answers, and how far along it is */
  in_reply_to?: string;
  reply_status?: string;
  /** why the planner did not receive it, such as planner_not_running */
  reason: string;
  /** set on a question's report and on its answer */
  question_id: string;
}
export interface ChannelSummary {
  channel: string;
  count: number;
  last_at: string;
  last_author: string;
  last_kind: string;
  last_text: string;
}
export const chat_list = (a: { workspace_id?: string } = {}) => call<ChannelSummary[]>("chat_list", a);
export const chat_read = (a: { workspace_id?: string; channel: string; since?: string; limit?: number }) => call<Message[]>("chat_read", a);
export const chat_send = (a: { workspace_id?: string; channel: string; text: string; via?: "voice"; reply_ref?: boolean }) => call<Message>("chat_send", a);
/** Types a /command into the channel's session terminal (a card's, or the planner's) and stores it; never relayed to the planner. */
export const chat_command = (a: { workspace_id?: string; channel: string; text: string }) => call<Message>("chat_command", a);
export const chat_post = (a: {
  workspace_id?: string;
  channel: string;
  text: string;
  in_reply_to?: string;
  reply_status?: "progress" | "question" | "blocked" | "done";
}) => call<Message>("chat_post", a);

// ---- the composer's / and @ menus ----
/** Whose folder and commands the composer completes against: a card, or the planner. */
export interface ComposerTarget {
  workspace_id?: string;
  card?: string;
  planner?: boolean;
}
export interface SlashCommand {
  /** without the slash; a command in a subfolder is "ns:cmd" */
  name: string;
  description: string;
  source: "built-in" | "project" | "user";
  kind: "command" | "skill";
}
export interface FileHit {
  /** relative to the session's folder */
  path: string;
  is_dir: boolean;
}
export const session_commands_list = (a: ComposerTarget) => call<SlashCommand[]>("session_commands_list", a);
export const files_search = (a: ComposerTarget & { q?: string; limit?: number }) => call<FileHit[]>("files_search", a);
export const widget_post = (a: { workspace_id?: string; channel: string; title: string; html: string }) => call<Message>("widget_post", a);
export const card_report = (a: { card?: string; kind: ReportKind; text: string }) => call<Message>("card_report", a);

// ---- questions, gates and the planner policy ----
export type QuestionKind = "decision" | "unblock" | "approval";
export interface QuestionOption {
  label: string;
  description: string;
  /** What a terminal menu has highlighted, or ticked when several may be picked. */
  default?: boolean;
}
/** The Claude Code menu in a card's terminal that a question stands for. */
export interface QuestionMenu {
  sig: string;
  /** mcp, trust, permission, plan, question, review or select */
  kind: string;
  /** The menu has a row to type into: the notes go there. */
  free_text?: boolean;
}
/** Can an approved operation be undone? Older stored questions hold true or false. */
export type Reversible = "yes" | "no" | "partial";
export interface Approval {
  target: string;
  runs_as: string;
  reversible: Reversible | boolean;
  /** How it is undone, or what stays after an undo; set when reversible is partial. */
  reversible_note?: string;
  command: string;
  /** The command's language for highlighting, such as sql or bash. */
  command_lang?: string;
}
export interface Answer {
  selections: string[];
  notes: string;
  /** you, planner or external */
  via: string;
  /** planner-relay when the planner relayed the user's chat answer. */
  source_message_id?: string;
}
export interface Question {
  id: string;
  created_at: string;
  updated_at: string;
  workspace_id: string;
  card_id: string;
  /** 1 for Q-01 */
  seq: number;
  kind: QuestionKind;
  text: string;
  context: string;
  options: QuestionOption[];
  multi: boolean;
  approval: Approval | null;
  status: "open" | "answered" | "withdrawn";
  answer: Answer | null;
  answered_at: string | null;
  /** What the session does while the question waits. */
  meanwhile: string;
  /** Set when the question stands for Claude Code's menu in the card's terminal. */
  menu?: QuestionMenu;
}
export type GateKind = "merge" | "promote" | "deploy-confirm" | "close";
export interface Gate {
  id: string;
  workspace_id: string;
  card_id: string;
  kind: GateKind;
  summary: string;
  since: string;
}
export type PlannerPolicy = "allow_all" | "decisions_only" | "ask_for_prd" | "user_only";
export const question_ask = (a: {
  card?: string;
  kind: QuestionKind;
  text: string;
  context?: string;
  options?: QuestionOption[];
  multi?: boolean;
  approval?: Approval;
  meanwhile?: string;
}) => call<Question>("question_ask", a);
export const question_list = (a: { workspace_id?: string; card?: string; status?: "open" | "answered" | "withdrawn" } = {}) =>
  call<Question[]>("question_list", a);
export const question_get = (a: { question_id: string }) => call<Question>("question_get", a);
export const question_answer = (a: {
  question_id: string;
  selections?: string[];
  notes?: string;
  /** Planner only: "user" relays an answer the user gave in chat, with source_message_id. */
  on_behalf_of?: "user";
  source_message_id?: string;
}) => call<Question>("question_answer", a);
export const question_withdraw = (a: { question_id: string; reason?: string }) => call<Question>("question_withdraw", a);
export const gate_set = (a: { card?: string; kind: GateKind; summary: string }) => call<Gate>("gate_set", a);
export const gate_list = (a: { workspace_id?: string; card?: string } = {}) => call<Gate[]>("gate_list", a);
export const gate_withdraw = (a: { gate_id?: string; card?: string; kind?: GateKind; reason?: string }) => call<Gate>("gate_withdraw", a);
export const gate_clear = (a: { gate_id?: string; card?: string; kind?: GateKind }) => call<Gate>("gate_clear", a);
export interface PlannerPolicyInfo {
  /** The policy in force. */
  policy: PlannerPolicy;
  /** workspace, global or default */
  source: "workspace" | "global" | "default";
  global: PlannerPolicy;
  workspace_id?: string;
  /** The workspace's own policy, when it has one. */
  override?: PlannerPolicy;
  options: PlannerPolicy[];
}
export const planner_policy_get = (a: { workspace_id?: string } = {}) => call<PlannerPolicyInfo>("planner_policy_get", a);
/** Without workspace_id it sets the global policy; with it, that workspace's own ("inherit" removes it). */
export const planner_policy_set = (a: { policy: PlannerPolicy | "inherit"; workspace_id?: string }) => call<PlannerPolicyInfo>("planner_policy_set", a);

// ---- MCP server ----
export interface McpInfo {
  running: boolean;
  url: string;
  port: number;
  token: string;
  tool_count: number;
  connect_command: string;
}
export interface McpCall {
  id: string;
  created_at: string;
  workspace_id: string;
  /** you, planner, session:<nick>, external or rule:<name> */
  actor: string;
  tool: string;
  args: unknown;
  ok: boolean;
  error: string;
  duration_ms: number;
}
export const mcp_info = () => call<McpInfo>("mcp_info", {});
export const mcp_calls = (a: { workspace_id?: string; limit?: number } = {}) => call<McpCall[]>("mcp_calls", a);

// ---- updates ----
export interface UpdateRelease {
  tag: string;
  name: string;
  notes: string;
  /** milliseconds since the epoch */
  date: number;
  url: string;
}
export interface UpdateStatus {
  version: string;
  repo: string;
  latest: UpdateRelease | null;
  upToDate: boolean;
  hasToken: boolean;
  state: "idle" | "checking" | "downloading" | "verifying" | "installing" | "failed" | string;
  message: string;
  lines: string[];
  seq: number;
  installedApp: string;
}
export const get_update_status = () => call<UpdateStatus>("get_update_status", {});
export const check_for_update = () => call<UpdateStatus>("check_for_update", {});
export const start_update = () => call<Record<string, never>>("start_update", {});
export const set_update_token = (a: { token?: string }) => call<UpdateStatus>("set_update_token", a);

/** Subscribe to any Wails event, such as update:output. Returns the unsubscribe function. */
export function onEvent(event: string, cb: (data: unknown) => void): () => void {
  return EventsOn(event, cb);
}

// ---- fields, filters ----
export type FieldType = "text" | "number" | "enum" | "user" | "date" | "bool";
export interface FieldEntry {
  path: string;
  label: string;
  type: FieldType;
  options?: string[];
  filterable: boolean;
  editable: boolean;
  card_chip: boolean;
  source: string;
}
export interface FieldSchema {
  fields: FieldEntry[];
  namespaces: string[];
}
export const field_schema_get = (a: { workspace_id?: string } = {}) => call<FieldSchema>("field_schema_get", a);
export const card_fields_get = (a: { card: string }) => call<{ card_id: string; fields: Record<string, unknown> }>("card_fields_get", a);
export const card_field_set = (a: { card: string; path: string; value: unknown }) =>
  call<{ card: Card; path: string; old: unknown; value: unknown }>("card_field_set", a);
export interface FilterSpec {
  vals?: Record<string, string>;
  q?: string;
  expr?: string;
}
export const filter_eval = (a: { workspace_id?: string; expr?: string; vals?: Record<string, string>; q?: string; include_archived?: boolean }) =>
  call<{ card_ids: string[] }>("filter_eval", a);
export const filter_bar_set = (a: { workspace_id?: string; fields: string[] }) => call<Workspace>("filter_bar_set", a);

// ---- views ----
export interface View {
  id: string;
  created_at: string;
  updated_at: string;
  workspace_id: string;
  name: string;
  filters: FilterSpec;
  position: number;
}
export const view_list = (a: { workspace_id?: string } = {}) => call<View[]>("view_list", a);
export const view_save = (a: { workspace_id?: string; view_id?: string; name: string; filters: FilterSpec }) => call<View>("view_save", a);
export const view_apply = (a: { view_id: string }) => call<{ view: View; card_ids: string[] }>("view_apply", a);
export const view_delete = (a: { view_id: string }) => call<View>("view_delete", a);

// ---- prompts ----
export type PromptKind = "planner" | "session" | "handoff" | "handoff_planner" | "footer_session" | "footer_planner";
export interface PromptInfo {
  kind: PromptKind;
  template: string;
  default: string;
  /** The built-in harness text under this kind's workspace prompt; read-only, empty for handoffs. */
  core: string;
  core_version: number;
  custom: boolean;
  variables: string[];
  unknown: string[];
  warning?: string;
}
export const prompt_get = (a: { workspace_id?: string; kind: PromptKind }) => call<PromptInfo>("prompt_get", a);
export const prompt_set = (a: { workspace_id?: string; kind: PromptKind; template: string }) => call<PromptInfo>("prompt_set", a);
export const prompt_reset = (a: { workspace_id?: string; kind: PromptKind }) => call<PromptInfo>("prompt_reset", a);
export const prompt_render = (a: { workspace_id?: string; kind: PromptKind; card?: string; template?: string }) =>
  call<{ text: string; unknown: string[] }>("prompt_render", a);
export interface PromptLayer {
  name: "core" | "workspace" | "profile" | "card";
  title: string;
  editable: boolean;
  template: string;
  rendered?: string;
}
export const prompt_layers_get = (a: { workspace_id?: string; kind: PromptKind; card?: string }) =>
  call<{ kind: PromptKind; core_version: number; layers: PromptLayer[]; text: string }>("prompt_layers_get", a);
export const hadron_guide = (a: { topic?: string } = {}) =>
  call<{ topic: string; text: string; topics: string[]; core_version: number }>("hadron_guide", a);
export const custom_field_list = (a: { workspace_id?: string } = {}) => call<FieldEntry[]>("custom_field_list", a);
export const custom_field_create = (a: {
  workspace_id?: string;
  name: string;
  label?: string;
  type?: FieldType;
  options?: string[];
  card_chip?: boolean;
}) => call<FieldEntry>("custom_field_create", a);
export const custom_field_update = (a: { workspace_id?: string; name: string; label?: string; options?: string[]; card_chip?: boolean }) =>
  call<FieldEntry>("custom_field_update", a);
export const custom_field_delete = (a: { workspace_id?: string; name: string }) => call<FieldEntry>("custom_field_delete", a);

// ---- rules ----
export type TriggerOn =
  | "field_changed"
  | "column_entered"
  | "card_created"
  | "report"
  | "question_opened"
  | "question_answered"
  | "idle_for"
  | "no_report_for"
  | "cron";
export interface RuleTrigger {
  on: TriggerOn;
  field?: string;
  column?: string;
  kind?: string;
  minutes?: number;
  spec?: string;
}
export type RuleActionType = "move" | "set_field" | "notify" | "tell_planner" | "run_action";
export interface RuleAction {
  type: RuleActionType;
  column_id?: string;
  role?: Role;
  to?: string;
  remember_return?: boolean;
  path?: string;
  value?: unknown;
  title?: string;
  text?: string;
  script?: string;
  action?: string;
}
export interface Rule {
  id: string;
  created_at: string;
  updated_at: string;
  workspace_id: string;
  position: number;
  name: string;
  enabled: boolean;
  trigger: RuleTrigger;
  condition: string;
  actions: RuleAction[];
  builtin: boolean;
}
export interface DryRunItem {
  rule_id: string;
  rule: string;
  card_id: string;
  card: string;
  action: string;
  from: string;
  to: string;
  text: string;
  skipped: boolean;
  reason?: string;
}
export interface RuleLogEntry {
  id: string;
  at: string;
  rule: string;
  kind: "fire" | "skip";
  card_id: string;
  card: string;
  before: unknown;
  after: unknown;
  reason?: string;
}
export const rule_list = (a: { workspace_id?: string } = {}) => call<Rule[]>("rule_list", a);
export const rule_create = (a: {
  workspace_id?: string;
  name: string;
  trigger: RuleTrigger;
  condition?: string;
  actions: RuleAction[];
  enabled?: boolean;
}) => call<Rule>("rule_create", a);
export const rule_update = (a: {
  rule_id: string;
  name?: string;
  trigger?: RuleTrigger;
  condition?: string;
  actions?: RuleAction[];
  enabled?: boolean;
}) => call<Rule>("rule_update", a);
export const rule_reorder = (a: { workspace_id?: string; rule_ids: string[] }) => call<Rule[]>("rule_reorder", a);
export const rule_delete = (a: { rule_id: string }) => call<Rule>("rule_delete", a);
export const rule_dry_run = (a: { workspace_id?: string; rule_id?: string } = {}) => call<DryRunItem[]>("rule_dry_run", a);
export const rule_log = (a: { workspace_id?: string; limit?: number } = {}) => call<RuleLogEntry[]>("rule_log", a);
export type NoticeSound = "none" | "macos" | "needs_you" | "back_to_work";
export const notify = (a: { title: string; body?: string; card?: string; workspace_id?: string; sound?: NoticeSound }) =>
  call<{ title: string; body: string; sent: boolean; reason?: string }>("notify", a);

// ---- macOS notifications ----

export type NotificationEvent = "needs_you" | "done" | "blocked" | "planner_reply" | "message";
export interface NotificationSettings {
  enabled: boolean;
  events: Record<NotificationEvent, boolean>;
  muted_workspaces: string[] | null;
  /** off: silent; macos: the macOS sound; hadron: Hadron's chimes */
  sound: "off" | "macos" | "hadron";
}
export interface NotificationStatus {
  /** unavailable: not running as Hadron.app */
  permission: "allowed" | "denied" | "not_determined" | "unavailable";
  /** none: allowed, but banners and alerts are off */
  alert_style?: "none" | "banner" | "alert";
}
export interface NotificationsOut {
  settings: NotificationSettings;
  status: NotificationStatus;
  events: NotificationEvent[];
}
export const notifications_settings_get = () => call<NotificationsOut>("notifications_settings_get", {});
export const notifications_settings_set = (a: { enabled?: boolean; events?: Partial<Record<NotificationEvent, boolean>>; muted_workspaces?: string[]; sound?: NotificationSettings["sound"] }) =>
  call<NotificationsOut>("notifications_settings_set", a);
export const notifications_test = (a: { card?: string; sound?: NoticeSound } = {}) =>
  call<{ title: string; body: string; sent: boolean; reason?: string }>("notifications_test", a);
export const notifications_open_system_settings = () => call<Record<string, never>>("notifications_open_system_settings", {});

// Voice: Hadron speaks questions, gates, planner replies and reports. All audio plays in Go.
export type VoiceEngineName = "kokoro" | "say";
export type VoiceEvent = "question" | "gate" | "planner_reply" | "done" | "blocked" | "speak";
export type VoiceReplyMode = "always" | "unfocused" | "on_press";
export interface VoiceQuietHours {
  enabled: boolean;
  from: string;
  to: string;
}
export interface VoiceWorkspaceSettings {
  voice: "inherit" | "on" | "off";
  reply_mode?: VoiceReplyMode | "";
  voices?: Partial<Record<VoiceEngineName, string>>;
}
export interface VoiceSettings {
  enabled: boolean;
  voice: string;
  seen?: boolean;
  engines: VoiceEngineName[];
  kokoro_url: string;
  voices: Partial<Record<VoiceEngineName, string>>;
  speed: number;
  volume: number;
  events: Record<VoiceEvent, boolean>;
  reply_mode: VoiceReplyMode;
  quiet_hours: VoiceQuietHours;
  muted_until?: string;
  workspaces: Record<string, VoiceWorkspaceSettings>;
  stt_url?: string;
  stt_model?: string;
  /** The chosen microphone and speaker by uid; empty or missing is the system default. */
  input_device?: string;
  output_device?: string;
  /** True sends every spoken turn to the planner, without the voice helper. */
  helper_off?: boolean;
  /** The voice helper's model: haiku (default) or sonnet. */
  helper_model?: "" | "haiku" | "sonnet";
}
export interface VoiceSettingsOut {
  settings: VoiceSettings;
  events: VoiceEvent[];
  reply_modes: VoiceReplyMode[];
  engine_names: VoiceEngineName[];
}
export interface VoiceSpoken {
  id: string;
  text: string;
  source: string;
  card_id?: string;
  message_id?: string;
  engine?: string;
  outcome: "spoken" | "stopped" | "dropped" | "failed" | "waiting";
  error?: string;
  started_at: string;
}
/** The voice:state event and the top of voice_status. */
export interface VoiceState {
  speaking: boolean;
  current?: VoiceSpoken;
  queue: number;
  last_error?: string;
  error_at?: string;
}
export interface VoiceEngineStatus {
  name: VoiceEngineName;
  enabled: boolean;
  available: boolean;
  detail?: string;
}
export interface VoiceStatusOut extends VoiceState {
  waiting: VoiceSpoken[];
  engines: VoiceEngineStatus[];
  muted: boolean;
  quiet_hours_now: boolean;
  settings: VoiceSettings;
  events: VoiceEvent[];
  reply_modes: VoiceReplyMode[];
  dictation: DictationStatus;
}
export interface VoiceModelFile {
  name: string;
  path: string;
  size: number;
  want: number;
  verified: boolean;
}
export interface VoiceModelStatus {
  /** ready, downloading, failed or missing (absent on Hadron's own voice download). */
  state?: "ready" | "downloading" | "failed" | "missing";
  percent?: number;
  /** The underlying error and the server it came from, for diagnosis. */
  detail?: string;
  host?: string;
  attempts?: number;
  files?: VoiceModelFile[];
  installed: boolean;
  installing: boolean;
  done: number;
  total: number;
  error?: string;
  dir: string;
  custom?: string;
}
export interface DictationStatus {
  model: VoiceModelStatus;
  worker_pid?: number;
  stt_url?: string;
}
/** voice:dictation, while the mic is open and while it transcribes. */
export interface DictationState {
  state: "idle" | "recording" | "transcribing" | "error";
  level: number;
  seconds: number;
  error?: string;
}
export interface VoiceSpeakOut {
  id?: string;
  position?: number;
  queued: boolean;
  stopped?: boolean;
  reason?: string;
  outcome?: "spoken" | "failed" | "stopped" | "dropped";
  engine?: string;
  error?: string;
  note?: string;
}
export const voice_speak = (a: { text?: string; message_id?: string; priority?: "low" | "normal"; card?: string }) =>
  call<VoiceSpeakOut>("voice_speak", a);
export const voice_stop = (a: { keep_queue?: boolean } = {}) => call<{ stopped: boolean }>("voice_stop", a);
export const voice_status = () => call<VoiceStatusOut>("voice_status", {});
export const voice_settings_get = () => call<VoiceSettingsOut>("voice_settings_get", {});
export const voice_settings_set = (a: {
  enabled?: boolean;
  voice?: string;
  seen?: boolean;
  engines?: VoiceEngineName[];
  kokoro_url?: string;
  voices?: Partial<Record<VoiceEngineName, string>>;
  speed?: number;
  volume?: number;
  events?: Partial<Record<VoiceEvent, boolean>>;
  reply_mode?: VoiceReplyMode;
  quiet_hours?: VoiceQuietHours;
  mute?: "off" | "1h" | "tomorrow";
  workspaces?: Record<string, VoiceWorkspaceSettings | null>;
  stt_url?: string;
  stt_model?: string;
  input_device?: string;
  output_device?: string;
  helper?: boolean;
  helper_model?: "haiku" | "sonnet";
}) => call<VoiceSettingsOut>("voice_settings_set", a);

export interface AudioDevice {
  uid: string;
  name: string;
  transport: string;
  default: boolean;
  headphones?: boolean;
}
export interface VoiceDevices {
  inputs: AudioDevice[];
  outputs: AudioDevice[];
  input: string;
  output: string;
  input_missing?: boolean;
  output_missing?: boolean;
}
export const voice_devices = () => call<VoiceDevices>("voice_devices", {});
/** Window-only: keeps the device list current (voice:devices) while a picker is open. */
export const voiceDevicesWatch = (on: boolean) => VoiceDevicesWatch(on);
export function onVoiceDevices(cb: (d: VoiceDevices) => void): () => void {
  return EventsOn("voice:devices", (d: VoiceDevices) => cb(d));
}
export const voice_model_status = () => call<DictationStatus>("voice_model_status", {});
export const voice_model_install = () => call<DictationStatus>("voice_model_install", {});
export const voice_model_remove = () => call<DictationStatus>("voice_model_remove", {});
export function onVoiceModel(cb: (s: VoiceModelStatus) => void): () => void {
  return EventsOn("voice:model", (s: VoiceModelStatus) => cb(s));
}
/**
 * Push-to-talk. These are window-only bindings, not actions: no agent can open the microphone.
 * dictationStop returns what was said; empty means nothing was heard.
 */
export const dictationStart = () => DictationStart();
export const dictationStop = () => DictationStop();
export const dictationCancel = () => DictationCancel();
/** A hands-free conversation: what the orb shows. */
export interface ConversationView {
  /** ending is the grace window before a turn is sent: speaking again carries it on. */
  state: "off" | "starting" | "listening" | "hearing" | "ending" | "transcribing" | "thinking" | "speaking";
  binding?: { workspace_id: string; card_id?: string; label: string };
  level: number;
  /** How far the grace window has run, 0 to 1, while state is ending. */
  grace?: number;
  heard?: string;
  note?: string;
  error?: string;
}
/** Window-only bindings, not actions: no agent can open the microphone. */
export const conversationStart = (workspaceId: string, cardId: string, label: string) => ConversationStart(workspaceId, cardId, label);
export const conversationStop = () => ConversationStop();
export const conversationState = () => ConversationState() as Promise<ConversationView>;
/** The speaker menu's microphone test: a few seconds of the chosen microphone's level. */
export interface MicLevel {
  level: number;
  peak: number;
  sound: boolean;
  done: boolean;
  /** Why no microphone started: it names the device and the stage. */
  error?: string;
  /** The microphone the helper opened (it may have fallen back from the chosen one). */
  input?: string;
}
export const micTest = () => MicTest();
export const micTestStop = () => MicTestStop();
export function onMicLevel(cb: (l: MicLevel) => void): () => void {
  return EventsOn("voice:miclevel", (l: MicLevel) => cb(l));
}
export function onConversation(cb: (s: ConversationView) => void): () => void {
  return EventsOn("voice:conversation", (s: ConversationView) => cb(s));
}
export function onDictation(cb: (s: DictationState) => void): () => void {
  return EventsOn("voice:dictation", (s: DictationState) => cb(s));
}
export const voice_test = (a: { engine?: VoiceEngineName; voice?: string; text?: string; wait?: boolean } = {}) => call<VoiceSpeakOut>("voice_test", a);
export interface VoiceChoice {
  id: string;
  name: string;
  ready: boolean;
  downloading?: boolean;
  progress?: number;
}
export const voice_voices = () => call<{ chosen: string; voices: VoiceChoice[] }>("voice_voices", {});
export function onVoiceLevel(cb: (level: number) => void): () => void {
  return EventsOn("voice:level", (l: number) => cb(l));
}
export function onVoicePrep(cb: (s: VoiceModelStatus) => void): () => void {
  return EventsOn("voice:prep", (s: VoiceModelStatus) => cb(s));
}
export const voice_history = (a: { limit?: number } = {}) => call<VoiceSpoken[]>("voice_history", a);
/** voice:state arrives on every change of what speaks and what waits. */
export function onVoiceState(cb: (s: VoiceState) => void): () => void {
  return EventsOn("voice:state", (s: VoiceState) => cb(s));
}
/** Tells Go whether the window has the focus and which card it shows, so it does not notify about it. */
export const ui_presence = (a: { focused: boolean; workspace_id?: string; card_id?: string }) => call<Record<string, never>>("ui_presence", a);

/** A click on a notification: the workspace, and the card or planner chat to open. */
export interface NotificationOpen {
  workspace_id: string;
  card_id?: string;
  planner?: boolean;
}
export function onNotificationOpen(cb: (e: NotificationOpen) => void): () => void {
  return EventsOn("notification:open", (e: NotificationOpen) => cb(e));
}

export interface NotifyEvent {
  workspace_id: string;
  card_id: string;
  title: string;
  body: string;
}
/** Subscribes to the backend's `notify` event, which a rule's notify action emits. */
export function onNotify(cb: (e: NotifyEvent) => void): () => void {
  return EventsOn("notify", (e: NotifyEvent) => cb(e));
}

// ---- integrations, scripts, links, remote sessions (WI-18) ----

export interface ScriptFieldDef {
  name: string;
  label?: string;
  type: string;
  options?: string[];
  filterable?: boolean;
  editable?: boolean;
  card_chip?: boolean;
}
export interface ScriptPermissions {
  network?: string[];
  secrets?: string[];
  api?: string[];
  exec?: string[];
}
export interface ScriptTestCase {
  name: string;
  op: string;
  ok: boolean;
  error?: string;
  output?: unknown;
}
export interface ScriptTestResult {
  ok: boolean;
  passed: number;
  failed: number;
  cases: ScriptTestCase[];
  ran_at: string;
}
export interface ScriptConfig {
  key: string;
  label: string;
  description: string;
  type: "string" | "number" | "bool";
  required: boolean;
  value: unknown;
}
export type ScriptStatus = "pending" | "enabled" | "disabled" | "rejected";
export interface ScriptView {
  id: string;
  name: string;
  kind: "integration" | "script";
  status: ScriptStatus;
  workspace_id: string;
  global: boolean;
  version: string;
  description: string;
  used_here: boolean;
  fields: ScriptFieldDef[];
  ops: string[];
  permissions: ScriptPermissions;
  new_domains: string[];
  config: ScriptConfig[];
  secrets: { name: string; set: boolean }[];
  tests: number;
  test_result: ScriptTestResult | null;
  poll_seconds: number;
  problems: string[];
  approved_by: string;
  approved_at: string | null;
  sessions: boolean;
  links: number;
  /** the workspace's card discovery, for an integration with ops.discover */
  discover: DiscoverView | null;
}
/** A workspace's card discovery for one integration. */
export interface DiscoverView {
  enabled: boolean;
  /** a column id, name or role; empty means the backlog column */
  column: string;
  max_per_run: number;
  last_run_at: string | null;
  last_created: number;
  last_error: string;
  discovered: number;
}
export interface DiscoverResult {
  created: Card[];
  known: number;
  left: number;
}
export interface Link {
  id: string;
  workspace_id: string;
  card_id: string;
  integration: string;
  item_id: string;
  title: string;
  url: string;
  fields: Record<string, unknown>;
  synced_at: string | null;
}
export interface LinkItem {
  item_id: string;
  title: string;
  url: string;
  fields: Record<string, unknown>;
}
export interface RemoteSession {
  integration: string;
  id: string;
  title: string;
  status: string;
  url: string;
  item_id: string;
}
export interface ScriptLog {
  id: string;
  created_at: string;
  workspace_id: string;
  script_name: string;
  op: string;
  ok: boolean;
  duration_ms: number;
  message: string;
}
export interface RunOpResult {
  output: unknown;
  logs: string[];
  duration_ms: number;
}

type WS = { workspace_id?: string };
export const integration_list = (a: WS = {}) => call<ScriptView[]>("integration_list", a);
export const integration_templates = () => call<{ name: string; description: string }[]>("integration_templates", {});
export const integration_scaffold = (a: WS & { name: string; template?: string; global?: boolean }) => call<ScriptView>("integration_scaffold", a);
export const integration_write_file = (a: WS & { name: string; path: "manifest.json" | "index.js"; content: string }) => call<ScriptView>("integration_write_file", a);
export const integration_read_file = (a: WS & { name: string; path: "manifest.json" | "index.js" }) => call<{ path: string; content: string }>("integration_read_file", a);
export const integration_validate = (a: WS & { name: string }) => call<{ ok: boolean; problems: string[] }>("integration_validate", a);
export const integration_test = (a: WS & { name: string }) => call<ScriptTestResult>("integration_test", a);
export const integration_run_op = (a: WS & { name: string; op: string; input?: unknown }) => call<RunOpResult>("integration_run_op", a);
export const integration_approve = (a: WS & { name: string }) => call<ScriptView>("integration_approve", a);
export const integration_disable = (a: WS & { name: string }) => call<ScriptView>("integration_disable", a);
export const integration_remove = (a: WS & { name: string }) => call<{ removed: string; links_removed: number }>("integration_remove", a);
export const integration_logs = (a: { name?: string; limit?: number } = {}) => call<ScriptLog[]>("integration_logs", a);
export const integration_config_set = (a: { name: string; config: Record<string, unknown> }) => call<ScriptView>("integration_config_set", a);
export const integration_secret_set = (a: { name: string; secret: string; value: string }) => call<ScriptView>("integration_secret_set", a);
export const integration_secret_clear = (a: { name: string; secret: string }) => call<ScriptView>("integration_secret_clear", a);
export const integration_discover_set = (a: WS & { name: string; enabled?: boolean; column?: string; max_per_run?: number; forget?: boolean }) =>
  call<ScriptView>("integration_discover_set", a);
export const integration_discover_run = (a: WS & { name: string }) => call<DiscoverResult>("integration_discover_run", a);
export const integration_use = (a: WS & { name: string; enabled: boolean }) => call<ScriptView>("integration_use", a);

export const script_list = (a: WS = {}) => call<ScriptView[]>("script_list", a);
export const script_scaffold = (a: WS & { name: string; global?: boolean }) => call<ScriptView>("script_scaffold", a);
export const script_write_file = (a: WS & { name: string; path: "manifest.json" | "index.js"; content: string }) => call<ScriptView>("script_write_file", a);
export const script_read_file = (a: WS & { name: string; path: "manifest.json" | "index.js" }) => call<{ path: string; content: string }>("script_read_file", a);
export const script_validate = (a: WS & { name: string }) => call<{ ok: boolean; problems: string[] }>("script_validate", a);
export const script_test = (a: WS & { name: string }) => call<ScriptTestResult>("script_test", a);
export const script_run_op = (a: WS & { name: string; op: string; input?: unknown }) => call<RunOpResult>("script_run_op", a);
export const script_approve = (a: WS & { name: string }) => call<ScriptView>("script_approve", a);
export const script_disable = (a: WS & { name: string }) => call<ScriptView>("script_disable", a);
export const script_remove = (a: WS & { name: string }) => call<{ removed: string; links_removed: number }>("script_remove", a);
export const script_logs = (a: { name?: string; limit?: number } = {}) => call<ScriptLog[]>("script_logs", a);

export const link_list = (a: { card: string }) => call<Link[]>("link_list", a);
export const link_search = (a: { integration: string; q: string }) => call<{ items: LinkItem[] }>("link_search", a);
export const link_add = (a: { card: string; integration: string; item_id: string; title?: string; url?: string }) => call<Link>("link_add", a);
export const link_remove = (a: { link_id: string }) => call<Link>("link_remove", a);
export const link_refresh = (a: { link_id?: string; card?: string }) => call<{ links: Link[]; changed: string[] }>("link_refresh", a);
export const link_action_run = (a: { link_id: string; action: string; input?: unknown }) => call<RunOpResult>("link_action_run", a);

export const remote_session_list = (a: { integration?: string; card?: string } = {}) => call<RemoteSession[]>("remote_session_list", a);
export const remote_session_output = (a: { integration: string; id: string }) => call<{ text: string }>("remote_session_output", a);
export const remote_session_send = (a: { integration: string; id: string; text: string }) => call<unknown>("remote_session_send", a);
export const remote_session_start = (a: { integration: string; card?: string; item_id?: string; prompt?: string }) => call<RemoteSession>("remote_session_start", a);
export const remote_session_stop = (a: { integration: string; id: string }) => call<unknown>("remote_session_stop", a);
export const card_chips = (a: WS = {}) => call<Record<string, { path: string; label: string; value: unknown }[]>>("card_chips", a);

// ---- dashboard ----
export type BlockType = "stats" | "bars" | "table" | "heatmap" | "prose" | "planner" | "activity" | "custom" | "group";
export interface BlockSource {
  query?: string;
  args?: Record<string, unknown>;
  height?: number;
  columns?: { key: string; label: string }[];
  /** the chat message a pinned widget came from */
  from?: string;
  /** heatmap: "strip" (default for non-date keys) or "calendar" (chosen automatically when every key is YYYY-MM-DD) */
  layout?: "strip" | "calendar";
  /** heatmap calendar: weeks shown, 1 to 53 (default 26) */
  weeks?: number;
  /** heatmap: what is counted ("deploys"), for tooltips and the total line */
  unit?: string;
  /** group: the card ids it watches, in order */
  cards?: string[];
  [k: string]: unknown;
}
export interface Block {
  id: string;
  created_at: string;
  updated_at: string;
  workspace_id: string;
  position: number;
  type: BlockType;
  title: string;
  span: 1 | 2;
  source: BlockSource;
  html: string;
  schedule: string;
  text: string;
  text_at: string | null;
}
export interface DashResult {
  query: string;
  shape: "groups" | "rows";
  groups: { key: string; label: string; count: number }[];
  rows: Record<string, unknown>[];
  /** Queries an integration script defines are served from a cache: how old the data is, in seconds. */
  age_s?: number;
  /** nothing has been fetched yet; a fetch is under way */
  pending?: boolean;
  /** older than its time to live, being refreshed */
  stale?: boolean;
  /** why the last refresh failed; the data shown is the last good one */
  error?: string;
}
export interface BlockView extends Block {
  data: DashResult | null;
  error?: string;
}
export interface DashQueryInfo {
  name: string;
  shape: string;
  doc: string;
  args: unknown;
  any_args?: boolean;
}
export interface BlockSpec {
  type: BlockType;
  title: string;
  span?: 1 | 2;
  source?: BlockSource;
  html?: string;
  text?: string;
  schedule?: string;
}
export const dash_get = (a: { workspace_id?: string } = {}) => call<{ blocks: BlockView[]; queries: DashQueryInfo[] }>("dash_get", a);
export const dash_set = (a: { workspace_id?: string; blocks: BlockSpec[] }) => call<Block[]>("dash_set", a);
export const dash_block_add = (a: BlockSpec & { workspace_id?: string; position?: number }) => call<Block>("dash_block_add", a);
export const dash_block_update = (a: { block_id: string; title?: string; span?: 1 | 2; source?: BlockSource; html?: string; text?: string; schedule?: string }) =>
  call<Block>("dash_block_update", a);
export const dash_block_move = (a: { block_id: string; position: number }) => call<Block[]>("dash_block_move", a);
export const dash_block_remove = (a: { block_id: string }) => call<Block>("dash_block_remove", a);
export const dash_block_refresh = (a: { block_id: string }) => call<BlockView>("dash_block_refresh", a);
export const dash_query_run = (a: { workspace_id?: string; query: string; args?: Record<string, unknown> }) => call<DashResult>("dash_query_run", a);
export const widget_pin = (a: { message_id: string; title?: string }) => call<Block>("widget_pin", a);

// ---- card groups (dashboard blocks of type "group") ----
/** One card of a group, as the server resolves it. Live fields also come from the board. */
export interface GroupCardRow {
  id: string;
  nick: string;
  key: string;
  title: string;
  column: string;
  column_id: string;
  stage: string;
  liveness: Liveness;
  needs_you: boolean;
  question: string;
  /** the card channel's last line */
  last: string;
  last_kind: string;
  last_author: string;
  last_at: string;
}
export interface CardGroup {
  id: string;
  title: string;
  span: 1 | 2;
  position: number;
  cards: GroupCardRow[];
}
export const card_group_list = (a: { workspace_id?: string; card?: string } = {}) => call<CardGroup[]>("card_group_list", a);
export const card_group_create = (a: { workspace_id?: string; title: string; cards?: string[]; span?: 1 | 2; position?: number }) =>
  call<CardGroup>("card_group_create", a);
export const card_group_add = (a: { workspace_id?: string; group: string; cards: string[]; position?: number }) => call<CardGroup>("card_group_add", a);
export const card_group_remove = (a: { workspace_id?: string; group: string; cards: string[] }) => call<CardGroup>("card_group_remove", a);
export const card_group_move = (a: { workspace_id?: string; card: string; from?: string; to: string; position?: number; copy?: boolean }) =>
  call<CardGroup[]>("card_group_move", a);

// ---- config history (revert) ----

export interface HistoryEntry {
  id: string;
  at: string;
  actor: string;
  actor_kind: string;
  action: string;
  kind: string;
  summary: string;
  reverted: boolean;
  revertible: boolean;
  reason?: string;
}
export interface DiffEntry {
  field: string;
  before: unknown;
  after: unknown;
}
export const config_history = (a: { workspace_id?: string; limit?: number; actor?: string } = {}) => call<HistoryEntry[]>("config_history", a);
export const config_diff = (a: { change_id: string }) => call<{ change: HistoryEntry; diff: DiffEntry[] }>("config_diff", a);
export const config_revert = (a: { change_id: string }) => call<{ reverted: HistoryEntry; summary: string }>("config_revert", a);

// ---- card worktrees ----

export interface Worktree {
  nick: string;
  path: string;
  branch: string;
  dirty: boolean;
  card_id: string;
}
export const worktree_list = (a: { workspace_id?: string } = {}) => call<Worktree[]>("worktree_list", a);
export const worktree_remove = (a: { card: string; force?: boolean; workspace_id?: string }) =>
  call<{ removed: string; branch: string; note: string }>("worktree_remove", a);

// ---- adopting existing Claude Code conversations ----

export interface Adoptable {
  claude_session_id: string;
  first_user_message: string;
  last_activity: string;
  size: number;
  /** The folder the conversation was run in, read from its transcript. */
  cwd: string;
  already_in_hadron: boolean;
  held_by?: string;
}
export interface AdoptResult {
  card?: Card;
  status: Partial<SessionStatus>;
  warning: string;
}
// ---- free sessions: the Sessions space's terminals, global with an optional workspace tag ----

export type FreeKind = "shell" | "claude";
export interface FreeSession {
  id: string;
  created_at: string;
  updated_at: string;
  name: string;
  kind: FreeKind;
  command: string;
  /** a running shell's current folder */
  cwd: string;
  workspace_id: string;
  pid: number;
  status: "running" | "exited";
  exit_code: number;
  claude_session_id: string;
  started_at: string;
  ended_at: string | null;
  restore: boolean;
  running: boolean;
  liveness: string;
  /** what runs in the foreground: the shell, vim, htop, claude */
  program: string;
  error?: string;
}
export interface FreeList {
  sessions: FreeSession[];
  default_cwd: string;
}
export const free_session_start = (a: { kind?: FreeKind; cwd?: string; name?: string; workspace_id?: string } = {}) => call<FreeSession>("free_session_start", a);
export const free_session_list = (a: { workspace_id?: string } = {}) => call<FreeList>("free_session_list", a);
export const free_session_send = (a: { session: string; text?: string; enter?: boolean; keys?: string[] }) => call<FreeSession>("free_session_send", a);
export const free_session_read_screen = (a: { session: string; lines?: number; scrollback?: boolean }) => call<ScreenOut>("free_session_read_screen", a);
export const free_session_stop = (a: { session: string; close?: boolean }) => call<{ id: string; stopped: boolean; closed: boolean }>("free_session_stop", a);
export const free_session_restart = (a: { session: string }) => call<FreeSession>("free_session_restart", a);
export const free_session_update = (a: { session: string; name?: string; workspace_id?: string }) => call<FreeSession>("free_session_update", a);
export const free_session_to_card = (a: { session: string; nick: string; workspace_id?: string; key?: string; column_id?: string }) =>
  call<{ card: Card; status: SessionStatus; warning?: string }>("free_session_to_card", a);

export const session_adoptable_list = (a: { workspace_id?: string; cwd?: string; all?: boolean } = {}) => call<Adoptable[]>("session_adoptable_list", a);
export const session_adopt = (a: { workspace_id?: string; claude_session_id: string; nick: string; key?: string; column_id?: string; start?: boolean; handoff?: boolean; launch_profile?: string; cwd?: string }) =>
  call<AdoptResult>("session_adopt", a);
export const planner_adopt = (a: { workspace_id?: string; claude_session_id: string; handoff?: boolean; launch_profile?: string; cwd?: string }) =>
  call<AdoptResult>("planner_adopt", a);

// ---- importing a planner folder ----

export interface ImportCard {
  nick: string;
  key: string;
  action: "create" | "skip";
  reason?: string;
  column: string;
  stage: string;
  liveness: string;
  claude_session_id: string;
  messages: number;
  questions: number;
  open_questions: number;
  gates: number;
}
export interface ImportPlan {
  dir: string;
  dry_run: boolean;
  cards: ImportCard[];
  created: number;
  skipped: number;
  messages: number;
  questions: number;
  gates: number;
  unmatched_log_lines: number;
  warnings: string[];
}
export const workspace_import_planner_dir = (a: { workspace_id?: string; dir?: string; dry_run?: boolean; timeout_seconds?: number } = {}) =>
  call<ImportPlan>("workspace_import_planner_dir", a);

// ---- diagnostics ----

export interface LogLine {
  time: string;
  level: "debug" | "info" | "warn" | "error";
  msg: string;
  fields?: Record<string, unknown>;
  raw: string;
}
export interface Diagnostics {
  version: string;
  macos: string;
  arch: string;
  home: string;
  log_dir: string;
  debug_logging: boolean;
  actions: number;
  settings: Record<string, unknown>;
  recent_log_lines: string[];
}
export const client_log = (a: { level: "error" | "warn" | "info" | "debug"; message: string; stack?: string }) => call<unknown>("client_log", a);
export const logs_tail = (a: { lines?: number; level?: string; contains?: string } = {}) => call<LogLine[]>("logs_tail", a);
export const diagnostics_get = () => call<Diagnostics>("diagnostics_get", {});
export const debug_logging_set = (a: { enabled: boolean }) => call<{ enabled: boolean; log_dir: string }>("debug_logging_set", a);

// ---- feedback inbox ----

export type FeedbackKind = "bug" | "idea" | "annoyance" | "praise";
export type FeedbackStatus = "new" | "planned" | "in_progress" | "done" | "wontfix";
export interface Feedback {
  id: string;
  created_at: string;
  kind: FeedbackKind;
  text: string;
  area: string;
  version: string;
  diagnostics: unknown;
  status: FeedbackStatus;
  note: string;
  github_url: string;
  /** the note has a GitHub issue (github_url), so it is not sent again */
  shared: boolean;
}
export const feedback_create = (a: { kind: FeedbackKind; text: string; area?: string; attach_diagnostics?: boolean }) => call<Feedback>("feedback_create", a);
export const feedback_list = (a: { status?: FeedbackStatus } = {}) => call<Feedback[]>("feedback_list", a);
export const feedback_update = (a: { id: string; status?: FeedbackStatus; note?: string; github_url?: string }) => call<Feedback>("feedback_update", a);

/** A note as it would be shared on GitHub, for review and editing. */
export interface FeedbackDraft {
  title: string;
  body: string;
  labels: string[];
  /** what was replaced: "paths", "user name", "host name" */
  removed: string[] | null;
}
export interface FeedbackSendOut {
  draft: FeedbackDraft;
  /** private words found in the title or body; sending is refused while there are any */
  private_hits: string[] | null;
  /** token: the issue is created; browser: a filled-in new-issue page opens */
  via: "token" | "browser";
  url?: string;
  note: Feedback;
}
export const feedback_send = (a: { id: string; preview?: boolean; title?: string; body?: string; keep_details?: boolean }) => call<FeedbackSendOut>("feedback_send", a);

/** A note some Hadron user shared: an open feedback issue on GitHub. */
export interface SharedFeedback {
  number: number;
  title: string;
  url: string;
  kind: FeedbackKind | "";
  version: string;
  area: string;
  text: string;
  note_id?: string;
  created_at: string;
  /** the local note for it: yours, or one you imported */
  local_id?: string;
}
export interface SharedFeedbackList {
  issues: SharedFeedback[] | null;
  fetched_at: string;
  error?: string;
}
export const feedback_list_shared = (a: { refresh?: boolean } = {}) => call<SharedFeedbackList>("feedback_list_shared", a);
export const feedback_import_shared = (a: { number: number }) => call<Feedback>("feedback_import_shared", a);

export interface FeedbackSharing {
  repo: string;
  has_token: boolean;
  private_words: string[] | null;
}
export const feedback_sharing_get = () => call<FeedbackSharing>("feedback_sharing_get", {});
export const feedback_sharing_set = (a: { private_words: string[] }) => call<FeedbackSharing>("feedback_sharing_set", a);
export const set_feedback_token = (a: { token: string }) => call<FeedbackSharing>("set_feedback_token", a);

// ---- routines ----

/** A prompt sent to the planner or a card's session on a schedule. */
export interface Routine {
  id: string;
  created_at: string;
  updated_at: string;
  workspace_id: string;
  name: string;
  enabled: boolean;
  /** a five-field cron spec in local time, or empty when every_minutes is set */
  cron: string;
  every_minutes: number;
  target: "planner" | "card";
  card_id: string;
  prompt: string;
  catch_up: boolean;
  next_run_at: string | null;
  last_run_at: string | null;
  last_result: string;
}
export const routine_list = (a: { workspace_id?: string } = {}) => call<Routine[]>("routine_list", a);
export const routine_create = (a: {
  workspace_id?: string;
  name: string;
  cron?: string;
  every_minutes?: number;
  target?: "planner" | "card";
  card?: string;
  prompt: string;
  enabled?: boolean;
  catch_up?: boolean;
}) => call<Routine>("routine_create", a);
export const routine_update = (a: {
  routine_id: string;
  name?: string;
  cron?: string;
  every_minutes?: number;
  target?: "planner" | "card";
  card?: string;
  prompt?: string;
  enabled?: boolean;
  catch_up?: boolean;
}) => call<Routine>("routine_update", a);
export const routine_delete = (a: { routine_id: string }) => call<{ deleted: string }>("routine_delete", a);
export const routine_run = (a: { routine_id: string }) => call<Routine>("routine_run", a);

// ---- tag colours ----

export type TagColor = "grey" | "blue" | "teal" | "green" | "lime" | "amber" | "orange" | "red" | "pink" | "purple";
export interface ChipColorRule {
  path: string;
  value: string;
  color: TagColor;
}
export interface ChipColors {
  palette: TagColor[];
  rules: ChipColorRule[];
  /** field paths whose uncoloured values stay grey */
  plain: string[];
}
export const chip_color_list = (a: { workspace_id?: string } = {}) => call<ChipColors>("chip_color_list", a);
export const chip_color_set = (a: { workspace_id?: string; path: string; value: string; color?: TagColor | "" }) => call<ChipColors>("chip_color_set", a);
export const chip_color_auto_set = (a: { workspace_id?: string; path: string; auto: boolean }) => call<ChipColors>("chip_color_auto_set", a);

// ---- how the chats look ----

/** on: frosted glass; solid: the same bubbles on opaque surfaces (macOS Reduce transparency); off */
export type GlassMode = "on" | "solid" | "off";
export interface UIDisplay {
  reduce_transparency: boolean;
  glass_chats: boolean;
  glass: GlassMode;
  /** the Glass transparency setting (ui.glass_transparency): 0 the theme's own glass, 100 the most see-through */
  glass_transparency: number;
  /** what every glass surface's alpha is multiplied by: 1 at 0, down to 0.4 at 100 */
  glass_scale: number;
}
export const ui_display_get = () => call<UIDisplay>("ui_display_get", {});

// ---- tutorial ----

/** Asks the window to start the tutorial (the planner's way in; the window opens it directly). */
/** Plays one of Hadron's sounds as the app does: silent when Sounds are off, at the Sounds volume. */
export const sound_play = (a: { sound: string }) => call<{ played: boolean; volume: number }>("sound_play", a);
export const tutorial_show = (a: { chapter?: "basics" | "planner" | "automate" | "mcp" } = {}) => call<{ chapter?: string }>("tutorial_show", a);

// ---- themes ----

export const theme_list = () => call<import("./theme").ThemeList>("theme_list");
export const theme_set = (a: { theme?: string; light?: string; dark?: string }) => call<import("./theme").ThemeChoice>("theme_set", a);
export interface ThemeTokens {
  theme: string;
  name: string;
  mode: "light" | "dark";
  tokens: Record<string, string>;
  fonts: Record<string, string>;
  kit: string[];
  note: string;
}
export const theme_tokens = (a: { mode?: "light" | "dark" } = {}) => call<ThemeTokens>("theme_tokens", a);
export const theme_save = (a: { theme: { id?: string; name: string; mode: "light" | "dark"; tokens: Record<string, string> } }) => call<import("./theme").ThemeDef>("theme_save", a);
export const theme_import = (a: { path?: string; json?: string; name?: string }) => call<import("./theme").ThemeDef>("theme_import", a);
export const theme_export = (a: { id: string; path?: string }) => call<{ path: string; json: string }>("theme_export", a);
export const theme_delete = (a: { id: string }) => call<import("./theme").ThemeChoice>("theme_delete", a);

// ---- sounds ----

export type SoundKind = "needs_you" | "back_to_work";
export const sound_preview = (a: { sound: SoundKind; volume?: number }) => call<{ played: SoundKind; volume: number }>("sound_preview", a);

// ---- remote access ----

export interface RemoteStatus {
  available: boolean;
  paired: boolean;
  enabled: boolean;
  state: "unavailable" | "unpaired" | "off" | "connecting" | "online" | "offline";
  since: string;
  remote_workspace_name: string;
  local_workspace_id: string;
  local_workspace_name: string;
  device_id: string;
  last_error: string;
  pending: number;
}
export const remote_status = () => call<RemoteStatus>("remote_status", {});
export const remote_pair = (a: { code: string; workspace_id: string }) => call<RemoteStatus>("remote_pair", a);
export const remote_unpair = () => call<RemoteStatus>("remote_unpair", {});
export const remote_enable = (a: { enabled: boolean }) => call<RemoteStatus>("remote_enable", a);
export interface RemoteWorkspace {
  workspace_id: string;
  name: string;
  shared: boolean;
  default: boolean;
}
export const remote_workspaces = () => call<RemoteWorkspace[]>("remote_workspaces", {});
export const remote_workspace_share = (a: { workspace_id: string; shared: boolean }) => call<RemoteWorkspace>("remote_workspace_share", a);
export const remote_file_send = (a: { in_reply_to: string; path: string }) =>
  call<{ file_id: string; name: string; size: number; sha256: string }>("remote_file_send", a);
export const remote_approval_request = (a: { in_reply_to: string; operation: string; params?: Record<string, unknown>; summary: string }) =>
  call<{ approval_id: string; status: string }>("remote_approval_request", a);
