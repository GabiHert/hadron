import { IntegrationsTab } from "./IntegrationsTab";
import { ImportTab } from "./ImportTab";
import { HistoryTab } from "./HistoryTab";
import { McpPanel } from "./McpPanel";
import { PromptsTab } from "./PromptsTab";
import { RulesTab } from "./RulesTab";
import { RoutinesTab } from "./RoutinesTab";
import { SoundsTab } from "./SoundsTab";
import { NotificationsTab } from "./NotificationsTab";
import { RemoteTab } from "./RemoteTab";
import { TagsTab } from "./TagColors";
import { UpdatesCard } from "./UpdatesCard";
import { DiagnosticsTab } from "./DiagnosticsTab";
import { FeedbackTab } from "./FeedbackTab";
import { ModelsTab, useModels } from "./ModelsTab";
import { GeneralTab } from "./GeneralTab";
import { KeyboardTab } from "./KeyboardTab";
import { AppearanceTab } from "./AppearanceTab";
import { PlannerTab } from "./PlannerTab";
import { ProfileOptions } from "./ProfileGrant";
import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import * as api from "../api";
import type { Adoptable, Column, LaunchProfile } from "../api";
import { ROLES, SWATCHES, slug, tildePath } from "../lib";
import { isClaudeModel, type Board } from "../state/useBoard";
import { formatVersion } from "./Header";
import { Icon } from "./ui";
import { AdoptList, nickFrom } from "./AdoptList";

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * A dialog's backdrop. It keeps the focus inside the dialog (Tab and ⇧Tab wrap), closes on Esc and
 * on a click outside, and gives the focus back to where it was when the dialog closes.
 */
export function Scrim({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    // autoFocus fields focus themselves; otherwise the first control of the dialog does.
    const t = setTimeout(() => {
      const el = ref.current;
      if (el && !el.contains(document.activeElement)) (el.querySelector<HTMLElement>("[autofocus]") ?? el.querySelector<HTMLElement>(`.mb ${FOCUSABLE}`) ?? el.querySelector<HTMLElement>(FOCUSABLE))?.focus();
    }, 0);
    return () => {
      clearTimeout(t);
      // Only when the focus was lost with the dialog: a command that moved it on keeps its place.
      setTimeout(() => {
        if (back && back.isConnected && (document.activeElement === document.body || document.activeElement === null)) back.focus({ preventScroll: true });
      }, 0);
    };
  }, []);
  return (
    <div
      className="scrim"
      ref={ref}
      onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.defaultPrevented && !e.metaKey && !e.ctrlKey && !e.altKey) {
          e.preventDefault();
          e.stopPropagation();
          close.current();
          return;
        }
        if (e.key !== "Tab") return;
        const all = Array.from(ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []).filter((x) => !x.closest("[hidden]"));
        if (!all.length) return;
        const first = all[0];
        const last = all[all.length - 1];
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }}
    >
      {children}
    </div>
  );
}

export function ModalHead({ id, title, onClose }: { id: string; title: string; onClose: () => void }) {
  return (
    <div className="mh">
      <h3 id={id}>{title}</h3>
      <button className="ibtn" onClick={onClose} aria-label="Close"><Icon name="close" /></button>
    </div>
  );
}

/**
 * A folder path you can type, with a Choose… button that opens the macOS folder picker at the
 * typed path (or its nearest existing parent, else home). The chosen folder replaces the text.
 */
export function FolderInput({ id, labelledBy, value, onChange, onError }: { id: string; labelledBy: string; value: string; onChange: (v: string) => void; onError: (text: string) => void }) {
  const [picking, setPicking] = useState(false);
  const choose = async () => {
    setPicking(true);
    try {
      const dir = await api.chooseFolder(value);
      if (dir) onChange(dir);
    } catch (e) {
      onError(e instanceof Error ? e.message : String(e));
    } finally {
      setPicking(false);
    }
  };
  return (
    <div style={{ display: "flex", gap: 6 }}>
      <input id={id} className="in mono" style={{ flex: 1, minWidth: 0 }} aria-labelledby={labelledBy} value={value} onChange={(e) => onChange(e.target.value)} />
      <button type="button" className="btn" disabled={picking} title="Choose the folder in Finder" onClick={() => void choose()}>
        Choose…
      </button>
    </div>
  );
}

export function NewWorkspace({ board, onClose }: { board: Board; onClose: () => void }) {
  const [name, setName] = useState("");
  const [root, setRoot] = useState("~/Documents/Projects/");
  const [color, setColor] = useState(SWATCHES[(board.visible.length) % SWATCHES.length]);
  const [tpl, setTpl] = useState<"planner" | "simple" | "copy">("planner");
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setBusy(true);
    const w = await board.actions.createWorkspace({ name: name.trim(), root, color, template: tpl, ...(tpl === "copy" && board.ws ? { copy_from: board.ws.id } : {}) });
    setBusy(false);
    if (w) onClose();
  };
  return (
    <Scrim onClose={onClose}>
      <div className="modal" role="dialog" aria-modal="true" aria-labelledby="nw-t">
        <ModalHead id="nw-t" title="New workspace" onClose={onClose} />
        <div className="mb">
          <label className="field"><span>Name</span><input id="nw-name" className="in" autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Side project" /></label>
          <div className="field">
            <span id="nw-root-l">Root folder</span>
            <FolderInput id="nw-root" labelledBy="nw-root-l" value={root} onChange={setRoot} onError={board.actions.toast} />
          </div>
          <div className="field">
            <span>Colour</span>
            <div className="swatches">
              {SWATCHES.map((c) => <button key={c} className={"sw" + (color === c ? " on" : "")} style={{ background: c }} onClick={() => setColor(c)} aria-label={`Colour ${c}`} />)}
            </div>
          </div>
          <label className="field">
            <span>Columns</span>
            <select id="nw-tpl" className="in" value={tpl} onChange={(e) => setTpl(e.target.value as typeof tpl)}>
              <option value="planner">Planner default: Needs you, Working, Blocked, Done, Backlog</option>
              <option value="simple">Simple: To do, Doing, Done</option>
              {board.ws ? <option value="copy">Copy columns from {board.ws.name}</option> : null}
            </select>
          </label>
          <p className="hint" style={{ margin: 0 }}>You can rename columns and add rules later, or ask the planner to.</p>
        </div>
        <div className="mf">
          <button className="btn" onClick={onClose}>Cancel</button>
          <button className="btn pri" disabled={!name.trim() || busy} onClick={() => void submit()}>Create workspace</button>
        </div>
      </div>
    </Scrim>
  );
}

/** "brief" becomes "Brief"; the label also says what the profile runs. */
export function profileLabel(p: LaunchProfile): string {
  const name = p.name.charAt(0).toUpperCase() + p.name.slice(1);
  const first = p.first_prompt.replace(/\{\{nick\}\}/g, "{nick}").replace(/\{\{key\}\}/g, "{key}").replace(/\{\{title\}\}/g, "{title}");
  return `${name}: ${p.command}${first ? `, then ${first}` : ", no first prompt"}`;
}

/** The one-line explanation under the picker: what Hadron will run and type. */
export function profileExplanation(p: LaunchProfile | undefined, nick: string, key: string): string {
  if (!p) return "claude --append-system-prompt <hadron session prompt>";
  const runtime = p.command.split("/").pop();
  const base = runtime === "codex" ? `${p.command} with Hadron tools and session instructions` : runtime === "claude" ? `${p.command} --mcp-config <hadron mcp.json> --append-system-prompt <hadron session prompt>` : p.command;
  const first = p.first_prompt
    .replace(/\{\{nick\}\}/g, nick || "{nick}")
    .replace(/\{\{key\}\}/g, key || nick || "{key}")
    .replace(/\{\{title\}\}/g, "{title}")
    .trim();
  return first ? `${base}  →  ${first}` : base;
}

export function NewSession({ board, onClose, columnId }: { board: Board; onClose: () => void; columnId?: string }) {
  const { columns, ws } = board;
  const active = (columns.find((c) => c.role === "active") ?? columns[0])?.id ?? "";
  const [nickIn, setNick] = useState("");
  const [key, setKey] = useState("");
  const [col, setCol] = useState(columnId && columns.some((c) => c.id === columnId) ? columnId : active);
  const [profiles, setProfiles] = useState<LaunchProfile[]>([]);
  const [profile, setProfile] = useState("");
  const [busy, setBusy] = useState(false);
  const [cardPrompt, setCardPrompt] = useState("");
  const [model, setModel] = useState("");
  const [folder, setFolder] = useState("");
  const { info: modelInfo } = useModels(ws?.id ?? "", board.actions.toast);
  const nick = slug(nickIn);
  const [adopting, setAdopting] = useState(false);
  const [picked, setPicked] = useState<Adoptable | null>(null);
  const [adoptProfile, setAdoptProfile] = useState("");
  const adopt = async () => {
    if (!picked) return;
    setBusy(true);
    const out = await board.actions.run(() => api.session_adopt({ workspace_id: ws?.id, claude_session_id: picked.claude_session_id, nick, key: key.trim() || undefined, column_id: col || undefined, ...(adoptProfile ? { launch_profile: adoptProfile } : {}), ...(picked.cwd ? { cwd: picked.cwd } : {}) }));
    setBusy(false);
    if (!out) return;
    if (out.card) board.actions.select(out.card.id);
    board.actions.toast(out.warning);
    onClose();
  };
  useEffect(() => {
    let alive = true;
    api
      .launch_profile_list(ws ? { workspace_id: ws.id } : {})
      .then((list) => {
        if (!alive) return;
        setProfiles(list);
        // Brief first is the usual start; fall back to the first profile the workspace has.
        setProfile((cur) => cur || (list.find((p) => p.name === "brief") ?? list[0])?.name || "");
      })
      .catch((e) => board.actions.toast(e instanceof Error ? e.message : String(e)));
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ws?.id]);
  const chosen = profiles.find((p) => p.name === profile);
  const codex = chosen?.command.split("/").pop() === "codex";
  const submit = async () => {
    setBusy(true);
    const card = await board.actions.createCard({ nick, key: key.trim() || undefined, column_id: col || undefined, launch_profile: profile || undefined, ...(cardPrompt.trim() ? { prompt: cardPrompt } : {}), ...(model ? { model } : {}), ...(folder.trim() ? { cwd: folder.trim() } : {}) });
    setBusy(false);
    if (card) onClose();
  };
  return (
    <Scrim onClose={onClose}>
      <div className="modal" role="dialog" aria-modal="true" aria-labelledby="ns-t">
        <ModalHead id="ns-t" title="New session" onClose={onClose} />
        {adopting ? (
        <>
        <div className="mb">
          <AdoptList workspaceId={ws?.id ?? ""} root={ws?.root ?? ""} picked={picked?.claude_session_id ?? ""} onError={board.actions.toast} onPick={(a) => { setPicked(a); setNick(nickFrom(a.first_user_message)); }} />
          {picked ? (
            <>
              {picked.cwd ? <p className="hint" aria-label="Adopted folder" style={{ margin: 0 }}>Runs in <span className="mono">{tildePath(picked.cwd)}</span></p> : null}
              <label className="field"><span>Nickname</span><input id="ad-nick" className="in" autoFocus value={nickIn} onChange={(e) => setNick(e.target.value)} placeholder="billing-fix" /></label>
              <label className="field"><span>Key (optional)</span><input id="ad-key" className="in mono" value={key} onChange={(e) => setKey(e.target.value.toUpperCase())} placeholder="ACME-550" /></label>
              <label className="field"><span>Launch profile</span>
                <select id="ad-prof" className="in" aria-label="Adopt launch profile" value={adoptProfile} onChange={(e) => setAdoptProfile(e.target.value)}>
                  <ProfileOptions profiles={profiles.filter((p) => p.command.split("/").pop() !== "codex")} current={adoptProfile} />
                </select>
              </label>
              <label className="field"><span>Column</span>
                <select id="ad-col" className="in" value={col} onChange={(e) => setCol(e.target.value)}>{columns.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</select>
              </label>
            </>
          ) : null}
        </div>
        <div className="mf">
          <button className="btn" onClick={() => { setAdopting(false); setPicked(null); }}>Back</button>
          <button className="btn pri" disabled={!picked || !nick || busy} onClick={() => void adopt()}>Adopt</button>
        </div>
        </>
        ) : (
        <>
        <div className="mb">
          <label className="field"><span>Nickname</span><input id="ns-nick" className="in" autoFocus value={nickIn} onChange={(e) => setNick(e.target.value)} placeholder="billing-fix" /></label>
          <label className="field"><span>Key (optional)</span><input id="ns-key" className="in mono" value={key} onChange={(e) => setKey(e.target.value.toUpperCase())} placeholder="ACME-550" /></label>
          <label className="field"><span>Column</span>
            <select id="ns-col" className="in" value={col} onChange={(e) => setCol(e.target.value)}>{columns.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</select>
          </label>
          <label className="field">
            <span>Launch profile <span className="hint" style={{ fontWeight: 400 }}>· a saved recipe for how the session starts: command, model, first prompt, env, MCP servers, worktree</span></span>
            <select id="ns-prof" className="in" value={profile} onChange={(e) => { setProfile(e.target.value); setModel(""); }}>
              {profiles.length === 0 ? <option value="">Plain claude, no first prompt</option> : null}
              {profiles.map((p) => <option key={p.id} value={p.name}>{profileLabel(p)}</option>)}
            </select>
          </label>
          <label className="field">
            <span>Folder (optional)</span>
            <input id="ns-cwd" className="in mono" aria-label="Session folder" value={folder} onChange={(e) => setFolder(e.target.value)} placeholder={ws?.root ?? ""} />
            <span className="hint">Where the session runs. Empty means the workspace root; ~ is expanded.</span>
          </label>
          <label className="field">
            <span>Model</span>
            <select id="ns-model" className="in" aria-label="Model" value={model} onChange={(e) => setModel(e.target.value)}>
              <option value="">{codex ? "Codex default" : "Default"}</option>
              {(modelInfo?.models ?? []).filter((m) => !codex || !isClaudeModel(m.id)).map((m) => <option key={m.id} value={m.id}>{m.label || m.id}</option>)}
            </select>
          </label>
          <label className="field">
            <span>Extra instructions for this session</span>
            <textarea id="ns-prompt" className="in mono" rows={3} value={cardPrompt} onChange={(e) => setCardPrompt(e.target.value)} />
            <span className="hint">Added to the system prompt after the workspace and launch profile prompts.</span>
          </label>
          <div className="code" id="ns-explain" aria-label="What this profile runs">{profileExplanation(chosen, nick, key.trim())}</div>
          {nickIn && nick !== nickIn ? <p className="hint" style={{ margin: 0 }}>The nickname will be saved as <b>{nick}</b>.</p> : null}
        </div>
        <div className="mf">
          <button className="btn" onClick={onClose}>Cancel</button>
          <button className="btn" aria-label="Bring in a session" onClick={() => { setAdopting(true); setNick(""); }}>Bring in a session</button>
          <button className="btn pri" disabled={!nick || busy} onClick={() => void submit()}>Start session</button>
        </div>
        </>
        )}
      </div>
    </Scrim>
  );
}

type SettingsCtx = { onWhatsNew?: () => void; onTutorial?: (chapter?: string) => void };
type SettingsTab = { id: string; label: string; render: (board: Board, ctx: SettingsCtx) => ReactNode };

/** Add a tab by adding an entry. */
export const SETTINGS_TABS: SettingsTab[] = [
  { id: "general", label: "General", render: (b, ctx) => <GeneralTab toast={b.actions.toast} onTutorial={ctx.onTutorial} /> },
  { id: "appearance", label: "Appearance", render: (b) => <AppearanceTab board={b} /> },
  { id: "sounds", label: "Sounds", render: (b) => <SoundsTab board={b} /> },
  { id: "notifications", label: "Notifications", render: (b) => <NotificationsTab board={b} /> },
  { id: "remote", label: "Remote", render: (b) => <RemoteTab board={b} /> },
  { id: "keyboard", label: "Keyboard", render: (b) => <KeyboardTab toast={b.actions.toast} /> },
  { id: "prompts", label: "Harness", render: (b) => <PromptsTab board={b} /> },
  { id: "columns", label: "Columns", render: (b) => <ColumnsTab board={b} /> },
  { id: "tags", label: "Tags", render: (b) => <TagsTab board={b} /> },
  { id: "models", label: "Models", render: (b) => <ModelsTab board={b} /> },
  { id: "planner", label: "Planner", render: (b) => <PlannerTab board={b} /> },
  { id: "rules", label: "Rules", render: (b) => <RulesTab board={b} /> },
  { id: "routines", label: "Routines", render: (b) => <RoutinesTab board={b} /> },
  { id: "integrations", label: "Integrations", render: (b) => <IntegrationsTab board={b} /> },
  { id: "import", label: "Import", render: (b) => <ImportTab board={b} /> },
  { id: "widgets", label: "Widgets", render: () => <WidgetsTab /> },
  { id: "diagnostics", label: "Diagnostics", render: (b) => <DiagnosticsTab toast={b.actions.toast} /> },
  { id: "feedback", label: "Feedback", render: (b) => <FeedbackTab toast={b.actions.toast} /> },
  { id: "history", label: "History", render: (b) => <HistoryTab board={b} /> },
  { id: "mcp", label: "MCP server", render: () => <McpPanel /> },
  { id: "updates", label: "Updates", render: (_b, ctx) => <UpdatesCard onWhatsNew={ctx.onWhatsNew} /> },
];

export function Settings({ board, onClose, tabs = SETTINGS_TABS, initialTab = "columns", onTab, onWhatsNew, onTutorial }: { board: Board; onClose: () => void; tabs?: SettingsTab[]; initialTab?: string; onTab?: (id: string) => void; onWhatsNew?: () => void; onTutorial?: (chapter?: string) => void }) {
  const [tab, setTab] = useState(initialTab);
  useEffect(() => onTab?.(tab), [tab, onTab]);
  const cur = tabs.find((t) => t.id === tab) ?? tabs[0];
  const nav = useRef<HTMLElement>(null);
  // The section list scrolls on its own in a short window; the selected section stays in view.
  useEffect(() => {
    nav.current?.querySelector<HTMLElement>('[aria-current="page"]')?.scrollIntoView?.({ block: "nearest" });
  }, [tab]);
  return (
    <Scrim onClose={onClose}>
      <div className="modal wide" role="dialog" aria-modal="true" aria-labelledby="st-t">
        <ModalHead id="st-t" title={`Settings${board.ws ? ` · ${board.ws.name}` : ""}${board.version ? ` · Hadron ${formatVersion(board.version)}` : ""}`} onClose={onClose} />
        <div className="settings">
          <nav ref={nav} className="snav" aria-label="Settings sections">
            {tabs.map((t, i) => (
              <button
                key={t.id}
                className={tab === t.id ? "on" : ""}
                aria-current={tab === t.id ? "page" : undefined}
                onClick={() => setTab(t.id)}
                onKeyDown={(e) => {
                  // ↑ and ↓ walk the sections, as in the macOS System Settings sidebar.
                  const d = e.key === "ArrowDown" ? 1 : e.key === "ArrowUp" ? -1 : 0;
                  if (!d) return;
                  e.preventDefault();
                  const next = tabs[(i + d + tabs.length) % tabs.length];
                  setTab(next.id);
                  (e.currentTarget.parentElement?.children[(i + d + tabs.length) % tabs.length] as HTMLElement | undefined)?.focus();
                }}
              >
                {t.label}
              </button>
            ))}
          </nav>
          <div className="sbody">{cur.render(board, { onWhatsNew, onTutorial })}</div>
        </div>
      </div>
    </Scrim>
  );
}

/** The one switch for widgets: whether the HTML the planner and sessions post may run scripts. */
function WidgetsTab() {
  const [on, setOn] = useState(false);
  const [err, setErr] = useState("");
  useEffect(() => {
    let alive = true;
    api.settings_get({ key: "widgets.scripts" }).then((s) => { if (alive) setOn(s["widgets.scripts"] === true); }).catch(() => undefined);
    return () => { alive = false; };
  }, []);
  const toggle = async (v: boolean) => {
    setErr("");
    try {
      await api.settings_update({ values: { "widgets.scripts": v } });
      setOn(v);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };
  return (
    <>
      <h4>Widgets</h4>
      <p className="sub">The planner and your sessions can post small HTML widgets in chats and pin them to the dashboard. They render in a sandboxed frame with no network, no cookies and no access to Hadron.</p>
      <div className="box">
        <div className="rrow">
          <button className={"switch" + (on ? " on" : "")} onClick={() => void toggle(!on)} aria-pressed={on} aria-label="Allow scripts in widgets" />
          <span style={{ flex: 1 }}><b style={{ fontWeight: 500 }}>Allow scripts in widgets</b><br /><span className="hint">Off by default. With it on, a widget can run its own JavaScript inside the frame, still with no network. Turn it on only if you trust what writes your widgets.</span></span>
        </div>
      </div>
      {err ? <p className="hint" role="alert">{err}</p> : null}
    </>
  );
}

function ColumnsTab({ board }: { board: Board }) {
  const { columns, cards, actions } = board;
  return (
    <>
      <h4>Columns</h4>
      <p className="sub">Names are yours. Rules move cards by column id and role, so renaming never breaks a rule.</p>
      <div className="scroll">
        <table className="table">
          <thead><tr><th>Name</th><th>Role</th><th>WIP</th><th>Cards</th><th></th></tr></thead>
          <tbody>
            {columns.map((c: Column, i: number) => (
              <tr key={c.id}>
                <td><input className="in" defaultValue={c.name} aria-label="Column name" id={`set-col-${c.id}`} onBlur={(e) => { const n = e.target.value.trim(); if (n && n !== c.name) void actions.renameColumn(c.id, n); }} /></td>
                <td>
                  <select className="in" value={c.role} aria-label="Role" onChange={(e) => void actions.updateColumn(c.id, { role: e.target.value as Column["role"] })}>
                    <option value="">No role</option>
                    {ROLES.map((r) => <option key={r[0]} value={r[0]}>{r[1]}</option>)}
                  </select>
                </td>
                <td><input className="in" type="number" min={0} style={{ width: 70 }} value={c.wip} aria-label="WIP limit" id={`set-wip-${c.id}`} onChange={(e) => void actions.updateColumn(c.id, { wip: Math.max(0, parseInt(e.target.value || "0", 10)) })} /></td>
                <td>{cards.filter((x) => x.column_id === c.id).length}</td>
                <td>
                  <div className="inline">
                    <button className="btn sm" onClick={() => void actions.moveColumn(c.id, -1)} disabled={i === 0} aria-label="Move up">↑</button>
                    <button className="btn sm" onClick={() => void actions.moveColumn(c.id, 1)} disabled={i === columns.length - 1} aria-label="Move down">↓</button>
                    <button className="btn sm danger" onClick={() => void actions.deleteColumn(c.id)} disabled={columns.length < 2}>Delete</button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div><button className="btn" onClick={() => void actions.addColumn()}><Icon name="plus" size={13} />Add column</button></div>
    </>
  );
}
