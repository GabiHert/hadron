import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import * as api from "../api";
import type { Workspace, WorkspaceDeleteOut } from "../api";
import type { Board } from "../state/useBoard";
import { ModalHead, Scrim } from "./Modals";

const plural = (n: number, one: string, many = one + "s") => `${n} ${n === 1 ? one : many}`;

/** The sentence that says what goes with a workspace when it is deleted. */
export function deleteSummary(c: Pick<WorkspaceDeleteOut, "cards" | "sessions" | "running_sessions" | "messages" | "questions">): string {
  const parts = [plural(c.cards, "card"), plural(c.sessions, "session"), plural(c.messages, "chat message"), plural(c.questions, "question")];
  return `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
}

/**
 * Archive or delete a workspace. Archive is the safe choice and has the focus; delete says what
 * goes with the workspace, stops its running sessions and cannot be undone. Files are never touched.
 */
export function DeleteWorkspace({ board, ws, onClose }: { board: Board; ws: Workspace; onClose: () => void }) {
  const [info, setInfo] = useState<WorkspaceDeleteOut | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const safe = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    let live = true;
    api.workspace_delete({ workspace_id: ws.id, dry_run: true }).then(
      (out) => live && setInfo(out),
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [ws.id]);
  useEffect(() => {
    if (info) safe.current?.focus();
  }, [info]);
  const act = async (what: "archive" | "delete") => {
    setBusy(true);
    const out = what === "archive" ? await board.actions.archiveWorkspace(ws.id) : await board.actions.deleteWorkspace(ws.id);
    setBusy(false);
    if (out) onClose();
  };
  return (
    <Scrim onClose={onClose}>
      <div className="modal confirm" role="alertdialog" aria-modal="true" aria-labelledby="wd-t" aria-describedby="wd-d">
        <ModalHead id="wd-t" title={`Delete ${ws.name}?`} onClose={onClose} />
        <div className="mb" id="wd-d">
          {error ? <p style={{ margin: 0 }} role="alert">{error}</p> : null}
          {!error && !info ? <p style={{ margin: 0 }}>Counting what is in it…</p> : null}
          {info ? (
            <>
              <p style={{ margin: "0 0 8px" }}>
                Deleting removes its {deleteSummary(info)}, with its columns, rules and dashboard. This cannot be undone.
              </p>
              {info.running_sessions ? <p style={{ margin: "0 0 8px" }}>{plural(info.running_sessions, "running session")} will be stopped first.</p> : null}
              <p style={{ margin: "0 0 8px" }}>
                Files in its root folder <span className="mono">{ws.root}</span> and worktrees on disk are not touched.
              </p>
              <p style={{ margin: 0 }}>Archive it instead to hide it and stop its sessions while keeping everything.</p>
            </>
          ) : null}
        </div>
        <div className="mf">
          <button className="btn" onClick={onClose}>Cancel</button>
          {info ? (
            <>
              <button ref={safe} className="btn pri" disabled={busy} onClick={() => void act("archive")}>Archive instead</button>
              <button className="btn danger" disabled={busy} onClick={() => void act("delete")}>Delete workspace</button>
            </>
          ) : null}
        </div>
      </div>
    </Scrim>
  );
}

/** A workspace's name, edited in place in its tab. Enter or leaving the field saves; Esc cancels. */
export function RenameField({ ws, onDone, onSave }: { ws: Workspace; onDone: () => void; onSave: (name: string) => void }) {
  const [name, setName] = useState(ws.name);
  const done = useRef(false);
  const input = useRef<HTMLInputElement>(null);
  // Focus without letting the browser scroll the window or the header to it: the tab strip keeps
  // its place, and only scrolls itself when the field is out of its view.
  useLayoutEffect(() => {
    const el = input.current;
    if (!el) return;
    el.focus({ preventScroll: true });
    el.select();
    revealInStrip(el);
  }, []);
  const finish = (save: boolean) => {
    if (done.current) return;
    done.current = true;
    const v = name.trim();
    if (save && v && v !== ws.name) onSave(v);
    onDone();
  };
  return (
    <input
      className="in wsname"
      ref={input}
      aria-label={`Rename ${ws.name}`}
      maxLength={60}
      size={Math.max(4, name.length)}
      value={name}
      onChange={(e) => setName(e.target.value)}
      onBlur={() => finish(true)}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          finish(e.key === "Enter");
        }
      }}
    />
  );
}

export interface TabMenuAt {
  id: string;
  /** Where the pointer was; used only when the tab cannot be found. */
  x: number;
  y: number;
}

/** Scrolls the tab strip, and only it, so el is in its view. */
export function revealInStrip(el: HTMLElement) {
  const bar = el.closest<HTMLElement>(".wsbar");
  if (!bar) return;
  const b = bar.getBoundingClientRect();
  const r = el.getBoundingClientRect();
  if (r.right > b.right) bar.scrollLeft += r.right - b.right + 4;
  else if (r.left < b.left) bar.scrollLeft -= b.left - r.left + 4;
}

/**
 * Where the tab menu goes, in the window's own coordinates: under its tab and left-aligned with it,
 * kept inside the window with an 8px margin, and above the tab when there is no room below. The
 * window may be zoomed (zoom on .win), so client pixels are divided by z.
 */
export function tabMenuPlace(tab: DOMRect, z: number, view: { width: number; height: number }, menu: { width: number; height: number }): { left: number; top: number } {
  const k = z > 0 ? z : 1;
  const vw = view.width / k;
  const vh = view.height / k;
  const left = Math.max(8, Math.min(tab.left / k, vw - menu.width - 8));
  let top = tab.bottom / k + 4;
  if (top + menu.height > vh - 8) top = Math.max(8, tab.top / k - menu.height - 4);
  return { left, top };
}

/** The right-click menu of a workspace tab: rename, move, archive or delete, and restore an archived one. */
export function TabMenu({ board, at, onRename, onDelete, onClose }: { board: Board; at: TabMenuAt; onRename: () => void; onDelete: () => void; onClose: (refocus: boolean) => void }) {
  const root = useRef<HTMLDivElement>(null);
  const [archived, setArchived] = useState<Workspace[]>([]);
  const ws = board.visible.find((w) => w.id === at.id);
  const i = board.visible.findIndex((w) => w.id === at.id);
  useEffect(() => {
    let live = true;
    api.workspace_list({ include_archived: true }).then((all) => live && setArchived(all.filter((w) => w.archived)), () => undefined);
    return () => {
      live = false;
    };
  }, []);
  const [place, setPlace] = useState<{ left: number; top: number } | null>(null);
  // The menu lives outside the top bar, in the window (.win, which carries the zoom): inside the bar,
  // its glass (backdrop-filter) and clipping trapped the menu, which showed as a cut-off box over
  // the panel below. It is anchored to the tab, not the pointer, and kept inside the window.
  const tabEl = () => Array.from(document.querySelectorAll<HTMLElement>(".top [data-ws-id]")).find((t) => t.dataset.wsId === at.id) ?? null;
  const host = tabEl()?.closest<HTMLElement>(".win") ?? document.body;
  useLayoutEffect(() => {
    const el = root.current;
    const tab = tabEl();
    if (!el || !tab) return;
    const z = host.offsetWidth > 0 ? host.getBoundingClientRect().width / host.offsetWidth : 1;
    setPlace(tabMenuPlace(tab.getBoundingClientRect(), z || 1, { width: window.innerWidth, height: window.innerHeight }, { width: el.offsetWidth, height: el.offsetHeight }));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [at.id, archived.length]);
  useEffect(() => {
    root.current?.querySelector<HTMLButtonElement>('[role="menuitem"]:not([disabled])')?.focus({ preventScroll: true });
    const away = (e: MouseEvent) => {
      if (!root.current?.contains(e.target as Node)) onClose(false);
    };
    // Esc closes it even when the focus has left the menu; a resize would leave it off its tab.
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      onClose(true);
    };
    const resize = () => onClose(false);
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", esc, true);
    window.addEventListener("resize", resize);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", esc, true);
      window.removeEventListener("resize", resize);
    };
  }, [onClose]);
  if (!ws) return null;
  const item = (label: string, run: () => void, disabled = false) => (
    <button key={label} type="button" role="menuitem" disabled={disabled} onClick={() => { onClose(false); run(); }}>
      {label}
    </button>
  );
  return createPortal(
    <div
      ref={root}
      className="wmenu-list wstabmenu"
      role="menu"
      aria-label={`Actions for ${ws.name}`}
      // Hidden for the one frame before it is measured and placed, so it never flashes elsewhere.
      style={{ position: "fixed", left: place?.left ?? 0, top: place?.top ?? 0, right: "auto", visibility: place ? "visible" : "hidden" }}
      onContextMenu={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
        e.preventDefault();
        e.stopPropagation();
        const items = Array.from(root.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not([disabled])') ?? []);
        const k = items.indexOf(document.activeElement as HTMLButtonElement);
        items[(k + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
      }}
    >
      {item("Rename", onRename)}
      {item("Move left", () => void board.actions.moveWorkspace(ws.id, i - 1), i <= 0)}
      {item("Move right", () => void board.actions.moveWorkspace(ws.id, i + 1), i >= board.visible.length - 1)}
      {item("Archive or delete…", onDelete, board.visible.length < 2)}
      {archived.length ? (
        // Restoring is about the archived workspaces, not this tab: its own labelled section.
        <div role="group" aria-label="Archived workspaces" className="wmenu-group">
          <div className="wmenu-label" aria-hidden="true">Archived workspaces</div>
          {archived.map((w) => item(`Restore ${w.name}`, () => void board.actions.run(() => api.workspace_archive({ workspace_id: w.id, archived: false }))))}
        </div>
      ) : null}
    </div>,
    host,
  );
}
