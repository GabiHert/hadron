import { useEffect, useRef, useState } from "react";
import { TalkButton } from "./Voice";
import { useGlassOverlay } from "../state/useGlassOverlay";
import { onUIRequest, whenReady } from "../commands";
import { withChord } from "../keys";
import * as api from "../api";
import type { Board } from "../state/useBoard";
import { useSessionStatus } from "../state/useSessionStatus";
import { useChannel } from "../state/useChannel";
import { ChatThread } from "./Chat";
import { Composer } from "./Composer";
import { SessionTerminal } from "./SessionTerminal";
import { LinksTab, useLinks } from "./LinksTab";
import { AnchoredMenu, Icon, closeOnEscape } from "./ui";
import { AutoText } from "./PromptsTab";
import { ModelOptions, useModels } from "./ModelsTab";
import { isClaudeModel, effectiveModel } from "../state/useBoard";
import { cardFolder, tildePath } from "../lib";
import { CardTags } from "./TagColors";
import { WatchInGroup } from "./CardGroup";
import { PanelResizer } from "./PanelResizer";
import type { PanelControls } from "../state/panelLayout";
import { useCardMemory } from "../state/useMemory";
import { CardMem, CardMemoryBox, PrioritySeg } from "./Memory";

export type CardTab = "conv" | "links" | "ctx";

interface Props {
  board: Board;
  view: "chat" | "terminal";
  setView: (v: "chat" | "terminal") => void;
  tab: CardTab;
  setTab: (t: CardTab) => void;
  mobileOpen: boolean;
  closeMobile: () => void;
  /** the width, drag handle and folding the window allows; none while the panels are overlays */
  ctl?: PanelControls;
  zoom?: number;
}

const PRIORITY_HINT: Record<string, string> = {
  high: "Never sleeps on its own",
  normal: "Sleeps when idle",
  low: "Sleeps first to save memory",
};

const LIVE: Record<string, [string, string]> ={ working: ["ok", "working"], idle: ["", "idle"], waiting: ["warn", "waiting"], ended: ["", "ended"], asleep: ["", "asleep"] };

export function CardPanel({ board, view, setView, tab, setTab, mobileOpen, closeMobile, ctl, zoom }: Props) {
  const { ws, selected: c, columns, actions } = board;
  const [menu, setMenu] = useState(false);
  const [nick, setNick] = useState("");
  const [assignee, setAssignee] = useState("");
  const [cwd, setCwd] = useState("");
  const cardId = c?.id ?? "";
  const mem = useCardMemory(cardId);
  const status = useSessionStatus(() => (cardId ? api.session_status({ card: cardId }) : Promise.resolve(null)), [cardId]);
  const { info: modelInfo } = useModels(ws?.id ?? "", actions.toast);
  const { links, reload: reloadLinks } = useLinks(cardId, actions.toast);
  const menuBtn = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLElement>(null);
  useGlassOverlay(panel, view === "chat" && tab === "conv", cardId);
  // e (edit) and m (model) on the board open the card's menu or its model picker.
  useEffect(
    () =>
      onUIRequest((r) => {
        if (r.do === "card.edit") {
          setMenu(true);
          whenReady(() => document.getElementById("card-nick"), (el) => (el as HTMLInputElement).focus());
        }
        if (r.do === "card.model") whenReady(() => document.getElementById("card-model"), (el) => el.focus());
        // A card opened from a dashboard group: show its conversation and put the focus in the composer.
        if (r.do === "card.chat") {
          setView("chat");
          setTab("conv");
          whenReady(() => document.querySelector<HTMLElement>('[data-zone="card"] [id^="card-msg-"]'), (el) => el.focus());
        }
      }),
    [setView, setTab],
  );
  useEffect(() => {
    setMenu(false);
    setNick(c?.nick ?? "");
    setAssignee(c?.assignee ?? "");
    setCwd(c?.cwd ?? "");
  }, [c?.id, c?.nick, c?.assignee, c?.cwd]);
  if (!ws) return null;
  const isFull = ws.ui.full === "card";
  const auto = !!ctl?.slot.auto;
  if ((ws.ui.collapsed?.card || auto) && !mobileOpen && !isFull) {
    const expand = () => (ctl ? ctl.expand() : void actions.setCollapsed("card", false));
    const tip = withChord(auto ? "Expand the card panel (the window is too narrow for both chats, so the planner folds instead)" : "Expand the card panel", "panel.card.toggle");
    return (
      <nav className={"rail r" + (auto ? " auto" : "")} aria-label={auto ? "Card panel, folded to fit the window" : "Card panel, collapsed"}>
        <button className="ibtn" onClick={expand} aria-label="Expand the card panel" title={tip}><Icon name="back" /></button>
        <button className="vl" onClick={expand} title={tip}>{c ? <span className={`dot ${c.liveness}`} /> : null}{c ? c.nick : "Card"}</button>
      </nav>
    );
  }
  const sized = ctl && !isFull ? { width: ctl.slot.width } : undefined;
  const handle = sized && ctl ? <PanelResizer panel="card" ctl={ctl} zoom={zoom} /> : null;
  if (!c)
    return (
      <aside className={"cpanel" + (mobileOpen ? " open" : "")} style={sized} data-zone="card" tabIndex={-1} aria-label="Card panel">
        <div className="empty" style={{ margin: "auto" }}><p style={{ margin: 0 }}>Pick a card to open its chat and terminal.</p><p className="hint">On the board: arrows or h j k l, then ↩.</p></div>
        {handle}
      </aside>
    );
  const col = columns.find((x) => x.id === c.column_id);
  const openQ = board.openQuestions.find((q) => q.card_id === c.id);
  const live = LIVE[c.liveness] ?? ["", c.liveness];
  const inherited = effectiveModel({ ...c, model: "" }, board.profiles, ws);
  const profile = board.profiles.find((p) => p.id === c.launch_profile || p.name === c.launch_profile);
  const codex = (status?.session?.command ?? profile?.command)?.split("/").pop() === "codex";
  const provider = codex ? "Codex" : "Claude";
  const cli = codex ? "codex" : "claude";
  const model = codex && isClaudeModel(c.model) ? "" : c.model;
  const threadId = codex ? status?.session?.codex_thread_id : status?.session?.claude_session_id;
  const canResume = !!threadId && !status?.running;
  const resumeTitle = threadId ? `${codex ? "codex resume" : "claude --resume"} ${threadId.slice(0, 8)}` : undefined;
  const folder = cardFolder(c.cwd, ws.root);
  return (
    <aside ref={panel} className={"cpanel" + (mobileOpen ? " open" : "") + (isFull ? " full" : "")} style={sized} aria-label={`Card ${c.nick}`} data-zone="card" data-card={c.id} data-overlay={view === "chat" && tab === "conv" ? "" : undefined} tabIndex={-1}>
      <div className="cph ghead">
        <div className="l1">
          <button className="ibtn mclose" onClick={closeMobile} aria-label="Back to the board"><Icon name="back" /></button>
          {isFull ? null : <button className="ibtn hide-narrow" style={{ width: 26, height: 26 }} onClick={() => void actions.setCollapsed("card", true)} aria-label="Collapse the card panel" title={withChord("Collapse the card panel", "panel.card.toggle")}><Icon name="fwd" size={14} /></button>}
          <button className="ibtn hide-narrow" style={{ width: 26, height: 26 }} onClick={() => void actions.setFullscreen(isFull ? "" : "card")} aria-label={isFull ? "Exit full screen" : "Full screen"} title={isFull ? "Exit full screen (Esc, or ⇧Esc in the terminal)" : withChord("Full screen", "view.full")}>
            <Icon name={isFull ? "shrink" : "expand"} size={14} />
          </button>
          {c.key ? <span className="mono" style={{ fontSize: 12, color: "var(--fg3)" }}>{c.key}</span> : null}
          <span className="pill">{col?.name ?? ""}</span>
          <span className={"pill " + live[0]}><span className={`dot ${c.liveness}`} />{live[1]}</span>
          {canResume && view === "chat" ? (
            <button className="btn sm" aria-label={`Resume the ${provider} conversation`} title={resumeTitle} onClick={() => void actions.run(() => api.session_start({ card: c.id }))}>Resume</button>
          ) : null}
          <div className="spacer" />
          <TalkButton workspaceId={c.workspace_id} cardId={c.id} label={c.nick} />
          <div style={{ position: "relative" }}>
            <button ref={menuBtn} className="ibtn" style={{ width: 26, height: 26 }} onClick={() => setMenu(!menu)} aria-label="Card actions" aria-expanded={menu} title={withChord("Card actions", "card.edit")}><Icon name="dots" size={14} /></button>
            {menu ? (
              <AnchoredMenu anchor={menuBtn} label="Card actions" onKeyDown={closeOnEscape(() => setMenu(false), menuBtn)}>
                <label>Nickname<input className="in" value={nick} onChange={(e) => setNick(e.target.value)} id="card-nick" /></label>
                <label>Assignee<input className="in" value={assignee} onChange={(e) => setAssignee(e.target.value)} id="card-assignee" /></label>
                <label>Folder<input className="in mono" value={cwd} placeholder={ws.root} onChange={(e) => setCwd(e.target.value)} id="card-cwd" aria-label="Card folder" /></label>
                <button
                  className="btn sm pri"
                  onClick={() => {
                    const patch: { nick?: string; assignee?: string; cwd?: string } = {};
                    if (nick.trim() && nick.trim() !== c.nick) patch.nick = nick.trim();
                    if (assignee.trim() && assignee.trim() !== c.assignee) patch.assignee = assignee.trim();
                    if (cwd.trim() !== (c.cwd ?? "")) patch.cwd = cwd.trim();
                    if (Object.keys(patch).length) void actions.updateCard(c.id, patch).then((out) => out?.note && actions.toast(out.note));
                    setMenu(false);
                  }}
                >Save</button>
                <WatchInGroup board={board} card={c} />
                <button className="btn sm" title={withChord("Archive card", "card.archive")} onClick={() => { void actions.archiveCard(c.id); setMenu(false); }}>Archive card</button>
                <button className="btn sm danger" onClick={() => { if (window.confirm(`Delete ${c.nick}? Its sessions, questions and links go with it. This cannot be undone.`)) void actions.deleteCard(c.id); setMenu(false); }}>Delete card</button>
              </AnchoredMenu>
            ) : null}
          </div>
          <div className="seg" role="tablist" aria-label="Card view" data-tour="card-view">
            <button className={view === "chat" ? "on" : ""} aria-pressed={view === "chat"} title={withChord("Chat", "view.terminal")} onClick={() => setView("chat")}><Icon name="chat" size={13} />Chat</button>
            <button className={view === "terminal" ? "on" : ""} aria-pressed={view === "terminal"} title={withChord("Terminal", "view.terminal")} onClick={() => setView("terminal")}><Icon name="term" size={13} />Terminal</button>
          </div>
        </div>
        <h2>{c.nick}</h2>
        {codex ? <span className="hint">Codex</span> : null}
        {folder ? <div className="mono hint" aria-label="Card folder path" title={folder} style={{ fontSize: 11.5, marginBottom: 4, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{tildePath(folder)}</div> : null}
        <CardTags board={board} cardId={c.id} />
        <div className="inline" style={{ marginBottom: 6 }}>
          <select className="in" id="card-model" style={{ width: "auto" }} aria-label="Model" title={withChord("Model", "card.model")} value={model} onChange={(e) => void actions.run(() => api.card_set_model({ card: c.id, model: e.target.value })).then((out) => out && actions.toast(out.note))}>
            <option value="">{`Use default (${inherited ? inherited.id : `${provider}'s own`})`}</option>
            <ModelOptions models={(modelInfo?.models ?? []).filter((m) => !codex || !isClaudeModel(m.id))} current={model} />
          </select>
          <span className="hint">{model ? "Set on this card" : inherited ? `From the ${inherited.source}` : `From ${provider}'s own default`}</span>
        </div>
        <div className="inline" style={{ marginBottom: 6 }}>
          <PrioritySeg cardId={c.id} nick={c.nick} priority={c.priority} run={actions.run} />
          <span className="hint">{PRIORITY_HINT[c.priority ?? "normal"] ?? PRIORITY_HINT.normal}</span>
          <span className="spacer" />
          <CardMem mem={mem} />
        </div>
        {view === "chat" ? (
          <div className="tabs" role="tablist">
            <button className={"tab" + (tab === "conv" ? " on" : "")} role="tab" aria-selected={tab === "conv"} title={withChord("Conversation", "panel.tab.1")} onClick={() => setTab("conv")}>
              Conversation{openQ ? <> <span className={"pill " + (openQ.kind === "approval" ? "bad" : "warn")} style={{ fontSize: 10.5 }}>{`Q-${String(openQ.seq).padStart(2, "0")}`}</span></> : null}
            </button>
            <button className={"tab" + (tab === "links" ? " on" : "")} role="tab" aria-selected={tab === "links"} title={withChord("Links", "panel.tab.2")} onClick={() => setTab("links")}>{`Links · ${links.length}`}</button>
            <button className={"tab" + (tab === "ctx" ? " on" : "")} role="tab" aria-selected={tab === "ctx"} title={withChord("Context", "panel.tab.3")} onClick={() => setTab("ctx")}>Context</button>
          </div>
        ) : (
          <div style={{ height: 8 }} />
        )}
      </div>
      {view === "terminal" ? (
        <SessionTerminal
          label={c.nick}
          status={status}
          foot={`${cli} · ${c.nick} · ${folder || ws.root}`}
          banner={
            <div className="tbanner">
              <span style={{ flex: 1 }}>Direct to the session. The planner sees this only through the next report.</span>
              <button className="btn sm" onClick={() => setView("chat")}>Back to chat</button>
            </div>
          }
          onStart={() => void actions.run(() => api.session_start({ card: c.id }))}
          startLabel={canResume ? "Resume" : undefined}
          startTitle={canResume ? resumeTitle : undefined}
          onRestart={() => void actions.run(() => api.session_restart({ card: c.id }))}
          onWake={() => void actions.run(() => api.session_wake({ card: c.id }))}
          onShiftEscape={isFull ? () => void actions.setFullscreen("") : undefined}
        />
      ) : tab === "conv" ? (
        <CardConversation board={board} running={status ? status.running || !!status.asleep : undefined} onStart={() => actions.run(() => api.session_start({ card: c.id }))} />
      ) : tab === "links" ? (
        <LinksTab board={board} links={links} reload={reloadLinks} />
      ) : (
        <div className="cbody">
          <div className="box">
            <div className="fg">
              <label>Session</label><span className="mono" style={{ fontSize: 12 }}>{status?.session ? `${status.session.command} · ${status.running ? c.liveness : status.asleep ? "asleep" : "ended"}` : "not started"} · {ws.root}</span>
              <label>Assignee</label><span>{c.assignee}</span>
              <label>Column</label><span>{col ? `${col.name} (${col.role || "no role"})` : ""}</span>
              <label>Work items</label><span>none yet</span>
              <label>Answered</label><span>none</span>
            </div>
          </div>
          <CardMemoryBox card={c} board={board} />
          <p className="hint">Context comes from the workspace's adapter. A generic workspace shows what the session reported.</p>
          <CardPromptEditor key={c.id} board={board} />
        </div>
      )}
      {handle}
    </aside>
  );
}

/** A card's conversation: what you said, what the planner relayed, the session's reports and its questions. */
function CardConversation({ board, running, onStart }: { board: Board; running?: boolean; onStart: () => Promise<unknown> }) {
  const { ws, selected: c, actions } = board;
  const ch = useChannel(ws?.id ?? "", c ? `card:${c.id}` : "", c?.id ?? null, actions.toast);
  if (!ws || !c) return null;
  const tag = `[${c.key ? c.key + " " : ""}${c.nick}]`;
  return (
    <>
      <ChatThread
        className="cbody"
        workspaceId={ws.id}
        onError={actions.toast}
        scope={`card:${c.id}`}
        messages={ch.messages}
        questions={ch.questions}
        onEarlier={ch.hasEarlier ? ch.showEarlier : undefined}
        onAnswer={ch.answer}
        empty={ch.loaded ? <div className="empty">Nothing yet. Reports and questions from {c.nick} appear here, and what you write goes to the planner.</div> : null}
      />
      <Composer
        id={`card-msg-${c.id}`}
        label="Message about this card"
        placeholder={`Via the planner, tagged ${tag}`}
        onSend={ch.send}
        onError={actions.toast}
        target={{ workspace_id: ws.id, card: c.id }}
        cards={board.cards.filter((x) => x.id !== c.id)}
        columns={board.columns}
        mentionPlanner
        onCommand={ch.command}
        running={running}
        onStart={onStart}
        sessionName={`${c.nick}'s session`}
      />
    </>
  );
}

/** The card layer of the session prompt: edit it and preview the composed text. */
function CardPromptEditor({ board }: { board: Board }) {
  const { ws, selected: c, actions } = board;
  const [draft, setDraft] = useState(c?.prompt ?? "");
  const [composed, setComposed] = useState("");
  const [open, setOpen] = useState(false);
  const saved = c?.prompt ?? "";
  useEffect(() => setDraft(saved), [saved]);
  useEffect(() => {
    if (!open || !c || !ws) return;
    api
      .prompt_layers_get({ workspace_id: ws.id, kind: "session", card: c.id })
      .then((r) => setComposed(r.text))
      .catch((e) => setComposed(e instanceof Error ? e.message : String(e)));
  }, [open, c?.id, ws?.id, saved]); // eslint-disable-line react-hooks/exhaustive-deps
  if (!c) return null;
  return (
    <>
      <label className="field">
        <span>Card prompt</span>
        <AutoText value={draft} onChange={setDraft} label="Card prompt" max={260} />
      </label>
      <div className="inline">
        <button className="btn pri" disabled={draft === saved} onClick={() => void actions.run(() => api.card_update({ card_id: c.id, prompt: draft })).then((out) => out && actions.toast("Card prompt saved."))}>
          Save
        </button>
        <span className="hint">Applies when this card's session next starts.</span>
      </div>
      <details onToggle={(e) => setOpen((e.currentTarget as HTMLDetailsElement).open)}>
        <summary>Show composed prompt</summary>
        <div className="code" style={{ whiteSpace: "pre-wrap" }} aria-label="Composed prompt">{composed}</div>
      </details>
    </>
  );
}
