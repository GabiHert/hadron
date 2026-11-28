import { useCallback, useEffect, useState } from "react";
import * as api from "../api";
import type { VoiceEngineName, VoiceEvent, VoiceReplyMode, VoiceStatusOut, VoiceWorkspaceSettings } from "../api";
import type { Board } from "../state/useBoard";
import { isMuted, reloadVoiceSettings } from "./Voice";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

const EVENTS: { id: VoiceEvent; label: string; hint: string }[] = [
  { id: "question", label: "A card asks you something", hint: "dropped if you answer first" },
  { id: "gate", label: "A card waits for your go", hint: "merge, deploy, close" },
  { id: "planner_reply", label: "The planner replies", hint: "read in full, as the mode below says" },
  { id: "blocked", label: "A card is blocked", hint: "" },
  { id: "done", label: "A card is done", hint: "several at once become one line" },
  { id: "speak", label: "Agents speak", hint: "the voice_speak tool" },
];

const MODES: { id: VoiceReplyMode; label: string }[] = [
  { id: "always", label: "Always" },
  { id: "unfocused", label: "Only when Hadron isn't focused" },
  { id: "on_press", label: "Only when I press speak" },
];

const ENGINE_LABEL: Record<VoiceEngineName, string> = { kokoro: "Kokoro", say: "macOS voice" };

/** Settings → Voice: what Hadron says aloud, with which engine and voice, and when it stays quiet. */
export function VoiceTab({ board }: { board: Board }) {
  const { actions, workspaces } = board;
  const [st, setSt] = useState<VoiceStatusOut | null>(null);
  const [voices, setVoices] = useState<Partial<Record<VoiceEngineName, string[]>>>({});
  const load = useCallback(async () => {
    try {
      setSt(await api.voice_status());
    } catch (e) {
      actions.toast(errText(e));
    }
  }, [actions]);
  useEffect(() => {
    void load();
    void api.voice_voices().then((v) => setVoices(v.voices ?? {}), () => {});
  }, [load]);
  const save = async (a: Parameters<typeof api.voice_settings_set>[0]) => {
    try {
      await api.voice_settings_set(a);
      await reloadVoiceSettings();
      await load();
    } catch (e) {
      actions.toast(errText(e));
    }
  };
  const test = async (engine?: VoiceEngineName) => {
    try {
      await api.voice_test(engine ? { engine } : {});
    } catch (e) {
      actions.toast(errText(e));
    }
  };
  if (!st) return <h4>Voice</h4>;
  const s = st.settings;
  const off = !s.enabled;
  const muted = isMuted(s);
  const live = workspaces.filter((w) => !w.archived);
  const wsSetting = (id: string): VoiceWorkspaceSettings => s.workspaces[id] ?? { voice: "inherit" };
  const engineOn = (e: VoiceEngineName) => s.engines.includes(e);
  const toggleEngine = (e: VoiceEngineName, on: boolean) => {
    const order: VoiceEngineName[] = st.engines.map((x) => x.name).filter((n) => (n === e ? on : engineOn(n)));
    void save({ engines: order });
  };
  return (
    <>
      <h4>Voice</h4>
      <p className="sub">
        Hadron can say what needs you: questions, cards waiting for your go, the planner's replies. It speaks on this Mac only, through your Kokoro server or the macOS voice.
      </p>
      <label className="inline" style={{ marginTop: 10 }}>
        <input type="checkbox" aria-label="Speak" checked={s.enabled} onChange={(e) => void save({ enabled: e.target.checked })} />
        <span>Speak</span>
        {st.last_error ? <span className="hint" role="status">Last error: {st.last_error}</span> : null}
      </label>
      <div className={"box notestatus" + (muted ? " warn" : "")} role="status" style={{ marginTop: 8 }}>
        <span>
          {off ? "Voice is off." : muted ? `Muted until ${new Date(s.muted_until!).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}.` : st.quiet_hours_now ? "Quiet hours now." : st.speaking ? "Speaking." : "Ready."}
        </span>
        <span style={{ flex: 1 }} />
        {muted ? (
          <button className="btn" onClick={() => void save({ mute: "off" })}>Unmute</button>
        ) : (
          <>
            <button className="btn" disabled={off} onClick={() => void save({ mute: "1h" })}>Mute 1 hour</button>
            <button className="btn" disabled={off} onClick={() => void save({ mute: "tomorrow" })}>Until tomorrow</button>
          </>
        )}
        <button className="btn" onClick={() => void test()}>Test</button>
      </div>

      <h5 style={{ margin: "14px 0 6px" }}>Engines</h5>
      {st.engines.map((e) => (
        <div key={e.name} className="inline" style={{ marginBottom: 6, alignItems: "center" }}>
          <label className="inline" style={{ margin: 0 }}>
            <input type="checkbox" aria-label={`Use ${ENGINE_LABEL[e.name]}`} checked={engineOn(e.name)} onChange={(ev) => toggleEngine(e.name, ev.target.checked)} />
            <span>{ENGINE_LABEL[e.name]}</span>
          </label>
          <span className={"pill " + (e.available ? "ok" : "warn")}>{e.available ? "ready" : "not answering"}</span>
          <select
            aria-label={`${ENGINE_LABEL[e.name]} voice`}
            value={s.voices[e.name] ?? ""}
            onChange={(ev) => void save({ voices: { [e.name]: ev.target.value } })}
          >
            <option value="">Default voice</option>
            {(voices[e.name] ?? []).map((v) => <option key={v} value={v}>{v}</option>)}
          </select>
          <button className="btn" onClick={() => void test(e.name)}>Test</button>
          {e.detail ? <span className="hint">{e.detail}</span> : null}
        </div>
      ))}
      <label className="inline">
        <span>Kokoro server</span>
        <input
          aria-label="Kokoro server"
          defaultValue={s.kokoro_url}
          key={s.kokoro_url}
          onBlur={(e) => {
            if (e.target.value.trim() !== s.kokoro_url) void save({ kokoro_url: e.target.value.trim() });
          }}
        />
        <span className="hint">on this Mac only; Hadron never starts or stops it</span>
      </label>
      <label className="inline">
        <span>Speed</span>
        <input type="range" aria-label="Speed" min={0.5} max={2} step={0.05} defaultValue={s.speed} key={"sp" + s.speed} onPointerUp={(e) => void save({ speed: Number((e.target as HTMLInputElement).value) })} onKeyUp={(e) => void save({ speed: Number((e.target as HTMLInputElement).value) })} />
        <span className="hint">{s.speed.toFixed(2)}×</span>
      </label>
      <label className="inline">
        <span>Volume</span>
        <input type="range" aria-label="Voice volume" min={0} max={1} step={0.05} defaultValue={s.volume} key={"vo" + s.volume} onPointerUp={(e) => void save({ volume: Number((e.target as HTMLInputElement).value) })} onKeyUp={(e) => void save({ volume: Number((e.target as HTMLInputElement).value) })} />
        <span className="hint">{Math.round(s.volume * 100)}%</span>
      </label>

      <h5 style={{ margin: "14px 0 6px" }}>What to say</h5>
      {EVENTS.map((ev) => (
        <label key={ev.id} className="inline" style={{ marginBottom: 4 }}>
          <input type="checkbox" aria-label={ev.label} disabled={off} checked={s.events[ev.id] !== false} onChange={(e) => void save({ events: { [ev.id]: e.target.checked } })} />
          <span>{ev.label}</span>
          {ev.hint ? <span className="hint">{ev.hint}</span> : null}
        </label>
      ))}
      <label className="inline" style={{ marginTop: 8 }}>
        <span>Read planner replies</span>
        <select aria-label="Read planner replies" disabled={off} value={s.reply_mode} onChange={(e) => void save({ reply_mode: e.target.value as VoiceReplyMode })}>
          {MODES.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
        </select>
      </label>
      <p className="hint" style={{ marginTop: 4 }}>Every chat message has a speak button that reads it now, in any mode. Press it again to stop.</p>

      <h5 style={{ margin: "14px 0 6px" }}>Quiet hours</h5>
      <label className="inline">
        <input type="checkbox" aria-label="Quiet hours" disabled={off} checked={s.quiet_hours.enabled} onChange={(e) => void save({ quiet_hours: { ...s.quiet_hours, enabled: e.target.checked } })} />
        <span>Don't speak from</span>
        <input type="time" aria-label="Quiet from" disabled={off} value={s.quiet_hours.from} onChange={(e) => void save({ quiet_hours: { ...s.quiet_hours, from: e.target.value } })} />
        <span>to</span>
        <input type="time" aria-label="Quiet to" disabled={off} value={s.quiet_hours.to} onChange={(e) => void save({ quiet_hours: { ...s.quiet_hours, to: e.target.value } })} />
      </label>
      <p className="hint" style={{ marginTop: 4 }}>macOS Focus can't be read by Hadron, so use mute or quiet hours instead. Banners still follow Focus.</p>

      <h5 style={{ margin: "14px 0 6px" }}>Workspaces</h5>
      {live.map((w) => {
        const o = wsSetting(w.id);
        const put = (next: Partial<VoiceWorkspaceSettings>) => {
          const merged = { ...o, ...next };
          const plain = merged.voice === "inherit" && !merged.reply_mode && !Object.values(merged.voices ?? {}).some(Boolean);
          void save({ workspaces: { [w.id]: plain ? null : merged } });
        };
        return (
          <div key={w.id} className="inline" style={{ marginBottom: 6 }}>
            <span style={{ minWidth: 120 }}>{w.name}</span>
            <select aria-label={`Voice for ${w.name}`} disabled={off} value={o.voice} onChange={(e) => put({ voice: e.target.value as VoiceWorkspaceSettings["voice"] })}>
              <option value="inherit">As above</option>
              <option value="on">On</option>
              <option value="off">Off</option>
            </select>
            <select aria-label={`Replies for ${w.name}`} disabled={off} value={o.reply_mode ?? ""} onChange={(e) => put({ reply_mode: e.target.value as VoiceReplyMode | "" })}>
              <option value="">Replies as above</option>
              {MODES.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
            </select>
            <select aria-label={`Kokoro voice for ${w.name}`} disabled={off} value={o.voices?.kokoro ?? ""} onChange={(e) => put({ voices: { ...o.voices, kokoro: e.target.value } })}>
              <option value="">Same voice</option>
              {(voices.kokoro ?? []).map((v) => <option key={v} value={v}>{v}</option>)}
            </select>
          </div>
        );
      })}
    </>
  );
}
