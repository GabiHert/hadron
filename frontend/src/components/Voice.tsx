import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import * as api from "../api";
import type { Message, VoiceSettings, VoiceState } from "../api";
import { HadronOrb, type OrbMode } from "./HadronOrb";
import { Icon, useAnchorBox } from "./ui";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/**
 * The voice state shared by every component: what speaks (from the voice:state event) and the
 * settings (read once, and again whenever settings change). Go owns all of it; the window only
 * shows it and plays no audio.
 */
interface VoiceView {
  state: VoiceState;
  settings: VoiceSettings | null;
}

let view: VoiceView = { state: { speaking: false, queue: 0 }, settings: null };
const listeners = new Set<() => void>();
let started = false;

function publish(next: Partial<VoiceView>) {
  view = { ...view, ...next };
  listeners.forEach((l) => l());
}

/** reloadVoiceSettings reads the settings again, after a change from anywhere. */
export async function reloadVoiceSettings() {
  try {
    const out = await api.voice_settings_get();
    publish({ settings: out.settings });
  } catch {
    // No voice here (an old backend): the UI simply shows nothing.
  }
}

function start() {
  if (started) return;
  started = true;
  api.onVoiceState((s) => publish({ state: s }));
  api.onChanged((e) => {
    if (e.entities?.includes("settings")) void reloadVoiceSettings();
  });
  void reloadVoiceSettings();
}

/** For tests: forget the shared state and subscriptions. */
export function resetVoiceView() {
  view = { state: { speaking: false, queue: 0 }, settings: null };
  started = false;
  listeners.clear();
}

export function useVoice(): VoiceView {
  useEffect(start, []);
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => void listeners.delete(l);
    },
    () => view,
  );
}

export const isMuted = (s: VoiceSettings | null, now = Date.now()) => !!s?.muted_until && Date.parse(s.muted_until) > now;

/**
 * The speak button on a chat bubble: reads that message aloud now, in any mode, and stops it when
 * pressed again while it speaks.
 */
export function SpeakButton({ m }: { m: Message }) {
  const { state, settings } = useVoice();
  const speaking = state.current?.message_id === m.id;
  // With voice off in Settings the button stays out of the way.
  if (!settings?.enabled || !m.text.trim()) return null;
  const press = async () => {
    try {
      if (speaking) await api.voice_stop({ keep_queue: true });
      else await api.voice_speak({ message_id: m.id });
    } catch (e) {
      api.client_log({ level: "warn", message: "voice_speak: " + errText(e) });
    }
  };
  return (
    <button
      type="button"
      className={"speakbtn" + (speaking ? " on" : "")}
      aria-label={speaking ? "Stop reading this message" : "Read this message aloud"}
      title={speaking ? "Stop reading" : "Read aloud"}
      aria-pressed={speaking}
      onClick={() => void press()}
    >
      <Icon name={speaking ? "close" : "speaker"} size={12} />
    </button>
  );
}

/** The loudness of what Hadron says now, 0 to 1, from voice:level (about 20 a second). */
function useLevel(on: boolean): number {
  const [l, setL] = useState(0);
  useEffect(() => (on ? api.onVoiceLevel(setL) : undefined), [on]);
  return on ? l : 0;
}

/** The download of Hadron's own voice, from voice:prep; null when nothing downloads. */
function usePrep(): api.VoiceModelStatus | null {
  const [p, setP] = useState<api.VoiceModelStatus | null>(null);
  useEffect(() => api.onVoicePrep((s) => setP(s.installing ? s : null)), []);
  return p;
}

/** The listening model (speech to text): voice_model_status at first, then voice:model. */
export function useListenModel(): api.VoiceModelStatus | null {
  const [m, setM] = useState<api.VoiceModelStatus | null>(null);
  useEffect(() => {
    let alive = true;
    void api.voice_model_status().then((d) => alive && setM(d.model), () => {});
    const off = api.onVoiceModel((s) => setM(s));
    return () => {
      alive = false;
      off();
    };
  }, []);
  return m;
}

/** Where the listening model stands, in a few words, with Try again when it failed. */
export function ListenModelLine({ m }: { m: api.VoiceModelStatus | null }) {
  if (!m) return null;
  const pct = m.percent ?? Math.round((100 * m.done) / Math.max(m.total, 1));
  const state = m.custom ? "custom" : m.state ?? (m.installing ? "downloading" : m.installed ? "ready" : m.error ? "failed" : "missing");
  const retry = <button className="btn sm" onClick={() => void api.voice_model_install().catch(() => {})}>Try again</button>;
  switch (state) {
    case "custom":
    case "ready":
      return <div className="vrow vmodel" role="status"><span>Listening model</span><span style={{ flex: 1 }} /><span className="badge ok">Ready</span></div>;
    case "downloading":
      return <div className="vrow vmodel" role="status"><span>Listening model</span><span style={{ flex: 1 }} /><span>Downloading {pct}%</span></div>;
    case "failed":
      return (
        <div className="vmodel failed" role="alert">
          <div className="vrow"><span>{m.error || "Couldn't download the listening model."}</span></div>
          <div className="vrow"><span style={{ flex: 1 }} />{retry}</div>
        </div>
      );
    default:
      return <div className="vrow vmodel" role="status"><span>Listening model</span><span style={{ flex: 1 }} /><button className="btn sm" onClick={() => void api.voice_model_install().catch(() => {})}>Download</button></div>;
  }
}

/**
 * The microphone test: a few seconds of the chosen microphone's level, so the user sees whether
 * Hadron hears anything. Pure silence says so plainly.
 */
function MicCheck() {
  const [l, setL] = useState<api.MicLevel | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => api.onMicLevel(setL), []);
  useEffect(() => () => void api.micTestStop().catch(() => {}), []);
  const running = l !== null && !l.done;
  const start = async () => {
    setErr("");
    setL({ level: 0, peak: 0, sound: false, done: false });
    try {
      await api.micTest();
    } catch (e) {
      setL(null);
      setErr(errText(e));
    }
  };
  let result = "";
  if (l?.done) {
    const from = l.input ? ` (${l.input})` : "";
    result = l.error ? l.error : l.sound ? `Hadron hears your microphone${from}.` : `No sound from the microphone${from}. Pick another, or check System Settings → Privacy & Security → Microphone.`;
  }
  return (
    <>
      <div className="vrow vmic">
        <span>Input level</span>
        <span className="vlevel" role="meter" aria-label="Microphone level" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(100 * (l?.level ?? 0))}>
          <i style={{ width: `${Math.round(100 * (l?.level ?? 0))}%` }} />
        </span>
        <button className="btn sm" aria-label={running ? "Stop the microphone test" : "Test microphone"} onClick={() => void (running ? api.micTestStop() : start())}>{running ? "Stop" : "Test"}</button>
      </div>
      {err || result ? <p className={"hint vnote" + (l?.sound ? "" : " bad")} role="status">{err || result}</p> : null}
    </>
  );
}

const WHEN: { id: api.VoiceReplyMode; label: string }[] = [
  { id: "always", label: "Always" },
  { id: "unfocused", label: "When Hadron isn't in front" },
  { id: "on_press", label: "Only when I ask" },
];

/** A small level meter: three bars that follow the voice, like Siri's waveform. */
function Meter({ level }: { level: number }) {
  const h = (k: number) => `${Math.round(4 + Math.min(1, level * k) * 10)}px`;
  return (
    <span className="vmeter" aria-hidden="true">
      <i style={{ height: h(0.8) }} /><i style={{ height: h(1.3) }} /><i style={{ height: h(1) }} />
    </span>
  );
}

/**
 * A popover that stays inside the panel holding its button at every width: it opens below the
 * button, lines up with its right edge, slides left only as far as the panel's edge, and
 * scrolls inside when it is taller than the room down to the panel's bottom. It is drawn on top
 * of everything (a portal), so the composer never covers it.
 */
function Popover({ anchor, pop, label, width, children, onKeyDown }: { anchor: RefObject<HTMLElement>; pop: RefObject<HTMLDivElement>; label: string; width: number; children: ReactNode; onKeyDown?: (e: React.KeyboardEvent) => void }) {
  const box = useAnchorBox(anchor, width);
  return createPortal(
    <div ref={pop} className="vpop" role="dialog" aria-label={label} onKeyDown={onKeyDown} style={box ? { left: box.left, top: box.top, width: box.width, maxHeight: box.maxHeight } : { visibility: "hidden" }}>
      {children}
    </div>,
    document.body,
  );
}

/**
 * The chat header's speaker: the one place voice lives. A click turns voice on or off (the first
 * time with a short explanation), and while Hadron speaks it shows a level meter and a click
 * stops it. The chevron, or a right-click, opens the few choices there are.
 */
export function VoiceButton() {
  const { state, settings } = useVoice();
  const [intro, setIntro] = useState(false);
  const [menu, setMenu] = useState(false);
  const [pending, setPending] = useState(false);
  const level = useLevel(state.speaking);
  const wrap = useRef<HTMLDivElement>(null);
  const popRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!intro && !menu) return;
    const away = (e: MouseEvent) => {
      const t = e.target as Node;
      if (wrap.current && !wrap.current.contains(t) && !popRef.current?.contains(t)) {
        setIntro(false);
        setMenu(false);
      }
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setIntro(false);
        setMenu(false);
      }
    };
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [intro, menu]);
  if (!settings) return null;
  const on = settings.enabled;
  const muted = isMuted(settings);
  const speaking = state.speaking || pending;
  const set = async (a: Parameters<typeof api.voice_settings_set>[0]) => {
    try {
      await api.voice_settings_set(a);
    } finally {
      await reloadVoiceSettings();
    }
  };
  // Turning on speaks at once with the Mac's voice, so it is heard to work; Hadron's own voice
  // takes over by itself once it is on this Mac.
  const turnOn = async (first: boolean) => {
    setIntro(false);
    setPending(true);
    await set({ enabled: true, seen: true });
    void api.voice_test({ engine: "say", text: first ? "Hi, I'm Hadron. I'll read questions and replies aloud." : "Voice is on." }).finally(() => setPending(false));
  };
  const click = () => {
    if (speaking) {
      setPending(false);
      void api.voice_stop();
    } else if (!on && !settings.seen) setIntro(true);
    else if (!on) void turnOn(false);
    else void set({ enabled: false });
  };
  const label = speaking ? "Stop speaking" : on ? (muted ? "Voice is muted. Click to turn voice off" : "Voice is on. Click to turn it off") : "Turn voice on";
  return (
    <div className="vbtn" ref={wrap} onContextMenu={(e) => { e.preventDefault(); setMenu(true); setIntro(false); }}>
      <button className={"ibtn" + (on ? " on" : "") + (speaking ? " speaking" : "") + (muted ? " muted" : "")} onClick={click} aria-label={label} title={label} aria-pressed={on}>
        {speaking ? <Meter level={pending && !state.speaking ? 0.3 : level} /> : <Icon name={on && !muted ? "speaker" : "mute"} />}
      </button>
      <button className="ibtn vchev" aria-label="Voice options" title="Voice options" aria-expanded={menu} onClick={() => { setMenu(!menu); setIntro(false); }}>
        <Icon name="chev" size={11} />
      </button>
      {intro ? (
        <Popover anchor={wrap} pop={popRef} label="Turn voice on" width={280} onKeyDown={(e) => { if (e.key === "Escape") setIntro(false); }}>
          <p className="vlead">Hadron will read questions and replies aloud.</p>
          <div className="vrow end">
            <button className="btn sm" onClick={() => { setIntro(false); void set({ seen: true }); }}>Not Now</button>
            <button className="btn sm pri" onClick={() => void turnOn(true)}>Turn On</button>
          </div>
        </Popover>
      ) : null}
      {menu ? <VoiceMenu anchor={wrap} pop={popRef} onClose={() => setMenu(false)} onTurnOn={() => void turnOn(!settings.seen)} /> : null}
    </div>
  );
}

/** The voice options: the voice, what is read, when, mute and quiet hours. Nothing technical. */
function VoiceMenu({ anchor, pop, onClose, onTurnOn }: { anchor: RefObject<HTMLElement>; pop: RefObject<HTMLDivElement>; onClose: () => void; onTurnOn: () => void }) {
  const { state, settings } = useVoice();
  const [voices, setVoices] = useState<api.VoiceChoice[]>([]);
  const [playing, setPlaying] = useState<string | null>(null);
  const [note, setNote] = useState("");
  const prep = usePrep();
  const listenModel = useListenModel();
  const load = useCallback(() => void api.voice_voices().then((v) => setVoices(v.voices), () => {}), []);
  useEffect(load, [load]);
  useEffect(() => api.onVoicePrep((s) => { if (!s.installing) load(); }), [load]);
  useEffect(() => { if (!state.speaking && playing) { const t = setTimeout(() => setPlaying(null), 150); return () => clearTimeout(t); } }, [state.speaking, playing]);
  if (!settings) return null;
  const s = settings;
  const set = async (a: Parameters<typeof api.voice_settings_set>[0]) => {
    try {
      await api.voice_settings_set(a);
    } finally {
      await reloadVoiceSettings();
    }
  };
  const sample = async (id: string) => {
    if (playing === id) {
      setPlaying(null);
      void api.voice_stop({ keep_queue: true });
      return;
    }
    setPlaying(id);
    setNote("");
    try {
      const out = await api.voice_test({ voice: id, wait: true });
      setNote(out.note ?? "");
    } catch {
      setNote("Hadron couldn't speak just now.");
    } finally {
      setPlaying((p) => (p === id ? null : p));
    }
  };
  const ev = s.events;
  const muted = isMuted(s);
  return (
    <Popover anchor={anchor} pop={pop} label="Voice options" width={260} onKeyDown={(e) => { if (e.key === "Escape") onClose(); }}>
      {!s.enabled ? (
        <div className="vrow"><span className="vlead">Voice is off.</span><span style={{ flex: 1 }} /><button className="btn sm pri" onClick={onTurnOn}>Turn On</button></div>
      ) : null}
      <div className="vsec">Voice</div>
      <ul className="vlist" role="radiogroup" aria-label="Voice">
        {voices.map((v) => (
          <li key={v.id} className={s.voice === v.id ? "on" : ""}>
            <label className="vopt">
              <input type="radio" name="voice" aria-label={v.name} checked={s.voice === v.id} onChange={() => void set({ voice: v.id })} />
              <span>{v.name}</span>
            </label>
            {v.downloading ? <span className="vring" role="status" aria-label={`${v.name} is downloading`} style={{ ["--p" as string]: `${Math.round((v.progress ?? 0) * 100)}%` }} /> : null}
            {!v.ready && !v.downloading ? <span className="hint">soon</span> : null}
            <button type="button" className={"speakbtn vplay" + (playing === v.id ? " on" : "")} aria-label={playing === v.id ? `Stop the ${v.name} sample` : `Play a sample of ${v.name}`} onClick={() => void sample(v.id)}>
              <Icon name={playing === v.id ? "close" : "speaker"} size={12} />
            </button>
          </li>
        ))}
      </ul>
      {prep ? <p className="hint vprep" role="status">Getting Hadron's voice ready… {Math.round((100 * prep.done) / Math.max(prep.total, 1))}%</p> : null}
      {note ? <p className="hint vnote" role="status">{note}</p> : null}
      <div className="vsec">Read aloud</div>
      <label className="vrow vopt"><input type="checkbox" checked={ev.question !== false && ev.gate !== false} onChange={(e) => void set({ events: { question: e.target.checked, gate: e.target.checked, blocked: e.target.checked } })} /><span>Questions</span></label>
      <label className="vrow vopt"><input type="checkbox" checked={ev.planner_reply !== false} onChange={(e) => void set({ events: { planner_reply: e.target.checked } })} /><span>Replies</span></label>
      <label className="vrow vopt"><input type="checkbox" checked={ev.done !== false} onChange={(e) => void set({ events: { done: e.target.checked } })} /><span>Finished cards</span></label>
      <div className="vsec">When</div>
      <div role="radiogroup" aria-label="When">
        {WHEN.map((w) => (
          <label key={w.id} className="vrow vopt"><input type="radio" name="when" checked={s.reply_mode === w.id} onChange={() => void set({ reply_mode: w.id })} /><span>{w.label}</span></label>
        ))}
      </div>
      <div className="vsec">Devices</div>
      <DevicePickers inMenu />
      <ListenModelLine m={listenModel} />
      <div className="vsec" />
      <div className="vrow">
        {muted ? (
          <><span>Muted until {new Date(s.muted_until!).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</span><span style={{ flex: 1 }} /><button className="btn sm" onClick={() => void set({ mute: "off" })}>Unmute</button></>
        ) : (
          <><span>Mute</span><span style={{ flex: 1 }} /><button className="btn sm" onClick={() => void set({ mute: "1h" })}>For 1 hour</button><button className="btn sm" onClick={() => void set({ mute: "tomorrow" })}>Until tomorrow</button></>
        )}
      </div>
      <label className="vrow vopt vquiet">
        <input type="checkbox" aria-label="Quiet hours" checked={s.quiet_hours.enabled} onChange={(e) => void set({ quiet_hours: { ...s.quiet_hours, enabled: e.target.checked } })} />
        <span style={{ whiteSpace: "nowrap" }}>Quiet hours</span>
        <span className="vtimes">
        <input type="time" className="in vtime" aria-label="Quiet from" value={s.quiet_hours.from} onChange={(e) => void set({ quiet_hours: { ...s.quiet_hours, from: e.target.value } })} />
        <span>to</span>
        <input type="time" className="in vtime" aria-label="Quiet to" value={s.quiet_hours.to} onChange={(e) => void set({ quiet_hours: { ...s.quiet_hours, to: e.target.value } })} />
        </span>
      </label>
    </Popover>
  );
}

/**
 * The Mac's microphones and speakers, kept current while any picker is on screen: Go watches the
 * devices only while at least one is mounted, and a device plugged in or out shows at once.
 */
let deviceWatchers = 0;
export function useDevices(): api.VoiceDevices | null {
  const [d, setD] = useState<api.VoiceDevices | null>(null);
  useEffect(() => {
    let alive = true;
    void api.voice_devices().then((v) => alive && setD(v), () => {});
    if (deviceWatchers++ === 0) void api.voiceDevicesWatch(true).catch(() => {});
    const off = api.onVoiceDevices((v) => setD(v));
    return () => {
      alive = false;
      off();
      if (--deviceWatchers === 0) void api.voiceDevicesWatch(false).catch(() => {});
    };
  }, []);
  return d;
}

/**
 * Microphone and Speaker pickers: System default first, then the Mac's devices by name. A chosen
 * device that is not plugged in stays chosen and says so; Hadron uses the default meanwhile.
 */
/**
 * The voice helper setting: in a conversation, a small fast model answers status questions and
 * small talk at once; everything else goes to the planner in your own words.
 */
export function VoiceHelperSetting() {
  const { settings } = useVoice();
  if (!settings) return null;
  const set = async (a: { helper?: boolean; helper_model?: "haiku" | "sonnet" }) => {
    try {
      await api.voice_settings_set(a);
    } finally {
      await reloadVoiceSettings();
    }
  };
  const on = !settings.helper_off;
  return (
    <div className="inline" style={{ flexWrap: "wrap", gap: 8 }}>
      <label className="inline">
        <input type="checkbox" aria-label="Answer quick questions at once" checked={on} onChange={(e) => void set({ helper: e.target.checked })} />
        <span>Answer quick questions at once</span>
      </label>
      {on ? (
        <select className="in" aria-label="Voice helper model" style={{ width: "auto" }} value={settings.helper_model || "haiku"} onChange={(e) => void set({ helper_model: e.target.value as "haiku" | "sonnet" })}>
          <option value="haiku">Haiku (fastest)</option>
          <option value="sonnet">Sonnet</option>
        </select>
      ) : null}
    </div>
  );
}

export function DevicePickers({ inMenu = false }: { inMenu?: boolean }) {
  const { settings } = useVoice();
  const d = useDevices();
  if (!settings) return null;
  const set = async (a: { input_device?: string; output_device?: string }) => {
    try {
      await api.voice_settings_set(a);
    } finally {
      await reloadVoiceSettings();
    }
  };
  const pickers: { what: "Microphone" | "Speaker"; value: string; list: api.AudioDevice[]; key: "input_device" | "output_device" }[] = [
    { what: "Microphone", value: settings.input_device ?? "", list: d?.inputs ?? [], key: "input_device" },
    { what: "Speaker", value: settings.output_device ?? "", list: d?.outputs ?? [], key: "output_device" },
  ];
  return (
    <>
      {pickers.map((p) => {
        const def = p.list.find((x) => x.default);
        const missing = p.value !== "" && d !== null && !p.list.some((x) => x.uid === p.value);
        const select = (
          <select className="in vdev" aria-label={p.what} value={p.value} onChange={(e) => void set({ [p.key]: e.target.value })}>
            <option value="">{def ? `System default (${def.name})` : "System default"}</option>
            {missing ? <option value={p.value}>{`The chosen ${p.what.toLowerCase()} (not connected)`}</option> : null}
            {p.list.map((x) => (
              <option key={x.uid} value={x.uid}>{x.name}</option>
            ))}
          </select>
        );
        return inMenu ? (
          <div key={p.key} className="vrow vdevrow"><span>{p.what}</span>{select}</div>
        ) : (
          <label key={p.key} className="inline"><span style={{ minWidth: 84 }}>{p.what}</span>{select}</label>
        );
      })}
      <MicCheck />
    </>
  );
}

/** The conversation's state, shared by the header buttons and the orb. */
let talk: api.ConversationView = { state: "off", level: 0 };
const talkListeners = new Set<() => void>();
let talkStarted = false;
function startTalk() {
  if (talkStarted) return;
  talkStarted = true;
  api.onConversation((s) => {
    talk = s;
    for (const l of talkListeners) l();
  });
  void api.conversationState().then((s) => {
    if (s && talk.state === "off" && s.state !== "off") {
      talk = s;
      for (const l of talkListeners) l();
    }
  }, () => {});
}
export function useConversation() {
  startTalk();
  return useSyncExternalStore(
    (l) => {
      talkListeners.add(l);
      return () => void talkListeners.delete(l);
    },
    () => talk,
  );
}
/** For tests: forget the conversation. */
export function resetConversationView() {
  talk = { state: "off", level: 0 };
  talkStarted = false;
  talkListeners.clear();
}

/**
 * The conversation button in a chat header: one click and Hadron listens; talk, pause, and it
 * answers. While a conversation runs here, the same button ends it.
 */
export function TalkButton({ workspaceId, cardId = "", label }: { workspaceId: string; cardId?: string; label: string }) {
  const t = useConversation();
  const [busy, setBusy] = useState(false);
  const on = t.state !== "off" && (t.binding?.workspace_id ?? "") === workspaceId && (t.binding?.card_id ?? "") === cardId;
  const name = on ? "End the conversation" : cardId ? `Talk to ${label}` : "Talk to the planner";
  const click = async () => {
    if (on) {
      void api.conversationStop();
      return;
    }
    setBusy(true);
    try {
      await api.conversationStart(workspaceId, cardId, label);
    } catch (e) {
      showTalkError(errText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <button className={"ibtn talkbtn" + (on ? " on" : "") + (busy ? " busy" : "")} aria-label={name} title={name} aria-pressed={on} onClick={() => void click()}>
      <Icon name="waveform" size={15} />
    </button>
  );
}

let talkError = "";
/** True after Hadron refused to listen because of its listening model: the orb then follows it. */
let modelWanted = false;
const LISTEN_MODEL = /listening model/i;
const talkErrorListeners = new Set<() => void>();
export function showTalkError(msg: string) {
  if (LISTEN_MODEL.test(msg)) {
    modelWanted = true;
    msg = "";
  }
  talkError = msg;
  for (const l of talkErrorListeners) l();
}

const TALK_LABEL: Record<api.ConversationView["state"], string> = {
  off: "",
  starting: "Starting…",
  listening: "Listening",
  hearing: "Listening",
  ending: "Sending…",
  transcribing: "Thinking…",
  thinking: "Thinking…",
  speaking: "Speaking",
};

/** What the live hadron shows for each conversation state. */
const ORB_MODE: Record<api.ConversationView["state"], OrbMode> = {
  off: "idle",
  starting: "idle",
  listening: "listening",
  hearing: "listening",
  ending: "listening",
  transcribing: "thinking",
  thinking: "thinking",
  speaking: "speaking",
};

/**
 * The orb: floats over the window while a conversation runs and shows whether Hadron listens,
 * thinks or speaks. A click on it, or Esc, ends the conversation.
 */
export function ConversationOrb() {
  const t = useConversation();
  const [, bump] = useState(0);
  const speechLevel = useLevel(t.state === "speaking");
  const [err, setErr] = useState("");
  useEffect(() => {
    const l = () => { setErr(talkError); bump((n) => n + 1); };
    talkErrorListeners.add(l);
    return () => void talkErrorListeners.delete(l);
  }, []);
  useEffect(() => {
    if (t.state === "off" && t.error) setErr(t.error);
  }, [t.state, t.error]);
  useEffect(() => {
    if (!err) return;
    const h = setTimeout(() => { setErr(""); talkError = ""; }, 6000);
    return () => clearTimeout(h);
  }, [err]);
  const on = t.state !== "off";
  useEffect(() => {
    if (!on) return;
    // Esc ends the conversation, unless it is closing a dialog or popover first.
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || document.querySelector('[aria-modal="true"], .vpop')) return;
      void api.conversationStop();
    };
    window.addEventListener("keydown", esc, true);
    return () => window.removeEventListener("keydown", esc, true);
  }, [on]);
  if (!on) {
    if (modelWanted) return createPortal(<ModelNotice />, document.body);
    return err ? createPortal(<div className="orbwrap" role="alert"><div className="orbnote bad">{err}</div></div>, document.body) : null;
  }
  const level = t.state === "speaking" ? speechLevel : t.state === "hearing" || t.state === "listening" || t.state === "ending" ? t.level : 0;
  // Who it talks to shows in every state: the planner, or the card's session by its name.
  const target = t.binding?.card_id ? t.binding.label : "Planner";
  const who = t.binding?.card_id ? `Talking to ${t.binding.label}` : "Talking to the planner";
  return createPortal(
    <div className="orbwrap" role="status" aria-live="polite">
      <button className={`orb ${t.state}`} style={{ ["--lv" as string]: String(Math.min(1, level)), ["--grace" as string]: String(t.grace ?? 0) }} aria-label="End the conversation" title="End the conversation (Esc)" onClick={() => void api.conversationStop()}>
        <HadronOrb className="orbgl" mode={ORB_MODE[t.state]} level={Math.min(1, level)} />
        <span className="orbcore" />
      </button>
      <div className="orbtext">
        <strong>
          <span>{TALK_LABEL[t.state]}</span>
          <span className="orbto" title={who}>{target}</span>
        </strong>
        <span>{t.note || (t.state === "ending" ? "Keep talking to add more" : t.state === "listening" && !t.heard ? "Say something, then pause" : who)}</span>
        {t.heard && (t.state === "thinking" || t.state === "transcribing") ? <q>{t.heard}</q> : null}
      </div>
    </div>,
    document.body,
  );
}

/**
 * Shown where the orb sits when Hadron would not listen because its listening model is not
 * ready: the download's progress, or what went wrong with Try again. It goes away a moment
 * after the model is ready.
 */
function ModelNotice() {
  const m = useListenModel();
  const [, force] = useState(0);
  const ready = m?.state === "ready" || (m?.installed && !m.installing);
  useEffect(() => {
    if (!ready) return;
    const h = setTimeout(() => { modelWanted = false; force((n) => n + 1); }, 4000);
    return () => clearTimeout(h);
  }, [ready]);
  if (!modelWanted || !m) return null;
  const close = <button className="ibtn" aria-label="Close" onClick={() => { modelWanted = false; force((n) => n + 1); }}><Icon name="close" size={12} /></button>;
  if (ready) return <div className="orbwrap" role="status"><div className="orbnote">Listening model ready. Hadron can listen now.</div></div>;
  if (m.state === "failed" || (!m.installing && m.error)) {
    return (
      <div className="orbwrap" role="alert">
        <div className="orbnote bad">
          <span>{m.error || "Couldn't download the listening model."}</span>
          <button className="btn sm" onClick={() => void api.voice_model_install().catch(() => {})}>Try again</button>
          {close}
        </div>
      </div>
    );
  }
  const pct = m.percent ?? Math.round((100 * m.done) / Math.max(m.total, 1));
  return (
    <div className="orbwrap" role="status">
      <div className="orbnote">
        <span>Getting the listening model… {pct}%. Hadron can listen once it's done.</span>
        {close}
      </div>
    </div>
  );
}

/**
 * Push-to-talk for a composer: hold the mic button, or ⌥Space in the text field, and release to
 * get the text. The window records nothing itself; Go opens the mic helper.
 */
export function useDictation(onText: (text: string) => void, onError: (msg: string) => void) {
  const [st, setSt] = useState<api.DictationState>({ state: "idle", level: 0, seconds: 0 });
  const holding = useRef(false);
  useEffect(() => api.onDictation((s) => { if (holding.current || s.state !== "recording") setSt(s); }), []);
  const start = useCallback(async () => {
    if (holding.current) return;
    holding.current = true;
    setSt({ state: "recording", level: 0, seconds: 0 });
    try {
      await api.dictationStart();
    } catch (e) {
      holding.current = false;
      setSt({ state: "idle", level: 0, seconds: 0 });
      const msg = errText(e);
      // A listening model that is not ready also shows its progress (or Try again) on the orb.
      if (LISTEN_MODEL.test(msg)) showTalkError(msg);
      onError(msg);
    }
  }, [onError]);
  const stop = useCallback(async () => {
    if (!holding.current) return;
    holding.current = false;
    setSt((s) => ({ ...s, state: "transcribing" }));
    try {
      const text = await api.dictationStop();
      if (text.trim()) onText(text.trim());
    } catch (e) {
      onError(errText(e));
    } finally {
      setSt({ state: "idle", level: 0, seconds: 0 });
    }
  }, [onText, onError]);
  return { state: st, start, stop };
}

/** The hold-to-talk mic button, with a level dot and the seconds while it records. */
export function DictateButton({ d }: { d: ReturnType<typeof useDictation> }) {
  const { state, start, stop } = d;
  const rec = state.state === "recording";
  const busy = state.state === "transcribing";
  const label = rec ? "Release to stop dictating" : busy ? "Turning speech into text" : "Hold to dictate (or hold ⌥Space)";
  return (
    <button
      className={"ibtn dictate" + (rec ? " rec" : "") + (busy ? " busy" : "")}
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={rec}
      onPointerDown={(e) => {
        e.preventDefault();
        void start();
      }}
      onPointerUp={() => void stop()}
      onPointerLeave={() => void stop()}
      onKeyDown={(e) => {
        if ((e.key === " " || e.key === "Enter") && !e.repeat) {
          e.preventDefault();
          void start();
        }
      }}
      onKeyUp={(e) => {
        if (e.key === " " || e.key === "Enter") void stop();
      }}
    >
      <Icon name="mic" size={15} />
      {rec ? <span className="dictlevel" style={{ transform: `scale(${0.6 + Math.min(1, state.level * 6)})` }} aria-hidden="true" /> : null}
      {rec && state.seconds >= 1 ? <span className="dictsec">{Math.floor(state.seconds)}s</span> : null}
    </button>
  );
}
