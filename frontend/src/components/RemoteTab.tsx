import { useCallback, useEffect, useState } from "react";
import * as api from "../api";
import type { RemoteStatus } from "../api";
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
          <p style={{ marginTop: 10 }}>Paired with {r.remote_workspace_name} · requests go to {r.local_workspace_name}</p>
          <label className="inline" style={{ marginTop: 6 }}>
            <input type="checkbox" aria-label="Take remote requests" checked={r.enabled} onChange={(e) => void enable(e.target.checked)} />
            <span>Take remote requests</span>
          </label>
          <div style={{ marginTop: 10 }}>
            <button className="btn" onClick={() => void unpair()}>Unpair</button>
          </div>
        </>
      )}
    </>
  );
}
