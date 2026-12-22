import { useCallback, useEffect, useRef, useState } from "react";
import * as api from "../api";
import type { RemoteStatus, RemoteWorkspace } from "../api";
import type { Board } from "../state/useBoard";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const pad = (n: number) => String(n).padStart(2, "0");

/** The status line, in words. */
export function remoteStatusText(r: RemoteStatus): string {
  switch (r.state) {
    case "unavailable":
      return "Not available in this build";
    case "unpaired":
      return "Not paired";
    case "off":
      return "Off";
    case "connecting":
      return "Connecting…";
    case "online":
      return "Online";
    case "offline": {
      const d = new Date(r.since);
      if (!r.since || Number.isNaN(d.getTime())) return "Offline";
      const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
      const now = new Date();
      const today = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
      return today ? `Offline since ${hm}` : `Offline since ${d.getDate()} ${MONTHS[d.getMonth()]} ${hm}`;
    }
    default:
      return "Not paired";
  }
}

const errorHint = (e: string) => (e === "invalid_token" ? "This Mac must be paired again. Enter a new pairing code." : e);

/**
 * The checklist of what the phone app may see; checked means shown. A click shows at once and is
 * saved; while it saves, that box ignores further clicks (aria-disabled, so it keeps focus).
 */
function PhoneWorkspaces({ board }: { board: Board }) {
  const { toast } = board.actions;
  const [list, setList] = useState<RemoteWorkspace[] | null>(null);
  const [saving, setSaving] = useState<Record<string, boolean>>({});
  const inFlight = useRef(new Set<string>());
  const latest = useRef(0);
  const load = useCallback(async () => {
    const n = ++latest.current;
    try {
      const next = await api.remote_workspaces();
      if (n === latest.current) setList(next);
    } catch (e) {
      toast(errText(e));
    }
  }, [toast]);
  useEffect(() => {
    void load();
    return api.onChanged((e) => {
      if (e.entities?.some((x) => x === "remote" || x === "workspaces")) void load();
    });
  }, [load]);

  const share = async (workspace_id: string, shared: boolean) => {
    if (inFlight.current.has(workspace_id)) return;
    inFlight.current.add(workspace_id);
    setSaving((s) => ({ ...s, [workspace_id]: shared }));
    try {
      const saved = await api.remote_workspace_share({ workspace_id, shared });
      setList((l) => l && l.map((w) => (w.workspace_id === workspace_id ? saved : w)));
    } catch (e) {
      toast(errText(e));
    } finally {
      inFlight.current.delete(workspace_id);
      setSaving(({ [workspace_id]: _, ...rest }) => rest);
    }
  };

  if (!list) return null;
  const rows = list.map((w) => ({ ...w, shared: saving[w.workspace_id] ?? w.shared }));
  const hiddenDefault = rows.find((w) => w.default && !w.shared);
  return (
    <>
      <h5 id="phone-workspaces" style={{ margin: "14px 0 6px" }}>Workspaces on your phone</h5>
      <p className="hint" style={{ marginBottom: 6 }}>
        Every workspace is shown on the phone, new ones too, unless you uncheck it here. A hidden workspace's name is not sent.
      </p>
      <p className="hint" style={{ marginBottom: 6 }}>Hiding cannot catch nicknames, old names, other spellings, or what is inside files.</p>
      <div role="group" aria-labelledby="phone-workspaces">
        {rows.map((w) => (
          <label key={w.workspace_id} className="inline" style={{ flexWrap: "nowrap", marginBottom: 4 }}>
            <input
              type="checkbox"
              checked={w.shared}
              aria-disabled={w.workspace_id in saving || undefined}
              onChange={(e) => void share(w.workspace_id, e.target.checked)}
            />
            <span style={{ minWidth: 0, overflowWrap: "anywhere" }}>{w.default ? `${w.name} (default)` : w.name}</span>
          </label>
        ))}
      </div>
      {hiddenDefault && <p className="hint">Requests that name no workspace are refused until you show {hiddenDefault.name} again.</p>}
      {rows.every((w) => !w.shared) && <p className="hint">No workspace is shown on the phone.</p>}
    </>
  );
}

/** Settings → Remote: pair this Hadron with the phone app and switch remote requests on or off. */
export function RemoteTab({ board }: { board: Board }) {
  const { actions, workspaces, ws } = board;
  const [r, setR] = useState<RemoteStatus | null>(null);
  const [code, setCode] = useState("");
  const [wsId, setWsId] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try {
      setR(await api.remote_status());
    } catch (e) {
      actions.toast(errText(e));
    }
  }, [actions]);
  useEffect(() => {
    void load();
    return api.onChanged((e) => {
      if (e.entities?.includes("remote")) void load();
    });
  }, [load]);

  const live = workspaces.filter((w) => !w.archived);
  const chosen = live.some((w) => w.id === wsId) ? wsId : (ws && live.some((w) => w.id === ws.id) ? ws.id : (live[0]?.id ?? ""));

  const pair = async () => {
    setBusy(true);
    try {
      setR(await api.remote_pair({ code: code.trim(), workspace_id: chosen }));
      setCode("");
      actions.toast("Paired.");
    } catch (e) {
      actions.toast(errText(e));
    } finally {
      setBusy(false);
    }
  };
  const enable = async (enabled: boolean) => {
    try {
      setR(await api.remote_enable({ enabled }));
    } catch (e) {
      actions.toast(errText(e));
    }
  };
  const unpair = async () => {
    if (!window.confirm("Unpair this Hadron? The phone app stops sending it requests until you pair again.")) return;
    try {
      setR(await api.remote_unpair());
      actions.toast("Unpaired.");
    } catch (e) {
      actions.toast(errText(e));
    }
  };

  if (!r) return <h4>Remote</h4>;
  return (
    <>
      <h4>Remote</h4>
      <p className="sub">
        Talk to this Hadron's planner from your phone with Hadron Voice. Pair once with the code the app shows; requests then reach the planner even when no session is open.
      </p>
      <div className="box" role="status">{remoteStatusText(r)}</div>
      {r.last_error && <p className="hint">Last error: {errorHint(r.last_error)}</p>}
      {r.pending > 0 && <p className="hint">{r.pending === 1 ? "1 remote request pending" : `${r.pending} remote requests pending`}</p>}
      {r.state !== "unavailable" && !r.paired && (
        <>
          <h5 style={{ margin: "14px 0 6px" }}>Pair</h5>
          <label className="inline" style={{ marginBottom: 6 }}>
            <span>Workspace</span>
            <select aria-label="Workspace for remote requests" value={chosen} onChange={(e) => setWsId(e.target.value)}>
              {live.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
            </select>
          </label>
          <label className="inline" style={{ marginBottom: 6 }}>
            <span>Pairing code</span>
            <input
              type="text"
              aria-label="Pairing code"
              placeholder="ABCD-EFGH"
              autoComplete="off"
              spellCheck={false}
              value={code}
              onChange={(e) => setCode(e.target.value.toUpperCase())}
            />
          </label>
          <div>
            <button className="btn pri" disabled={busy || code.trim() === ""} onClick={() => void pair()}>Pair</button>
          </div>
          <p className="hint" style={{ marginTop: 6 }}>Open Hadron Voice on your phone, go to Configurações › Hadron pareado and tap Gerar código de pareamento.</p>
        </>
      )}
      {r.state !== "unavailable" && r.paired && (
        <>
          <p style={{ marginTop: 10 }}>Paired with {r.remote_workspace_name} · default workspace: {r.local_workspace_name}</p>
          <label className="inline" style={{ marginTop: 6 }}>
            <input type="checkbox" aria-label="Take remote requests" checked={r.enabled} onChange={(e) => void enable(e.target.checked)} />
            <span>Take remote requests</span>
          </label>
          <PhoneWorkspaces board={board} />
          <div style={{ marginTop: 10 }}>
            <button className="btn" onClick={() => void unpair()}>Unpair</button>
          </div>
        </>
      )}
    </>
  );
}
