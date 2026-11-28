# Voice

Hadron can speak. Voice is off until the user turns it on in Settings, Voice. All audio is played by Hadron itself on this Mac; nothing is sent anywhere else.

What it says by itself, each switched on or off under `events`:
- `question`: a card asks the user something with `question_ask` ("billing-fix asks: merge now?"). Dropped if answered before its turn.
- `gate`: a card waits for the user's go with `gate_set`. Dropped if the gate is cleared first.
- `planner_reply`: the planner's `chat_post` replies, read in full, under `reply_mode`: `always`, `unfocused` (only while Hadron is not focused) or `on_press` (only when the user presses the speak button on the message).
- `done`, `blocked`: a card's `card_report`. Cards that finish within a few seconds are one line. Progress reports are never spoken.
- `speak`: `voice_speak` calls.

Questions and gates go first, then replies and blocked reports, then finished cards. Something from a workspace the user is not looking at starts with that workspace's name. Mute, quiet hours and a workspace set to `off` keep Hadron quiet; the user can still press a message's speak button.

Engines, tried in `engines` order: `kokoro` (a Kokoro speech server on this Mac, by default http://127.0.0.1:8880; Hadron never starts or stops it) and `say` (macOS, always there). If one fails, the next one speaks and the failed one is skipped for 30 seconds.

Tools:
- `voice_speak {text, priority?: low|normal, card?}` queues a line and returns at once with `queued` and `position`, or `reason` when voice is off, muted, in quiet hours or `speak` is switched off. Keep it short and worth hearing: one or two sentences, no code. Do not repeat what a question, gate or report already says; those are spoken anyway.
- `voice_speak {message_id}` reads a chat message now; called again while it speaks, it stops it. This is the speak button on a message bubble.
- `voice_stop {keep_queue?}` stops speech; `keep_queue` skips to the next item.
- `voice_status` shows what speaks, the queue, the last error, each engine's availability, mute and quiet hours.
- `voice_settings_get`, `voice_settings_set {enabled?, engines?, kokoro_url?, voices?, speed?, volume?, events?, reply_mode?, quiet_hours?, mute?: off|1h|tomorrow, workspaces?: {id: {voice: inherit|on|off, reply_mode?, voices?} | null}}`. Only the user and the planner may change them.
- `voice_test {engine?, voice?, text?}` speaks a test line whatever the switches say.
- `voice_voices {engine?}` lists the voices of say and Kokoro.
- `voice_history {limit?}` lists what was said, stopped, dropped or failed, with the engine and error.

Agents cannot open the microphone. Dictation is the user's own button and shortcut.
