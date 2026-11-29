import { useEffect, useRef, useState } from "react";
import { onUIRequest } from "../commands";
import * as api from "../api";
import type { Card, MemCard, MemGroup, MemLeftover, MemoryStatus, Priority } from "../api";
import type { Board } from "../state/useBoard";
import { HEAVY_CARD, fmtBytes, refreshMemory, useMemory } from "../state/useMemory";
import { AnchoredMenu, closeOnEscape } from "./ui";

export const PRIORITIES: { id: Priority; label: string; tip: string }[] = [
  { id: "high", label: "High", tip: "High: never sleeps on its own to save memory" },
  { id: "normal", label: "Normal", tip: "Normal: sleeps after the usual idle time" },
  { id: "low", label: "Low", tip: "Low: sleeps after 10 idle minutes, and first when the Mac is short of memory" },
];

const prio = (p?: string): Priority => (p === "high" || p === "low" ? p : "normal");

/** The card's priority as three buttons. */
export function PrioritySeg({ cardId, nick, priority, run }: { cardId: string; nick: string; priority?: string; run: Board["actions"]["run"] }) {
  const cur = prio(priority);
  return (
    <div className="seg prio-seg" role="radiogroup" aria-label={`Priority of ${nick}`}>
      {PRIORITIES.map((p) => (
        <button
          key={p.id}
          role="radio"
          aria-checked={cur === p.id}
          className={cur === p.id ? "on" : ""}
          title={p.tip}
          onClick={() => {
            if (cur !== p.id) void run(() => api.card_update({ card_id: cardId, priority: p.id })).then(() => refreshMemory());
          }}
        >
          {p.label}
        </button>
      ))}
    </div>
  );
}

/** The small up or down mark a high or low card shows on its face. */
export function PriorityMark({ priority }: { priority?: string }) {
  const p = prio(priority);
  if (p === "normal") return null;
  const tip = PRIORITIES.find((x) => x.id === p)!.tip;
  return <span className={"prio-mark " + p} title={tip} aria-label={`${p} priority`}>{p === "high" ? "↑" : "↓"}</span>;
}

/** A card face's memory: its session and everything under it, plus what it left running. */
export function CardMem({ mem }: { mem?: MemCard }) {
  if (!mem || mem.footprint <= 0) return null;
  const parts = [`${fmtBytes(mem.footprint)}: ${mem.session ? `${mem.session.count} process${mem.session.count === 1 ? "" : "es"} in its session` : "no session running"}`];
  if (mem.left) parts.push(`${fmtBytes(mem.left)} left running outside it`);
  return (
    <span className={"cmem" + (mem.footprint >= HEAVY_CARD ? " heavy" : "")} title={`Memory ${parts.join(", ")}`} aria-label={`Memory ${fmtBytes(mem.footprint)}`}>
      {fmtBytes(mem.footprint)}
    </span>
  );
}

const PRESSURE: Record<string, string> = { warning: "warn", critical: "bad" };

/** The header's memory meter: what Hadron and its sessions use. It opens the Memory popover. */
export function MemoryButton({ board }: { board: Board }) {
  const m = useMemory();
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  // "Show memory" in the command palette opens it.
  useEffect(() => onUIRequest((r) => {
    if (r.do === "memory.open") {
      setOpen(true);
      void refreshMemory();
    }
  }), []);
  // A click outside the popover closes it.
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      const t = e.target as Node | null;
      if (!t || btn.current?.contains(t) || (t instanceof Element && t.closest('[aria-label="Memory"][role="dialog"]'))) return;
      setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);
  if (!m) return null;
  const tone = PRESSURE[m.system.pressure] ?? "";
  const label = `Memory: Hadron and its sessions use ${fmtBytes(m.totals.board)}${m.system.pressure === "warning" || m.system.pressure === "critical" ? `, and the Mac is short of memory (${m.system.pressure})` : ""}`;
  return (
    <>
      <button ref={btn} className={"membtn" + (tone ? " " + tone : "")} onClick={() => setOpen(!open)} aria-label={label} aria-expanded={open} title={label}>
        <span className="membar" aria-hidden="true"><i style={{ width: `${pct(m.totals.board, m.system.total)}%` }} /></span>
        {fmtBytes(m.totals.board)}
      </button>
      {open ? (
        <AnchoredMenu anchor={btn} width={360} label="Memory" onKeyDown={closeOnEscape(() => setOpen(false), btn)}>
          <MemoryView m={m} board={board} />
        </AnchoredMenu>
      ) : null}
    </>
  );
}

const pct = (part: number, whole: number) => (whole > 0 ? Math.max(0, Math.min(100, (part / whole) * 100)) : 0);

/** Where the Mac's memory goes: one bar, then Hadron itself, the cards, other sessions, what was left running and other apps. */
export function MemoryView({ m, board }: { m: MemoryStatus; board: Board }) {
  const total = m.system.total;
  const sessionsOnly = m.totals.cards + m.totals.sessions - m.totals.left;
  const segs = [
    { cls: "hadron", label: "Hadron", v: m.totals.hadron },
    { cls: "cards", label: "Sessions", v: sessionsOnly },
    { cls: "left", label: "Left running", v: m.totals.left },
    { cls: "other", label: "Other apps", v: m.totals.others },
    { cls: "free", label: "Available", v: m.system.available },
  ].filter((s) => s.v > 0);
  return (
    <div className="memview">
      <div className="memhead">
        <b>Memory</b>
        <span className={"pill " + (PRESSURE[m.system.pressure] ?? "")}>{m.system.pressure === "unknown" ? "pressure unknown" : `pressure ${m.system.pressure}`}</span>
        <span className="spacer" />
        <span className="hint">{fmtBytes(total)} RAM{m.system.swap_used ? ` · ${fmtBytes(m.system.swap_used)} swap` : ""}</span>
      </div>
      <div className="memstack" role="img" aria-label={segs.map((s) => `${s.label} ${fmtBytes(s.v)}`).join(", ")}>
        {segs.map((s) => <i key={s.cls} className={s.cls} style={{ width: `${pct(s.v, total)}%` }} title={`${s.label}: ${fmtBytes(s.v)}`} />)}
      </div>
      <div className="memlegend">
        {segs.map((s) => <span key={s.cls}><i className={s.cls} />{s.label} {fmtBytes(s.v)}</span>)}
      </div>
      <p className="hint" style={{ margin: 0 }}>macOS counts every session's processes under Hadron. Here they are apart.</p>

      <section aria-label="Hadron itself">
        <h4>Hadron itself <span className="num">{fmtBytes(m.hadron.footprint)}</span></h4>
        <Procs group={m.hadron} />
      </section>

      {m.cards.length ? (
        <section aria-label="Cards">
          <h4>Cards <span className="num">{fmtBytes(m.totals.cards)}</span></h4>
          {m.cards.map((c) => <CardRow key={c.card_id} c={c} board={board} />)}
        </section>
      ) : null}

      {m.sessions.length ? (
        <section aria-label="Planners and free sessions">
          <h4>Planners and free sessions</h4>
          {m.sessions.map((g) => (
            <div className="memrow" key={g.session_id}>
              <span className="nm">{g.kind === "planner" ? `Planner${wsName(board, g.workspace_id)}` : g.name}</span>
              <span className="num">{fmtBytes(g.footprint)}</span>
            </div>
          ))}
        </section>
      ) : null}

      {m.left.length ? (
        <section aria-label="Left running">
          <h4>Left running <span className="num">{fmtBytes(m.totals.left)}</span></h4>
          <p className="hint" style={{ margin: "0 0 4px" }}>Started by a session, now running outside it. Hadron never stops these on its own.</p>
          {m.left.map((l) => <LeftRow key={`${l.pid}-${l.start}`} l={l} board={board} />)}
        </section>
      ) : null}

      {m.others.length ? (
        <section aria-label="Other apps">
          <h4>Other apps <span className="num">{fmtBytes(m.totals.others)}</span></h4>
          {m.others.map((a) => (
            <div className="memrow" key={a.name}>
              <span className="nm">{a.name}</span>
              <span className="num">{fmtBytes(a.footprint)}</span>
            </div>
          ))}
        </section>
      ) : null}
    </div>
  );
}

function wsName(board: Board, id: string): string {
  if (board.workspaces.length < 2) return "";
  const w = board.workspaces.find((x) => x.id === id);
  return w ? ` · ${w.name}` : "";
}

function CardRow({ c, board }: { c: MemCard; board: Board }) {
  const here = board.ws?.id === c.workspace_id;
  const awake = !!c.session && c.liveness !== "asleep";
  return (
    <div className="memcard">
      <div className="memrow">
        {here ? (
          <button className="nm link" onClick={() => board.actions.open(c.card_id)} title={`Open ${c.nick}`}>{c.nick}</button>
        ) : (
          <span className="nm">{c.nick}{wsName(board, c.workspace_id)}</span>
        )}
        <span className={"num" + (c.footprint >= HEAVY_CARD ? " heavy" : "")}>{fmtBytes(c.footprint)}</span>
      </div>
      <div className="memrow sub">
        <PrioritySeg cardId={c.card_id} nick={c.nick} priority={c.priority} run={board.actions.run} />
        <span className="spacer" />
        {c.left ? <span className="hint">{fmtBytes(c.left)} left running</span> : null}
        {awake ? (
          <button className="btn sm" aria-label={`Sleep ${c.nick}`} title="Stop its claude process now, keeping the conversation. A message wakes it." onClick={() => void board.actions.run(() => api.session_sleep({ card: c.card_id })).then(() => refreshMemory())}>Sleep</button>
        ) : null}
      </div>
    </div>
  );
}

function LeftRow({ l, board }: { l: MemLeftover; board: Board }) {
  const [sure, setSure] = useState(false);
  const what = `${l.name} (pid ${l.pid}${l.count > 1 ? `, with ${l.count - 1} more` : ""})`;
  return (
    <div className="memrow">
      <span className="nm" title={what}>{l.name}<span className="hint"> from {l.owner}</span></span>
      <span className="num">{fmtBytes(l.total)}</span>
      {sure ? (
        <>
          <button className="btn sm danger" aria-label={`Confirm stop ${l.name}`} onClick={() => void board.actions.run(() => api.process_stop({ pid: l.pid, start: l.start })).then((out) => { if (out) board.actions.toast(out.note); void refreshMemory(); })}>Stop it</button>
          <button className="btn sm" onClick={() => setSure(false)}>Keep</button>
        </>
      ) : (
        <button className="btn sm" aria-label={`Stop ${l.name}`} title={`Stop ${what}: Hadron sends it SIGTERM, and SIGKILL after 3 seconds`} onClick={() => setSure(true)}>Stop</button>
      )}
    </div>
  );
}

/** A group's largest processes. */
function Procs({ group }: { group: MemGroup }) {
  if (!group.procs.length) return null;
  return (
    <ul className="memprocs">
      {group.procs.map((p) => (
        <li key={`${p.pid}-${p.start}`}>
          <span className="nm mono" title={`pid ${p.pid}`}>{p.name}</span>
          <span className="num">{fmtBytes(p.footprint)}</span>
        </li>
      ))}
      {group.count > group.procs.length ? <li className="hint">and {group.count - group.procs.length} smaller</li> : null}
    </ul>
  );
}

/** The card panel's memory: the card's processes, their peak, and what it left running. */
export function CardMemoryBox({ card, board }: { card: Card; board: Board }) {
  const m = useMemory();
  const mc = m?.cards.find((c) => c.card_id === card.id);
  const left = m?.left.filter((l) => l.card_id === card.id) ?? [];
  return (
    <div className="box" aria-label="Memory">
      <div className="memhead"><b>Memory</b><span className="spacer" /><span className="num">{mc ? fmtBytes(mc.footprint) : "none"}</span></div>
      {mc?.session ? (
        <>
          <p className="hint" style={{ margin: "2px 0" }}>Its session: claude and everything under it, peak {fmtBytes(mc.session.peak)} since Hadron started.</p>
          <Procs group={mc.session} />
        </>
      ) : <p className="hint" style={{ margin: "2px 0" }}>No session running.</p>}
      {left.length ? (
        <>
          <p className="hint" style={{ margin: "6px 0 2px" }}>Left running outside its session:</p>
          {left.map((l) => <LeftRow key={`${l.pid}-${l.start}`} l={l} board={board} />)}
        </>
      ) : null}
    </div>
  );
}
