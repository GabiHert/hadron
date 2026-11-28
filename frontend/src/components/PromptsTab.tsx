import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import * as api from "../api";
import type { PromptInfo, PromptKind } from "../api";
import type { Board } from "../state/useBoard";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** A textarea that grows with its text, up to max pixels. */
export function AutoText({ value, onChange, max = 520, id, label, placeholder }: { value: string; onChange: (v: string) => void; max?: number; id?: string; label: string; placeholder?: string }) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, max) + "px";
  }, [value, max]);
  return (
    <textarea
      ref={ref}
      id={id}
      className="in mono"
      style={{ fontSize: 12, lineHeight: 1.55, resize: "vertical", minHeight: 120 }}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      aria-label={label}
      placeholder={placeholder}
    />
  );
}

const KINDS: { kind: PromptKind; label: string }[] = [
  { kind: "planner", label: "Planner" },
  { kind: "session", label: "Session" },
  { kind: "handoff", label: "Handoff (adopted session)" },
  { kind: "handoff_planner", label: "Handoff (adopted planner)" },
  { kind: "footer_session", label: "Session reply footer" },
  { kind: "footer_planner", label: "Planner reply footer" },
];
const usesCard = (kind: PromptKind) => kind === "session" || kind === "handoff";
/** A reply footer may be saved blank: that turns it off. */
const isFooter = (kind: PromptKind) => kind === "footer_session" || kind === "footer_planner";
const KIND_HINT: Record<PromptKind, string> = {
  planner: "The system prompt the planner starts with. It tells the planner it runs inside Hadron, how to route chat, and what it may do on its own.",
  session: "The system prompt every card session starts with. It tells the session it runs inside Hadron, that the planner is its only channel to you, and how to report.",
  handoff: "Typed once into a conversation you bring in with Bring in a session, after it resumes.",
  handoff_planner: "Typed once into a conversation you adopt as the planner, after it resumes.",
  footer_session: "One line Hadron adds under every message it types into a card's session (relayed chat, answers, session_send), so where to answer survives a compaction. A blank footer turns it off.",
  footer_planner: "One line Hadron adds under every line it types into the planner. {{channel}} is the chat the line came from. A blank footer turns it off.",
};
const EFFECT_HINT: Record<PromptKind, string> = {
  planner: "Takes effect when the planner restarts.",
  session: "Takes effect for sessions started after you save.",
  handoff: "Takes effect for sessions you bring in after you save.",
  handoff_planner: "Takes effect for planner conversations you adopt after you save.",
  footer_session: "Takes effect with the next message, in running sessions too.",
  footer_planner: "Takes effect with the next line, in a running planner too.",
};
const RECEIVER: Record<PromptKind, string> = { planner: "the planner", session: "a new session", handoff: "an adopted session", handoff_planner: "an adopted planner", footer_session: "a card's session", footer_planner: "the planner" };

/** Settings → Harness: the Planner / Sessions switch, variable chips, the template editor, Save, Reset to default and the live preview. */
export function PromptsTab({ board }: { board: Board }) {
  const { ws, selected, actions } = board;
  const wsId = ws?.id ?? "";
  const [kind, setKind] = useState<PromptKind>("planner");
  const [info, setInfo] = useState<PromptInfo | null>(null);
  const [draft, setDraft] = useState("");
  const [preview, setPreview] = useState("");
  const [unknown, setUnknown] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    if (!wsId) return;
    try {
      const p = await api.prompt_get({ workspace_id: wsId, kind });
      setInfo(p);
      setDraft(p.template);
    } catch (e) {
      actions.toast(errText(e));
    }
  }, [wsId, kind, actions]);
  useEffect(() => {
    setInfo(null);
    void load();
  }, [load]);

  // The preview renders the unsaved draft on the backend, so it shows what a session would really get.
  const sampleCard = usesCard(kind) ? selected?.nick : undefined;
  useEffect(() => {
    if (!wsId || !info) return;
    const t = setTimeout(() => {
      api
        .prompt_render({ workspace_id: wsId, kind, template: draft, ...(sampleCard ? { card: sampleCard } : {}) })
        .then((r) => {
          setPreview(r.text);
          setUnknown(r.unknown);
        })
        .catch((e) => setPreview(errText(e)));
    }, 250);
    return () => clearTimeout(t);
  }, [wsId, kind, draft, sampleCard, info]);

  const save = async () => {
    setBusy(true);
    try {
      const p = await api.prompt_set({ workspace_id: wsId, kind, template: draft });
      setInfo(p);
      actions.toast(p.warning ? `Saved. ${p.warning}` : "Prompt saved.");
      await actions.refetch();
    } catch (e) {
      actions.toast(errText(e));
    } finally {
      setBusy(false);
    }
  };
  const reset = async () => {
    setBusy(true);
    try {
      const p = await api.prompt_reset({ workspace_id: wsId, kind });
      setInfo(p);
      setDraft(p.template);
      actions.toast("Workspace prompt cleared.");
    } catch (e) {
      actions.toast(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const custom = info?.custom ?? false;
  const hasCore = !!info?.core;
  const emptyDefault = !!info && info.default === "";
  const dirty = info ? draft !== info.template : false;
  return (
    <>
      <div className="inline">
        <h4 style={{ flex: 1 }}>Harness</h4>
        <div className="seg" role="tablist" aria-label="Which prompt">
          {KINDS.map((k) => (
            <button key={k.kind} className={kind === k.kind ? "on" : ""} role="tab" aria-selected={kind === k.kind} onClick={() => setKind(k.kind)}>
              {k.label}
            </button>
          ))}
        </div>
      </div>
      <p className="sub">
        {KIND_HINT[kind]}{" "}
        Hadron fills in the {"{{variables}}"} when the session starts. The planner can change this too, with prompt_set.
      </p>
      <div className="inline">
        <span className={"pill " + (custom ? "acc" : "")}>{custom ? `custom for ${ws?.name}` : emptyDefault ? "No workspace prompt" : "Hadron default"}</span>
        <span className="hint">Variables:</span>
        {(info?.variables ?? []).map((v) => (
          <button key={v} className="pill mono" style={{ fontSize: 11 }} onClick={() => setDraft((d) => d + `{{${v}}}`)} aria-label={`Insert ${v}`}>
            {`{{${v}}}`}
          </button>
        ))}
      </div>
      {hasCore ? (
        <details>
          <summary>{`Core harness (built in, v${info?.core_version})`}</summary>
          <p className="hint">Hadron's built-in instructions. They are always on and can't be edited here; your prompt is added after them.</p>
          <div className="code" style={{ whiteSpace: "pre-wrap" }} aria-label="Core harness">
            {info?.core}
          </div>
        </details>
      ) : null}
      <label className="field">
        <span>{hasCore ? "Workspace prompt" : "Template"}</span>
        <AutoText id={"prompt-" + kind} value={draft} onChange={setDraft} label="Template" placeholder={emptyDefault ? "Optional. Added after the core harness for every session of this workspace." : undefined} />
      </label>
      {unknown.length ? (
        <div className="hint" role="status" style={{ color: "var(--warn)" }}>
          Unknown variable(s) {unknown.map((u) => `{{${u}}}`).join(", ")} will be left as written.
        </div>
      ) : null}
      <div className="inline">
        <button className="btn pri" disabled={!dirty || busy || (!draft.trim() && !isFooter(kind))} onClick={() => void save()}>
          Save
        </button>
        <button className="btn" disabled={!custom || busy} onClick={() => void reset()}>
          Reset to default
        </button>
        <span className="hint">{EFFECT_HINT[kind]}{emptyDefault ? " Save needs some text; use Reset to default to clear the prompt." : ""}</span>
      </div>
      {kind === "session" ? (
        <p className="hint">
          A launch profile prompt and a card prompt are added after this one. Set them per profile in the New session dialog and per card in its Context tab.
        </p>
      ) : null}
      <div className="cap">What {usesCard(kind) && sampleCard ? sampleCard : RECEIVER[kind]} receives{hasCore ? " (composed)" : ""}</div>
      <div className="code" style={{ whiteSpace: "pre-wrap" }} aria-label="Rendered prompt">
        {preview}
      </div>
    </>
  );
}
