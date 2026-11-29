import { useSyncExternalStore } from "react";
import * as api from "../api";
import type { MemCard, MemoryStatus } from "../api";

/**
 * Where the memory goes, read every 5 seconds while anything on screen shows it. One poll serves the
 * whole window: the header meter, every card face and the card panel share it. The backend measures
 * on its own timer, so a read only returns its latest reading.
 */
export const MEMORY_POLL_MS = 5000;

let snap: MemoryStatus | null = null;
let sig = "";
let timer: ReturnType<typeof setInterval> | null = null;
const listeners = new Set<() => void>();

// A signature at a megabyte's grain: a reading that moved by a few kilobytes does not redraw.
function signature(m: MemoryStatus): string {
  const mb = (b: number) => Math.round(b / (1 << 20));
  return [
    m.system.pressure, mb(m.system.available), mb(m.totals.board), mb(m.totals.others), mb(m.hadron.footprint),
    m.cards.map((c) => `${c.card_id}:${mb(c.footprint)}:${c.priority}:${c.session?.count ?? 0}`).join(","),
    m.sessions.map((g) => `${g.session_id}:${mb(g.footprint)}`).join(","),
    m.left.map((l) => `${l.pid}:${mb(l.total)}`).join(","),
  ].join("|");
}

/** Reads memory now and tells the listeners when it changed. */
export async function refreshMemory(): Promise<void> {
  try {
    const m = await api.memory_status();
    if (!m) return;
    const s = signature(m);
    if (s === sig) return;
    snap = m;
    sig = s;
    listeners.forEach((l) => l());
  } catch {
    // A build without the sampler, or a read during shutdown: keep the last reading.
  }
}

function subscribe(l: () => void): () => void {
  listeners.add(l);
  if (listeners.size === 1) {
    void refreshMemory();
    timer = setInterval(() => {
      if (typeof document === "undefined" || document.visibilityState !== "hidden") void refreshMemory();
    }, MEMORY_POLL_MS);
  }
  return () => {
    listeners.delete(l);
    if (listeners.size === 0 && timer) {
      clearInterval(timer);
      timer = null;
    }
  };
}

/** Forgets the reading; tests call it between cases. */
export function resetMemory(): void {
  snap = null;
  sig = "";
}

/** The latest memory reading, or null before the first one. */
export function useMemory(): MemoryStatus | null {
  return useSyncExternalStore(subscribe, () => snap, () => snap);
}

/** One card's memory: its running session and what it left running; undefined when it uses none. */
export function useCardMemory(cardId: string): MemCard | undefined {
  const m = useMemory();
  return m?.cards.find((c) => c.card_id === cardId);
}

/** A memory size for people: "410 MB", "2.3 GB". */
export function fmtBytes(b: number): string {
  const mb = 1 << 20;
  const gb = 1 << 30;
  if (b >= gb) return `${(b / gb).toFixed(1)} GB`;
  return `${Math.round(b / mb)} MB`;
}

/** A card using this much is shown in the warning colour. */
export const HEAVY_CARD = 1.5 * (1 << 30);
