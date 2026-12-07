import { TalkButton, VoiceButton } from "./Voice";
import * as api from "../api";
import { useGlassOverlay } from "../state/useGlassOverlay";
import { plannerModelCompatible, type Board } from "../state/useBoard";
import { useSessionStatus } from "../state/useSessionStatus";
import { useChannel } from "../state/useChannel";
import { ChatThread } from "./Chat";
import { Composer } from "./Composer";
import { SessionTerminal } from "./SessionTerminal";
import { useEffect, useRef, useState } from "react";
import { onUIRequest, whenReady } from "../commands";
import { withChord } from "../keys";
import { AnchoredMenu, closeOnEscape } from "./ui";
import { AdoptPlanner } from "./AdoptPlanner";
import { Icon } from "./ui";
import { ModelOptions, useModels } from "./ModelsTab";
import { PanelResizer } from "./PanelResizer";
import type { PanelControls } from "../state/panelLayout";

interface Props {
  board: Board;
  view: "chat" | "terminal";
  setView: (v: "chat" | "terminal") => void;
  mobileOpen: boolean;
  closeMobile: () => void;
  /** the width, drag handle and folding the window allows; none while the panels are overlays */
  ctl?: PanelControls;
  zoom?: number;
}

/** The planner's panel: its chat or its terminal. */
export function PlannerPanel({ board, view, setView, mobileOpen, closeMobile, ctl, zoom }: Props) {
  const { ws, actions } = board;
  const wsId = ws?.id ?? "";
  const [menu, setMenu] = useState(false);
  const [adoptOpen, setAdoptOpen] = useState(false);
  const [switching, setSwitching] = useState(false);
  const { info: modelInfo, reload: reloadModels } = useModels(wsId, actions.toast);
  const status = useSessionStatus(() => (wsId ? api.planner_get({ workspace_id: wsId }) : Promise.resolve(null)), [wsId]);
  const panel = useRef<HTMLElement>(null);
  useGlassOverlay(panel, view === "chat", wsId);
  const menuBtn = useRef<HTMLButtonElement>(null);
  useEffect(
    () =>
      onUIRequest((r) => {
        if (r.do === "planner.adopt") setAdoptOpen(true);
        if (r.do === "planner.model") {
          setMenu(true);
          whenReady(() => document.getElementById("planner-model"), (el) => el.focus());
        }
      }),
    [],
  );
  if (!ws) return null;
  // none (never started) reads as idle: there is nothing to pulse about.
  const dot = status && status.liveness !== "none" ? status.liveness : "idle";
  const isFull = ws.ui.full === "planner";
  const profile = board.profiles.find((p) => p.name === status?.launch_profile);
  const command = status?.running ? status.session?.command : profile?.command;
  const codex = command?.split("/").pop() === "codex";
  const codexProfiles = board.profiles.filter((p) => p.command.split("/").pop() === "codex");
  const codexProfile = codexProfiles.find((p) => p.name === "codex") ?? codexProfiles[0];
  const selectedModel = plannerModelCompatible(codex, modelInfo?.planner_model ?? "") ? modelInfo?.planner_model ?? "" : "";
  const switchProvider = async (next: string) => {
    setSwitching(true);
    try {
      const result = await actions.run(() => api.planner_set_profile({ workspace_id: ws.id, launch_profile: next === "codex" ? codexProfile.name : "" }));
      if (result) setMenu(false);
    } finally {
      setSwitching(false);
    }
  };
  const auto = !!ctl?.slot.auto;
  const collapsed = (ws.ui.collapsed?.planner || auto) && !mobileOpen && !isFull;
  if (collapsed) {
    const expand = () => (ctl ? ctl.expand() : void actions.setCollapsed("planner", false));
    const tip = withChord(auto ? "Expand the planner (the window is too narrow for both chats, so the card panel folds instead)" : "Expand the planner", "panel.planner.toggle");
    return (
      <nav className={"rail" + (auto ? " auto" : "")} aria-label={auto ? "Planner, folded to fit the window" : "Planner, collapsed"}>
        <button className="ibtn" onClick={expand} aria-label="Expand the planner" title={tip}><Icon name="fwd" /></button>
        <button className="vl" onClick={expand} title={tip}><span className={`dot ${dot}`} />Planner</button>
      </nav>
    );
  }
  const sized = ctl && !isFull ? { width: ctl.slot.width } : undefined;
  return (
    <aside ref={panel} className={"ppanel" + (mobileOpen ? " open" : "") + (isFull ? " full" : "")} style={sized} aria-label="Planner" data-tour="planner" data-zone="planner" data-overlay={view === "chat" ? "" : undefined} tabIndex={-1}>
      <div className="phead ghead">
        <span className={`dot ${dot}${dot === "working" ? " pulse" : ""}`} title={`Planner ${dot}`} />
        <h2>Planner{isFull ? ` · ${ws.name}` : ""}</h2>
        <div className="seg" role="tablist" aria-label="Planner view">
          <button className={view === "chat" ? "on" : ""} aria-pressed={view === "chat"} title={withChord("Chat", "view.terminal")} onClick={() => setView("chat")}><Icon name="chat" size={13} />Chat</button>
          <button className={view === "terminal" ? "on" : ""} aria-pressed={view === "terminal"} title={withChord("Terminal", "view.terminal")} onClick={() => setView("terminal")}><Icon name="term" size={13} />Terminal</button>
        </div>
        <TalkButton workspaceId={ws.id} label="the planner" />
        <VoiceButton />
        <button className="ibtn hide-narrow" onClick={() => void actions.setFullscreen(isFull ? "" : "planner")} aria-label={isFull ? "Exit full screen" : "Full screen"} title={isFull ? "Exit full screen (Esc, or ⇧Esc in the terminal)" : withChord("Full screen", "view.full")}>
          <Icon name={isFull ? "shrink" : "expand"} />
        </button>
        {isFull ? null : <button className="ibtn hide-narrow" onClick={() => void actions.setCollapsed("planner", true)} aria-label="Collapse the planner" title={withChord("Collapse the planner", "panel.planner.toggle")}><Icon name="back" /></button>}
        <div style={{ position: "relative" }}>
          <button ref={menuBtn} className="ibtn" onClick={() => setMenu(!menu)} aria-label="Planner actions" aria-expanded={menu}><Icon name="dots" size={14} /></button>
          {menu ? (
            <AnchoredMenu anchor={menuBtn} label="Planner actions" onKeyDown={closeOnEscape(() => setMenu(false), menuBtn)}>
              <label>Planner provider
                <select className="in" aria-label="Planner provider" value={codex ? "codex" : "claude"} disabled={!status || switching} onChange={(e) => void switchProvider(e.target.value)}>
                  <option value="claude">Claude Code</option>
                  <option value="codex" disabled={!codexProfile}>Codex</option>
                </select>
              </label>
              <label>Planner model
                <select className="in" id="planner-model" aria-label="Planner model" value={selectedModel} onChange={(e) => void actions.run(() => api.planner_set_model({ workspace_id: ws.id, model: e.target.value })).then((out) => { if (out) { actions.toast(out.note); void reloadModels(); } })}>
                  <option value="">{codex ? "Codex default" : `Use default (${modelInfo?.default_model || "Claude's own"})`}</option>
                  <ModelOptions models={(modelInfo?.models ?? []).filter((m) => plannerModelCompatible(codex, m.id))} current={selectedModel} />
                </select>
              </label>
              <button className="btn sm" onClick={() => { setMenu(false); setAdoptOpen(true); }}>Adopt planner conversation</button>
            </AnchoredMenu>
          ) : null}
        </div>
        <button className="ibtn mclose" onClick={closeMobile} aria-label="Close the planner"><Icon name="close" /></button>
      </div>
      {view === "chat" ? (
        <ChatView board={board} running={status ? status.running : undefined} />
      ) : (
        <SessionTerminal
          label="planner"
          status={status}
          foot={`${status?.session?.command.split("/").pop() || "claude"} · planner · typing here skips the chat`}
          onStart={() => void actions.run(() => api.planner_start({ workspace_id: ws.id }))}
          onRestart={() => void actions.run(() => api.planner_restart({ workspace_id: ws.id }))}
          onShiftEscape={isFull ? () => void actions.setFullscreen("") : undefined}
        />
      )}
      {adoptOpen ? <AdoptPlanner board={board} onClose={() => setAdoptOpen(false)} /> : null}
      {sized && ctl ? <PanelResizer panel="planner" ctl={ctl} zoom={zoom} /> : null}
    </aside>
  );
}

/** The planner's conversation: your messages, its replies, and the reports it forwards. */
export function ChatView({ board, running }: { board: Board; running?: boolean }) {
  const { ws, actions } = board;
  const ch = useChannel(ws?.id ?? "", "planner", null, actions.toast);
  if (!ws) return null;
  return (
    <>
      <ChatThread
        className="chat"
        workspaceId={ws.id}
        onError={actions.toast}
        scope={`planner:${ws.id}`}
        messages={ch.messages}
        questions={ch.questions}
        onEarlier={ch.hasEarlier ? ch.showEarlier : undefined}
        onAnswer={ch.answer}
        empty={ch.loaded ? <div className="empty">The planner runs every session in {ws.name}. Ask it to start one.</div> : null}
      />
      <Composer
        id="planner-msg"
        label="Message the planner"
        placeholder="Goes to the planner, tagged [planner]."
        onSend={ch.send}
        onError={actions.toast}
        target={{ workspace_id: ws.id, planner: true }}
        cards={board.cards}
        columns={board.columns}
        onCommand={ch.command}
        running={running}
        onStart={() => actions.run(() => api.planner_start({ workspace_id: ws.id }))}
        sessionName="The planner"
        suggestions={ch.loaded && ch.messages.length === 0 ? ["What needs me right now?", "Start a session for a new card"] : undefined}
      />
    </>
  );
}
