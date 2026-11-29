# Voice

Hadron can speak. Voice is off until the user turns it on with the speaker in the planner chat's header; its menu holds the voice, what is read, when, mute and quiet hours. There is no Voice tab in Settings. All audio is played by Hadron itself on this Mac; nothing is sent anywhere else.

What it says by itself, each switched on or off under `events`:
- `question`: a card asks the user something with `question_ask` ("billing-fix asks: merge now?"). Dropped if answered before its turn.
- `gate`: a card waits for the user's go with `gate_set`. Dropped if the gate is cleared first.
- `planner_reply`: the planner's `chat_post` replies, read in full, under `reply_mode`: `always`, `unfocused` (only while Hadron is not focused) or `on_press` (only when the user presses the speak button on the message).
- `done`, `blocked`: a card's `card_report`. Cards that finish within a few seconds are one line. Progress reports are never spoken.
- `speak`: `voice_speak` calls.

Questions and gates go first, then replies and blocked reports, then finished cards. Something from a workspace the user is not looking at starts with that workspace's name. Mute, quiet hours and a workspace set to `off` keep Hadron quiet; the user can still press a message's speak button.

Voices: `aria`, `bella`, `nova`, `theo`, `adam`, `george` (Hadron's own Kokoro voice, a worker that starts on the first line and exits after 90 s idle; its model downloads by itself the first time voice is on) and `mac` (macOS say). Until Hadron's voice is on this Mac, and whenever it fails, the Mac voice speaks instead. The user never sets up anything; `engines`, `kokoro_url`, `stt_url` and `stt_model` are advanced overrides for MCP only.

Tools:
- `voice_speak {text, priority?: low|normal, card?}` queues a line and returns at once with `queued` and `position`, or `reason` when voice is off, muted, in quiet hours or `speak` is switched off. Keep it short and worth hearing: one or two sentences, no code. Do not repeat what a question, gate or report already says; those are spoken anyway.
- `voice_speak {message_id}` reads a chat message now; called again while it speaks, it stops it. This is the speak button on a message bubble.
- `voice_stop {keep_queue?}` stops speech; `keep_queue` skips to the next item.
- `voice_status` shows what speaks, the queue, the last error, each engine's availability, mute and quiet hours.
- `voice_settings_get`, `voice_settings_set {enabled?, engines?, kokoro_url?, voices?, speed?, volume?, events?, reply_mode?, quiet_hours?, mute?: off|1h|tomorrow, workspaces?: {id: {voice: inherit|on|off, reply_mode?, voices?} | null}}`. Only the user and the planner may change them.
- `voice_test {engine?, voice?, text?}` speaks a test line whatever the switches say.
- `voice_voices {engine?}` lists the voices of say and Kokoro.
- `voice_history {limit?}` lists what was said, stopped, dropped or failed, with the engine and error.

Dictation: the user holds the mic button in a chat composer, or ⌥Space while typing, and the text goes into the message for them to send. Agents cannot open the microphone: dictation is the window's own binding, not a tool. It uses whisper.cpp in a worker process that loads on the first press and exits 30 seconds after the last, or a transcription server on this Mac set in `stt_url`.
- `voice_model_status` says whether the speech model (about 190 MB) is installed, a model file chosen instead (`stt_model`), and the worker's process while it runs.
- `voice_model_install` downloads it in the background with a pinned checksum; `voice_model_remove` deletes it. Only the user and the planner may.

Conversation: the waveform button in a chat header (the planner's, or a card's) starts a hands-free conversation with that chat. Hadron listens, sends what the user says as their message when they pause (1.2 seconds, or 2.5 seconds when it sounds unfinished, such as ending on "and" or "so"; the orb shows "Sending…" just before, and speaking again carries the same message on), speaks the reply in full and listens again. The microphone stays open while it waits, so the user can add to what they said. The user can talk over Hadron to interrupt it; on a Mac whose audio devices cannot cancel echo, talking over Hadron still works with headphones, and on speakers when the user speaks clearly louder than Hadron's voice in the room (Hadron measures its own echo at the start of each reply). A floating orb shows listening, thinking and speaking; a click on it, the header button again, Esc, saying "stop" or "that's all", or five minutes without speech or reply ends it. While it runs, replies on that chat are spoken whatever the switches say, and everything else that would be spoken is held and summed up in one line at the end. When a turn is sent Hadron plays a soft tick; when the reply takes more than 3.5 seconds it says one short line ("One moment.", "Let me check."), at most once per turn. Like dictation, only the window starts a conversation: no tool opens the microphone. If the planner is not running, Hadron says so and ends the conversation.

Devices: Settings → General → Voice, and Devices in the speaker's menu, choose the microphone (dictation and conversation) and the speaker (read-aloud and conversation). Both default to the system default. voice_devices lists them by uid; voice_settings_set takes input_device and output_device (empty is the system default). A chosen device that is not connected falls back to the system default.

Voice helper: during a conversation, a small Claude session (Haiku by default; voice_settings_set helper_model sonnet) answers status questions and small talk itself, in a second or two. Turns that ask for work or give a decision ("yes", "approve", "merge", "the first one", Q-numbers) go straight to the planner; for anything else the helper replies FORWARD when it isn't a status question, and the planner then gets the user's exact words, tagged as spoken, as before. If the helper takes more than 4 seconds the turn goes to the planner. It can only read (cards, columns, questions, gates, chats, running sessions): the MCP server refuses it any other action, so it never answers a card's question or approves anything. The planner's replies are spoken directly. It starts with the conversation and stops when it ends. Each turn it gets the board, the chat the conversation is on (for a card: its id, title, column and stage), that chat's last lines, and what the user said earlier in this voice session, also on another chat: Hadron keeps that spoken log for 15 minutes within the workspace, so it carries over a switch between the planner and a card. In a card conversation, forwarded turns go to the card's session. voice_settings_set helper false sends every turn to the planner.

Which chat: a conversation stays on the chat it started on; opening another card does not move it. The orb always names it ("Planner" or the card). The waveform in another chat's header switches the conversation there, and the orb says "Now talking to …" for a moment.
