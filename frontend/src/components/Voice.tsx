import { useEffect, useState, useSyncExternalStore } from "react";
import * as api from "../api";
import type { Message, VoiceSettings, VoiceState } from "../api";
import { Icon } from "./ui";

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

/**
 * The title-bar speaker. While Hadron speaks it shows a wave and a click stops it; otherwise a
 * click mutes for an hour or unmutes. Hidden while voice is off.
 */
export function VoiceIndicator() {
  const { state, settings } = useVoice();
  const [, tick] = useState(0);
  const muted = isMuted(settings);
  useEffect(() => {
    if (!muted || !settings?.muted_until) return;
    // Show the unmuted speaker again when the mute runs out.
    const left = Date.parse(settings.muted_until) - Date.now();
    const t = setTimeout(() => tick((n) => n + 1), Math.max(0, left) + 50);
    return () => clearTimeout(t);
  }, [muted, settings?.muted_until]);
  if (!settings?.enabled) return null;
  const until = muted ? new Date(settings.muted_until!).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
  const label = state.speaking ? "Stop speaking" : muted ? `Voice muted until ${until}. Click to unmute` : "Mute voice for an hour";
  const click = async () => {
    try {
      if (state.speaking) await api.voice_stop();
      else await api.voice_settings_set({ mute: muted ? "off" : "1h" });
      await reloadVoiceSettings();
    } catch (e) {
      api.client_log({ level: "warn", message: "voice: " + errText(e) });
    }
  };
  return (
    <button className={"ibtn voiceind" + (state.speaking ? " speaking" : "") + (muted ? " muted" : "")} onClick={() => void click()} aria-label={label} title={label}>
      <Icon name={state.speaking ? "wave" : muted ? "mute" : "speaker"} />
    </button>
  );
}
