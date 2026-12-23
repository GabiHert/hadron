# Changelog

All notable changes to Hadron are listed here, newest first. Every change a user can notice adds a
line under **Unreleased** in the same commit; `make release` refuses to release with nothing there,
moves the section under the new version, and uses it as the release notes. The app embeds this file
for its "What's new" window.

## [Unreleased]

## [0.2.55] - 2026-12-23

### Added
- Remote voice: a hidden workspace's name is also replaced in the replies, approvals and file names your other workspaces send to the phone, including when it is joined with hyphens, underscores, dots or nothing, or has invisible characters in it. Nicknames, other spellings and what is inside a file are not caught.
- Remote voice: the phone app can see your workspaces and send each request to the one you choose.
- Remote voice: hide any workspace from the phone app in Settings › Remote; it is left out of the phone's list and requests for it are refused.

### Changed
- Remote requests: every workspace is shared with the phone app until you hide it, not only the one chosen at pairing.
- Remote requests: a planner that is slow to start no longer holds up requests for other workspaces.

## [0.2.54] - 2026-12-21

### Added
- The planner can answer a specific message: chat_post takes in_reply_to and reply_status, and chat_send can ask for them with reply_ref.
- Remote voice: pair Hadron with Hadron Voice in Settings › Remote and let your planner take requests from your phone, with files both ways.
- Remote requests: the planner can ask your phone to approve a sensitive step before it runs it.
- Switch between Claude Code and Codex from the planner’s menu and continue in the same workspace chat.

## [0.2.53] - 2026-12-06

### Added
- Use the same workspace commands in Claude and Codex chats, including `/harness` and `/planner -feedback`, after installing the workspace adapters.
- Choose the Codex launch profile for a card or planner to use the Codex CLI with Hadron chat, terminal, and board tools.

## [0.2.52] - 2026-12-02

### Fixed
- The microphone starts on Macs where it failed with "could not start the microphone … error -10868". Hadron now opens each microphone the way macOS's own apps do, with no audio format to agree on, and only then tries an audio engine. When no microphone starts, the message names the device and the step that failed. Talking with Hadron, dictation and the microphone test all use the same way in.
- A microphone that gives only digital silence, such as a remote-desktop or meeting app's virtual microphone with nothing connected, is skipped for the next one (the built-in microphone first). Hadron no longer sits listening to a dead input.
- The microphone test (in the speaker menu and in Settings → General) says which microphone Hadron heard, or which device and step failed.

## [0.2.51] - 2026-11-30

### Added
- The speaker menu shows the listening model's status (ready, downloading 45%, or what went wrong), and Devices has a microphone test with a live input level. While you talk with Hadron, the orb says "No sound from the microphone" after five seconds of pure silence.
- See where the memory goes. Each card shows the memory its session uses, counting claude and everything it started: tests, builds, headless browsers, ffmpeg. A heavy card turns amber. macOS counts all of this under Hadron, which is why Hadron can look like it uses tens of gigabytes; Hadron itself is usually around 100 MB.
- A memory meter in the top bar opens the Memory popover: Hadron itself, every card largest first, planners and free sessions, other apps, and what's still available. It turns amber or red when macOS reports memory pressure. "Show memory" in the command palette opens it too.
- Processes a session left running, such as a detached demo app or a server whose session ended, are traced back to their card and listed under "Left running" with a Stop button. Stop asks once more, then ends that one process. Hadron never stops them on its own.
- Cards have a priority: High, Normal or Low. Set it in the card panel, in the Memory popover or from the command palette; high and low cards show a small ↑ or ↓. A high card never sleeps on its own. A low one sleeps after 10 idle minutes and goes first when the Mac is short of memory. The card's chat says who changed it.
- MCP tools memory_status and process_stop. card_create, card_update and card_field_set accept a priority (card.priority), filters can use it, and session_sleep_status shows each session's priority and memory. Card sessions cannot change a priority or stop processes.

### Changed
- When the Mac is short of memory, Hadron now puts low-priority cards to sleep first, then Done and Backlog cards, then the ones using the most memory, so fewer sessions need to sleep. It never puts a high-priority card to sleep. The planner chat says how much memory that freed.

### Fixed
- Talking with Hadron and dictation start on Macs where the microphone failed with "could not start the microphone … error -10875", such as Macs with virtual audio drivers from meeting or remote-desktop apps. If the chosen microphone won't start, Hadron uses the built-in one (then any other), and when none starts the message names the microphone that failed.
- Hadron no longer opens the microphone with nothing to understand you. When its listening model is missing, still downloading or damaged, the orb shows the download's progress instead, or "Couldn't download the listening model" with the reason (for example, the network blocks the host) and Try again. Downloads are checked against a pinned size and checksum, retried and resumed; a damaged file is deleted, never used.

## [0.2.50] - 2026-11-29

### Fixed
- Talking with Hadron works again with Bluetooth headphones such as AirPods and with virtual audio devices. It no longer stops at once with "no echo cancellation … error -10875". With headphones, Hadron no longer uses echo cancellation (nothing it says reaches the mic), so they also stay out of call mode. When echo cancellation can't start, Hadron quietly takes turns instead.

### Changed
- The talk orb always shows who you're talking to, "Planner" or the card's name, even while it waits for you. Opening a card doesn't move the conversation; the waveform in a card's header switches to that card, and the orb says "Now talking to billing-fix" for a moment.
- After you switch a conversation between the planner and a card, the quick-answer helper still remembers what you said earlier, so "as I said before" works. On a card it also knows the card's title, column and stage.

## [0.2.49] - 2026-11-29

### Added
- Every message Hadron types into a card's session now ends with a one-line reminder of where to answer: "(Hadron: reply with card_report, ask with question_ask; the user reads the card chat, not this terminal.)". Lines typed into the planner end with the channel to reply on, such as "(Hadron: reply with chat_post on channel card:ACME-508; …)". This keeps replies in the chat after a session compacts. Both lines can be edited in Settings → Harness, and a blank one turns them off. Keys, text sent without Enter, menu answers and slash commands get no footer, and it is never added twice.
- Talk with Hadron: the waveform button in a chat header starts a hands-free conversation. Speak, pause, and Hadron sends it and reads the reply aloud, then listens again; talk over it to interrupt. A floating orb shows when it listens, thinks and speaks; tap it, press Esc or say "stop" to end.
- The conversation orb is a live hadron: three glowing quarks in a fluid bag, joined by strands of light. It breathes while it waits, stretches and lights up with your voice, churns while Hadron thinks, and pulses with Hadron's voice. It's light on the Mac, pauses when Hadron is hidden, and holds still when Reduce motion is on.
- When you talk with Hadron, quick questions about the board ("what's blocked?", "how is the billing card doing?") and small talk are answered in a second or two by a small, fast helper. Anything that needs work or a decision still goes to the planner in your exact words; the helper only reads and never answers a card's question for you. Turn it off or pick its model in Settings → General → Voice.
- You can talk over Hadron to interrupt it on every Mac: with headphones it just works, and on speakers Hadron listens for a voice clearly louder than its own when the Mac can't cancel its echo. Hadron also tries harder to start echo cancellation on Macs with extra audio devices.
- Talking with Hadron waits for you to finish your thought: a short pause no longer sends half a sentence. When what you said sounds unfinished (it ends on "and", "so" or "uh"), Hadron waits longer, and just before it sends, the orb shows "Sending…" so you can keep talking and add to the same message.
- Hadron can speak. Turn it on with the speaker in the planner chat's header: it reads a card's question, a card waiting for your go, the planner's replies, blocked cards and finished cards (several at once become one line). It starts speaking at once with your Mac's voice, and fetches its own voices by itself the first time; there is nothing to set up.
- The speaker's menu has everything else: a voice (Aria, Bella, Nova, Theo, Adam, George or your Mac's voice, each with a sample), what to read aloud, when (always, when Hadron isn't in front, or only when you ask), mute for an hour or until tomorrow, and quiet hours. While Hadron speaks, the speaker shows a level meter, and a click stops it.
- Every chat message has a speak button that reads it aloud now, and stops it when pressed again.
- When you talk with Hadron, a soft tick says your words were sent, and if the answer takes more than a few seconds Hadron says "One moment." (once), so you're never left wondering in silence.
- When you talk with Hadron, the planner knows you are speaking and answers for the ear: a sentence or two, no lists, codes or links, and a quick "checking" line first when the answer takes work.
- Dictation and talking send only your words: music or a song in the background, sounds such as laughter, filler like "uh", a stray dash at the start, and a phrase the speech model repeated in a loop are left out.
- Choose the microphone and the speaker Hadron uses, in Settings → General → Voice or under Devices in the speaker's menu. Both start on System default, the list updates as you plug devices in or out, and when the one you chose isn't connected Hadron uses the system default until it's back.
- Dictation: hold the mic button in any chat, or hold ⌥Space while typing, and what you say goes into the message for you to send. It runs on this Mac and gets ready by itself the first time. Hadron stops talking while you dictate and listens only while you hold.

### Fixed
- The newest message in a chat no longer hides behind the message box. After a chat panel was collapsed and expanded, or folded and unfolded because the window was too narrow, Hadron stopped measuring the message box. The space it keeps under the newest line shrank to nothing, so the last lines sat under the box even when scrolled to the end.
- The speaker button and its arrow in a chat header line up as one button, the same height as the buttons beside it.
- The "…" menus at the top of the planner and of a card open fully inside the window instead of being cut off at the panel's edge.
- Hadron stops asking again and again for access to your Documents folder and microphone. After this update it asks one last time, then keeps your answer across updates.

## [0.2.48] - 2026-11-28

### Fixed
- A quick ⌘Q tap no longer closes Hadron. The "Hold ⌘Q to quit" hint showed, then Hadron crashed (it looked like a quit, and the running sessions restarted on the next launch). Now a tap only shows the hint, holding ⌘Q quits, and Quit from the menu or the Dock asks first. The guard can also no longer stay open after a quit that did not happen or a cancelled logout. Every quit decision is written to Hadron's log, and a crash leaves its report in logs/crash.log.

## [0.2.47] - 2026-11-28

### Fixed
- Right-clicking a workspace tab opens its full menu (rename, move, archive or delete, restore) as a proper menu under the tab, kept inside the window. It no longer shows as a cut-off box over the panel below. Esc, a click outside or resizing the window closes it, and the tab's name is no longer selected.

## [0.2.46] - 2026-11-28

### Fixed
- The board scrolls left and right again with the pointer over a full column: a sideways trackpad swipe or shift and the mouse wheel moves the board, a diagonal swipe moves both the board and the column, and up and down still scrolls the column.

## [0.2.45] - 2026-11-28

### Fixed
- Idle sessions sleep again. Claude Code now draws its empty prompt with a no-break space, and Hadron read every idle session as "not at Claude's prompt", so neither the idle sleeper nor the memory guard could put one to sleep. The same check also lets a woken session get its message and a restored session get its "continue" nudge.
- The memory guard's "could put no session to sleep" warning shows once per stretch of memory pressure instead of every few minutes, and lists what keeps each session awake (working, waiting for an answer, running a test or build) instead of calling them all busy.
- Hadron no longer puts sessions you are using to sleep. The memory guard took any session quiet for two minutes. Now neither the guard nor the idle timer touches the card open in the card panel, a session typed into in the last 15 minutes, or one that still owes work stopping claude would kill: a background shell or agent, a scheduled prompt or a /loop wakeup. The guard waits for 30 minutes of quiet and takes Done and Backlog cards first. Every sleep is written to Hadron's log with what triggered it, even with debug logging off.

## [0.2.44] - 2026-11-24

### Fixed
- A board column with more cards than fit scrolls instead of squeezing its cards: each card keeps its full height, the list scrolls with the trackpad, wheel or keys, and dragging a card near the top or bottom of a column scrolls it.

## [0.2.43] - 2026-11-21

### Added
- Claude Code's own menus in a card's Terminal become questions on the card: an MCP server approval, trust this folder, a tool permission prompt, an AskUserQuestion (one choice or several), the plan approval, or a list such as /model. The card moves to Needs you and the planner hears about it. The question shows the menu's text and rows, marks the highlighted (or ticked) row, and takes your own words when the menu has a row to type into.
- Answering such a question, from the card chat or by the planner, presses the menu's keys in the Terminal and checks that it closed, trying once more if not; a failure is reported in the card chat and to the planner. Answer the menu in the Terminal instead and the question closes by itself. The same menu never asks twice.
- MCP tools session_menu (read the menu open on a card's terminal) and session_menu_answer (answer it by row, text or Esc).

### Fixed
- An MCP server approval no longer looks like Claude's input box, so a session showing one does not count as ready for a message or for sleep.

## [0.2.42] - 2026-11-21

### Added
- Idle card sessions go to sleep to save memory. After 30 minutes idle (Settings → General; 10 minutes to 2 hours, or never), Hadron stops the session's claude process and the card says asleep. Any message to it (from the planner, an answer to its question, a key in its Terminal) wakes it first by resuming the same conversation, then delivers the message once. A session that is working, has a question open, shows a dialog, or has a test or build still running under it stays awake. The planner never sleeps.
- Memory guard: when macOS reports memory pressure, Hadron puts the longest-idle sessions to sleep, one at a time, until it eases, and says which in the planner chat. It never stops a working session; if every session is busy it only warns. Turn it off in Settings → General.
- MCP tools session_sleep, session_wake and session_sleep_status; session_status reports asleep and how long a session has been idle.

## [0.2.41] - 2026-11-20

### Fixed
- A folded card panel is a plain strip with a straight edge, like the planner's, instead of a tall rounded bar.
- The open card panel meets the board with one thin divider, like the planner, instead of a white bar that covered the panel's left edge.

## [0.2.40] - 2026-11-20

### Changed
- A long chat shows its newest 200 messages; "Show earlier messages" at the top loads 200 more each time. A question still waiting for an answer shows even when it is older than that.

### Fixed
- Hadron uses much less memory with many sessions running. Reading a session's screen no longer rebuilds its whole history, each session's terminal model keeps a smaller buffer, and long chats are no longer read and drawn in full on every new message.

## [0.2.39] - 2026-11-20

### Added
- The planner and card chats are resizable: drag a chat's inner edge to make it wider or narrower, on the board and the dashboard. Hadron remembers each chat's width; double-click the edge to go back to the default. With the keyboard, focus the edge and use ← and → (⇧ for bigger steps), Home, End, and ↩ to reset.

### Fixed
- Making the window small no longer hides both chats. They shrink first; then only the card panel folds to its rail, and a message says to click the rail to open it (the planner folds instead). The collapse buttons work as before.
- After Hadron restarts, the "Continue where you left off" message to a session that was working is sent, not left typed in its message box. Hadron now waits for Claude to finish drawing, checks that the message left the box, and presses Enter again if it didn't.

## [0.2.38] - 2026-11-19

### Fixed
- A long stage or field value no longer sticks out of its card or scrolls the card's text sideways. Chips, keys and assignees that don't fit end in "…" and show the full text when you hover. The same goes for cards in dashboard groups and for collapsed columns.

## [0.2.37] - 2026-11-19

### Added
- A Glass transparency slider in Settings, Appearance, under Glass chats: it makes the chats, their header and message box, the top bar and the tutorial more or less see-through, and previews while you drag. The glass is now more see-through by default; the blur stays, and the slider stops short of clear so text keeps its contrast. Reduce transparency still keeps it solid.
- The top bar is glass, like Safari's toolbar: a frosted, translucent bar the chats scroll beneath, blurred. It follows the Glass chats setting and turns solid with macOS Reduce transparency.
- Sessions that were busy on a task when Hadron quit, updated or crashed are asked to continue once they are back ("Hadron restarted while you were working. Continue where you left off."). Idle sessions are left alone, and the planner hears which cards were asked. Settings → General has a switch for it under "Resume running sessions", on by default.

### Fixed
- The message box of a card is one line tall when empty: its hint is shorter ("Via the planner, tagged …") and ends in "…" in a narrow panel instead of wrapping onto a cut-off second line.
- A long notice in a chat (a routine, rule or system line) is a rounded card as wide as a message, showing three lines with "Show more", instead of a stretched oval. Short notices stay small pills.
- A workspace tab's menu is a small popover under its tab again, instead of a strip across the whole window. Archived workspaces to restore have their own labelled section in it.
- Renaming a workspace tab no longer scrolls the top bar, so the window buttons and the other tabs stay in place.
- With glass chats, the newest message is always fully above the message box, also when the box grows, a widget grows or the window resizes.
- Settings in a short window: the section list scrolls on its own inside the dialog, and keeps the selected section in view.

## [0.2.36] - 2026-11-18

### Added
- A short animated tutorial for new users: on the first launch, fifteen short steps in four chapters (Basics, Working with the planner, Automate, MCP) dim the app and spotlight the real parts of Hadron, gliding from one to the next with a small animation for each. Skip it any time; ← and → move, Esc closes, and the chapter chips jump ahead.
- The tutorial covers workspaces, the board and Needs you, making a card, Chat and Terminal, the planner, questions, live widgets, the dashboard, integrations and routines, and most of all MCP: every action in Hadron is an MCP tool, so any Claude session can drive your board, with your server's real address and how to connect Claude Code.
- It ends by handing you to the planner: you don't have to set Hadron up by hand. "Ask the planner" puts a ready prompt in the planner's message box for you to edit and send, and three example prompts fill it with one click.
- Sounds bring the tour to life: a glide as the spotlight moves and a tick between steps, a short sting when each chapter starts (the four share a motif), and every animation has its own small sound: a card sliding and landing, a message sending and a reply arriving, a question popping up and an answer chosen, a widget sparkling in, a routine's clock, items cascading in from an integration, an MCP tool call chirping. The ending plays a flourish as the planner's work appears, and a gentle chime closes the tour. Buttons click softly under the pointer, and a very quiet ambient pad plays underneath (its own switch on the caption). Everything follows Settings → Sounds (off means silent, and its volume), nothing is louder than the needs-you chime, the caption's mute silences it all and is remembered, and with Reduce motion the animations' sounds are left out.
- Where a part isn't on screen yet (an empty board, a collapsed panel, Settings closed), the tutorial shows an animated preview instead, with sample data only; it never creates cards or workspaces.
- Replay the tutorial any time, from the start or at a chapter: Help → Show the Tutorial, ⌘K ("Show the tutorial", "Tutorial: MCP" and so on), or Settings → General. It follows your theme and the glass look, and uses fades instead of movement when macOS Reduce motion is on.
- MCP: `tutorial_show {chapter?}` starts the tutorial, so the planner can offer it, and `sound_play` plays Hadron's sounds the way the app does.

### Changed
- ⌘Q no longer quits Hadron at once: hold it for a second, as in Chrome. A quick tap only shows "Hold ⌘Q to quit" with a ring that fills while you hold, and letting go early cancels it.
- Quit from the Hadron menu or the Dock asks first, and says how many sessions are running and whether they resume.
- Settings → General has a "Guard against quitting by accident" switch, on by default. Updates, and macOS logging out or shutting down, still quit without asking.

### Fixed
- The new-workspace "+" button in the top bar no longer sits against the macOS window buttons; it has clear space after them, and moves back to the edge in full screen.

## [0.2.35] - 2026-11-17

### Added
- Glass chats: the planner panel and the card panel (on the board and the dashboard) are one frosted-glass surface from header to composer. The header and the message box float over the conversation, which scrolls beneath them, and messages float on the glass as rounded bubbles: yours on the right in the accent tint, the planner's, reports, widgets, questions and events on the left or in the middle.
- The Chat/Terminal switch and the Conversation/Links/Context tabs are glass pills with the selected one raised; the icon buttons, chips, model picker, message box and Send button are glass too.
- Settings → Appearance has a "Glass chats" switch, on by default. When macOS Reduce transparency is on, the chats keep their bubbles on solid surfaces.
- Every theme has glass colours (glass, glass-border, bubble, bubble-me), and the theme editor sets them with an opacity slider. Custom themes get them from their own colours.

## [0.2.34] - 2026-11-17

### Added
- Share feedback with everyone: each note in Settings → Feedback has "Send to GitHub…", which shows the title and body for you to check and edit first, then posts it as a public issue on GabiHert/hadron. Folder paths, your user name and host name are taken out unless you keep them, and diagnostics stay on your Mac.
- With no token, Send to GitHub opens a filled-in issue in your browser; save a fine-grained token with Issues: write (kept in your keychain) to send directly. A sent note shows "On GitHub" and is not sent twice.
- Words to keep private: list client, project or people names in Settings → Feedback, and a note that contains one is blocked from sending. The list stays on your Mac.
- An "All users" tab in Settings → Feedback lists everyone's open feedback with its kind, version and link, refreshed when you open it and every few hours, and imports any of it as a note of your own.
- MCP tools `feedback_send`, `feedback_list_shared`, `feedback_import_shared`, `feedback_sharing_get`, `feedback_sharing_set` and `set_feedback_token`.
- A built-in widget kit: every widget can use ready classes for tables, stat tiles, badges, bars and meters, checklists, key-value lists, callouts and a two-column compare, and they match your colour theme. `hadron_guide widgets` shows an example of each.
- `theme_tokens`, an MCP tool that returns the current theme's colours and fonts, for light or dark.
- macOS notifications: Hadron shows a banner when a card needs you (a question or a gate), when a card reports done or blocked, and when the planner replies while Hadron is in the background. Nothing shows for the card you are already looking at.
- Clicking a notification brings Hadron to the front and opens that card, or the planner chat.
- Settings → Notifications: switch each kind on or off, mute a workspace, choose no sound, the macOS sound or Hadron's chimes, and send a test. It shows whether macOS allows Hadron's notifications, with a button to open Notification Settings when it doesn't.
- MCP: `notify` now posts a real macOS notification and takes `card` (opened on click) and `sound`; rule notify actions and integrations post them too. New tools `notifications_settings_get`, `notifications_settings_set`, `notifications_test` and `notifications_open_system_settings`, and the `notifications` topic in `hadron_guide`.

### Changed
- "Open as GitHub issue" on a feedback note is replaced by "Send to GitHub…", which checks the text first.
- Sessions and the planner are taught to build widgets from the kit and the theme colours only, and to keep them narrow enough for a card's chat.

### Fixed
- Widgets in chat no longer show a white box with nearly invisible text in a dark theme: the frame now takes the app's colours, background and font, and follows a theme switch live.
- Wide tables in widgets wrap their cells and scroll sideways instead of being cut off on the right, and a widget's frame is now exactly as tall as its content.

## [0.2.33] - 2026-11-17

### Added
- Card groups on the dashboard: a new block for the cards you are working on. Each card shows its nickname and key, column, stage, whether it is working, idle or waiting, a "needs you" badge, and its last report or chat line, all kept up to date.
- Click a card in a group to open its chat in the card panel next to the dashboard. You can read, reply and answer its questions without going back to the board.
- Drag a card from one group to another to move it, hold ⌥ to copy it, or drop it on a row to reorder. Groups never move a card's board column.
- Add cards with the group's "Add cards" picker, or from a card's menu with "Watch in group…", which can also start a new group. Rename any dashboard block with its pencil button or a double-click on its title.
- On the keyboard, a group's rows take ↩ to open, ↑ ↓ to step, ⌥↑ ⌥↓ to reorder, ⌫ to remove and m for the move and copy menu.
- Archiving or deleting a card takes it out of every group.
- MCP tools for the planner: `card_group_create`, `card_group_list`, `card_group_add`, `card_group_remove` and `card_group_move`, described in the `dashboard` topic of `hadron_guide`.

## [0.2.32] - 2026-11-16

### Added
- A Sessions space, next to Board and Dashboard: terminals of your own that belong to no card. ⌘T opens your login shell from anywhere in Hadron (also the new Sessions menu), ⌥⌘T opens claude, and ⇧⌘N picks a folder, a name and an optional workspace tag.
- Sessions work like a terminal app: tabs and splits (⌘D right, ⇧⌘D down, ⌘W close, ⌥⌘1–9 and ⌘{ ⌘} for tabs, ⌥⌘ arrows between panes), ⌘K to clear, ⌘F to find in the scrollback, clickable links, and a tab title that follows the program running in it. Rename with a double-click and drag tabs to reorder.
- Sessions keep running in every workspace and view, and come back after Hadron restarts: a shell in the folder it was last in, claude resuming its conversation.
- "Make a card" turns a session into a card on a board without stopping it.
- MCP tools for sessions: `free_session_start`, `free_session_list`, `free_session_send`, `free_session_read_screen`, `free_session_stop`, `free_session_restart`, `free_session_update` and `free_session_to_card`, and the `sessions` topic in `hadron_guide`.

## [0.2.31] - 2026-11-15

### Changed
- Hadron uses much less memory with many sessions open: a busy session's terminal now holds about 6 MB instead of 50 MB, and a quiet one starts smaller. `session_read_screen` with scrollback still returns the lines that scrolled off.
- Less work in the background: terminal output is sent to the window only for a terminal you have open, change events are merged into one every 100 ms, and the board, chat and session status reload only for changes that affect them, in the workspace they happened in.

### Fixed
- A restarted session no longer keeps the old session's output in memory for as long as Hadron runs.

## [0.2.30] - 2026-11-11

### Added
- Rename a workspace in place: double-click its tab, or press E on a focused tab (⇧⌘W), then Enter to save or Esc to cancel.
- Reorder workspaces by dragging their tabs, or with ⌥← and ⌥→ on a focused tab. The order is kept across restarts.
- Archive or delete a workspace from its tab's right-click menu or with ⌫ on a focused tab. The dialog says what goes with it (cards, sessions, chats, questions), offers Archive instead, stops its running sessions, and never touches files in its folder. Archived workspaces can be restored from the same menu.

### Changed
- The last workspace can no longer be archived or deleted, and archiving or deleting the active workspace switches to the next one first.

## [0.2.29] - 2026-11-10

### Added
- New workspace: a Choose… button next to the root folder opens the Finder folder picker (you can make a new folder there too). It starts at the path you typed, and typing a path still works.

## [0.2.28] - 2026-11-10

### Fixed
- Opening a card shows its newest messages again, instead of sometimes starting at the top of the conversation. The chat keeps following new messages while you are at the bottom, and stays put while you read further up.

## [0.2.27] - 2026-11-10

### Fixed
- Text sent to a session right after it starts or restarts (by the planner or a tool) is no longer lost: Hadron waits for Claude's prompt before typing it, and says so with an error, typing nothing, if the prompt does not show within 20 seconds.

## [0.2.26] - 2026-11-10

### Added
- Colour themes: Settings → Appearance has six new themes (Nucleus, Deep Space, Aurora, Ember, Synthwave and High Contrast) beside Classic light and dark. Follow macOS with one theme for light and one for dark, or always use one. Widgets and terminals follow the theme.
- Make your own theme: duplicate any theme, change its colours with a live preview (or try it on the whole app), then save, rename, export or delete it.
- Import a VS Code colour theme (.json, comments allowed): its editor, button and terminal colours carry over and Hadron fills in the tag colours.
- ⌘K lists "Switch theme" for every theme, and the planner can list, switch, import and delete themes.

## [0.2.25] - 2026-11-10

### Fixed
- An answered question now reaches the card that asked it: the answer is typed into its session as "[· answer] Q-NN: …", whether you answered in the app or the planner answered or relayed it. Before, an idle card never got the answer and waited until someone typed it in by hand. If the card's session is not running, its chat says the answer was not delivered.

## [0.2.24] - 2026-11-10

### Added
- Sounds: a short rising chime when a card moves into Needs you (a question, a gate, or you moved it there) and a soft low note when it moves out, for every workspace and also while the window is hidden. Several cards at once play one sound. Settings → Sounds switches them off, sets the volume, plays each one, and mutes the current workspace. The planner can change them too.

## [0.2.23] - 2026-11-10

### Added
- Card tags have colours. Each value of a field (such as a Jira status), each stage and each model gets a steady colour of its own, and you can pick another from the card panel's tags or in Settings → Tags. Colour a key prefix (such as ACME) to tell projects apart, or switch automatic colours off for a field to keep it grey. The planner can set colours too. Colours follow the theme, so they read well in light and dark.
- The card's stage now shows as a tag on the card face.

### Fixed
- ↩ on a button in the card or planner panel (such as Resume) presses that button instead of jumping to the message box.

## [0.2.22] - 2026-11-10

### Changed
- New typography: Inter Tight for the interface and headings and Unbounded for the Hadron wordmark replace the serif titles and IBM Plex Sans. The terminal and code keep IBM Plex Mono.

## [0.2.21] - 2026-11-10

### Added
- Integrations can fill the board with cards: switch on "Create cards from new items" for an integration in Settings → Integrations, pick the column (Backlog by default) and how many cards a run may add. Each new item becomes a card linked to it, without starting a session, and an item never comes back as a new card, even after you archive its card.
- The Jira starter can create cards for the open sprint's issues (without Cancelled ones); change the search in its settings.
- An integration's code can create a card with host.card.create, once its manifest asks for the card.create permission.

## [0.2.20] - 2026-11-10

### Added
- Routines: in Settings → Routines, have Hadron send a prompt to the planner or a card on a schedule, such as weekdays at 09:00, every day at a time, every N minutes or hours, or a cron spec. A stopped session is started and gets the prompt once Claude is ready. Pause, run now, edit or delete each one, and see its next run and how the last one went. A run missed while Hadron was closed runs once when it opens, unless you turn that off. The planner can manage routines too.

## [0.2.19] - 2026-11-10

### Added
- Collapse a board column to a thin rail with the button in its header (or z on the board). The rail shows the column's name and card count, marks the cards that arrived since you collapsed it, and turns red when a card in it waits on you. Click the rail, or press z or ↩ on it, to expand it again; a collapsed column stays collapsed after a restart. You can drop a card on a rail, and ⌘K has "Expand every collapsed column".

## [0.2.18] - 2026-11-09

### Added
- Settings → Keyboard lists every keyboard shortcut, grouped by where it works, with a search box. Choose Change and press new keys to rebind one; Hadron warns when the keys are taken (and can move them over), refuses macOS's own shortcuts, and resets one or all to the defaults. The planner can change them too, through the keys.bindings setting.
- Hadron works with no mouse. Move between the planner, the board and the card panel with ⌘[ and ⌘] (or ⇧⌘P, ⇧⌘B, ⇧⌘C), switch workspaces with ⌘1–⌘9, collapse panels with ⌥⌘← and ⌥⌘→, switch Chat ⇄ Terminal with ⌘J, full screen with ⇧⌘F and Board ⇄ Dashboard with ⌘D. A focus ring shows where you are.
- On the board, arrows or h j k l move between cards, ↩ opens a card at its message box, ⌥ arrows move the card, n adds a card in that column, s starts, x stops, r restarts and ⌫ archives (asking first), e edits, m changes the model, / searches, and g then a column's number or letter jumps to it.
- In a chat, i writes a message, j and k move between messages, ↩ opens a widget's menu or a question, and Esc steps back. On a question, 1–9 pick an option, n jumps to Notes and ⌘↩ answers; ⇧⌘A and ⇧⌘X approve or reject an approval after a confirm.
- A focused terminal keeps every key for Claude Code except Hadron's ⌘ shortcuts; ⌘Esc leaves the terminal.
- Zoom with ⌘= or ⌘+, ⌘- and ⌘0 (70% to 200%), terminals included. The zoom is kept, and is also in Settings → Appearance and the View menu.
- Press ? (or ⌘/) for a sheet of every shortcut. Tooltips and the new View, Go and Card menus show the shortcuts too.

### Changed
- The command palette (⌘K) lists every command with its shortcut, Go to card, Switch workspace and each Settings section, with your recent picks first.
- Dialogs keep Tab inside them, close with Esc, and put the focus back where it was. Menus close with Esc. Settings sections can be walked with ↑ and ↓.

## [0.2.17] - 2026-11-09

### Added
- A widget's "⋯" menu (it shows when you hover the widget or Tab to it) opens the widget full screen, copies its HTML, or adds it to the dashboard. Esc closes the menu and the full-screen view.
- Widgets without scripts now size themselves: a diagram fits its drawing, and other widgets get a fitting height with a "Show more" link.
- The built-in planner and session instructions now encourage widgets to explain things (comparison tables, before/after, diagrams, timelines, charts, plan checklists, status boards), and the widgets guide has new examples to copy.

### Changed
- Chat widgets no longer show a "Pin to dashboard" button: adding one to the dashboard is in the widget's menu, and the planner does it only when you ask.
- Chat widgets look like part of the conversation: a small caption instead of a title bar (no bar when untitled), bubble width, and the full chat width for diagrams.

## [0.2.16] - 2026-11-09

### Fixed
- Widgets in a long chat showed as an empty line: the scrolling chat log shrank them to their border. Messages and widgets in the log now keep their full height.

## [0.2.15] - 2026-11-09

### Added
- In the card chat and the planner chat, typing `/` at the start opens the session's slash commands: Claude Code's own, the project's and yours in `.claude/commands`, and skills, with descriptions. Arrows, Enter or Tab pick; Esc closes.
- A chat message that starts with `/` (such as `/compact`) goes straight to that session's terminal, not to the planner, and shows in the chat as a "you → terminal" line. If the session is not running, the chat says so and offers Start. Start with `//` to send a literal slash message to the planner.
- Typing `@` in a chat opens the workspace's cards, `@planner`, and the files and folders of the card's folder (or the planner's), ranked as you type. Picking a file inserts `@path`, which Claude Code reads.

## [0.2.14] - 2026-11-09

### Added
- Chat messages, reports, questions and text blocks on the dashboard are shown as Markdown: tables (scrolling sideways when wide), lists, headings, quotes, task lists, code with a Copy button, and links that open in your browser.
- Attach images and PDFs to a chat message: paste, drop or use the clip button. Each shows as a chip before you send, the message carries its path for the session, and the conversation shows a thumbnail.
- In the terminal, paste an image (Cmd+V) or drop files to type their paths, the way Claude Code attaches images, or use the new Attach button. Ctrl+V still goes to Claude Code.
- An "Option as Meta" switch above the terminal, for Claude Code's Option shortcuts.

### Fixed
- Keys typed fast in the terminal could reach Claude Code out of order, garbling commands such as `/model`. Each keystroke now waits for the one before it.
- Shift+Enter in the terminal adds a new line in Claude Code instead of sending the message.
- Ctrl+K, Ctrl+N and Esc in the terminal always go to Claude Code, never to Hadron's shortcuts. Cmd+K and Cmd+N still work there.

## [0.2.13] - 2026-11-09

### Fixed

- After Hadron crashed, a Claude Code process it had started could still be running, and restoring that session started a second process on the same conversation. At startup Hadron now stops such leftover processes (only ones whose command line is that session's) before it restores sessions.

## [0.2.12] - 2026-11-09

### Fixed
- Opening Hadron a second time, or building it while it runs, no longer marks the running app's sessions as stopped. Only the first instance opens the database and reconciles sessions, and a session whose process is still alive is never marked exited.
- Integrations that run a command-line tool (such as gh from Homebrew) failed inside the installed app with "executable file not found in $PATH": the tool is now found on your login shell's PATH.

## [0.2.11] - 2026-11-09

### Added

- Every action can be done over MCP, including the user-only ones. The new setting `mcp.user_actions` (Settings, MCP server) chooses who may call them: `external` (default) lets your own MCP clients, `all` also the planner and card sessions, `off` only the app. Each such call is written to the config history with the actor. New action `planner_keys` presses keys in the planner's terminal.

## [0.2.10] - 2026-11-09

### Added
- Cards and the planner can run in their own folder, so you can adopt a conversation from any folder: pick a folder or "All folders" when you bring in a session, and set a card's folder when you create it or from its menu.

## [0.2.9] - 2026-11-09

### Changed

- A script-defined dashboard query can declare `timeout_s` (1 to 180 seconds, default 10) under `ops.queries.<name>` in its manifest, so a query that pages through a large API has time to finish; a run that times out keeps the last good data and shows the error.

### Fixed
- The planner panel title was cut to "P..." when the panel was narrow. "Planner" now always fits: the Chat and Terminal switch drops its icons, and the buttons wrap to a second row when there is still no room.

## [0.2.8] - 2026-11-09

### Added
- A calendar layout for heatmap blocks: a contributions-style grid with one square per day, weeks as columns, month labels, a five-step colour scale and a Less/More legend. It is chosen automatically when every group is a date (`YYYY-MM-DD`), or set with `layout: "calendar"`, with `weeks` (default 26) and `unit` options and a total line such as "42 deploys in the last 26 weeks".
- Integrations can define their own dashboard queries (`ops.queries`), such as a repository's successful workflow runs per day. The data is fetched in the background and cached, so the dashboard never waits for the network; it shows how old the data is, and the error of the last refresh next to the last good data.

## [0.2.7] - 2026-11-09

### Changed
- ⌘W and the window's close button now hide Hadron instead of quitting it, so your sessions keep running. Click Hadron in the Dock to bring it back. ⌘Q still quits.

## [0.2.6] - 2026-11-09

### Changed
- Clicking a card (on the board, in the dashboard, or from the command palette) opens the card panel again if you had collapsed it. Background refreshes still leave it collapsed.

## [0.2.5] - 2026-11-09

### Added
- Running sessions come back after Hadron restarts, updates or crashes: the planner first, then the cards, one second apart, each resuming its conversation. A session you stopped yourself, or ended with /exit, stays stopped. Turn it off in Settings, General. Settings, Updates tells you how many sessions will resume before you install.

## [0.2.4] - 2026-11-09

### Fixed
- Starting or restarting a session no longer fails with "No conversation found with session ID" when the previous run never got as far as a first message. Hadron resumes a conversation only when it exists, and otherwise starts it again under the same id. Bringing in a conversation that has no transcript now says where it looked.

## [0.2.3] - 2026-11-09

### Fixed
- The collapse button of the card panel (the right-hand chat panel) did nothing while a card was open. It now collapses and stays collapsed.

## [0.2.2] - 2026-11-09

### Added
- Settings, Planner (per workspace): choose the planner's launch profile (with the exact command and arguments it will run shown), its policy (with a one-line explanation of each and "inherit the global policy"), its model, whether it starts when Hadron opens, and adopt a conversation, start, restart or stop it. "Bring in a session" and "Adopt planner conversation" offer a launch profile too.
- `planner_stop` stops the planner's session.

### Fixed
- Importing a large planner folder could freeze the whole app, including every MCP call. The import now reads the folder without holding any database lock, writes in one short transaction, stops at a time budget (`timeout_seconds`, default 120), and logs its progress when debug logging is on. A slow or stuck write no longer blocks reads: the database uses a small connection pool, and the call log never delays an answer.

## [0.2.1] - 2026-11-09

### Fixed
- Adopted sessions and the planner can now start with a launch profile, so arguments such as `--dangerously-skip-permissions`, the model and the environment apply when they resume. `session_adopt` and `planner_adopt` take `launch_profile`, and `planner_set_profile` sets the planner's. The model setting is no longer passed twice when a profile's arguments also name one.

## [0.2.0] - 2026-11-09

### Added
- Bring in a Claude Code conversation you started elsewhere: New session, "Bring in a session", and "Adopt planner conversation" in the planner menu. Hadron resumes it with its prompt and tools attached and can type a short handoff message.
- Import a planner run folder into cards, messages, questions and gates, with a dry run first (Settings, Import).
- Debug logging and diagnostics (Settings, Diagnostics): switch on detailed logs, tail them, and copy a diagnostics report. Secrets and message text are never logged.
- A feedback inbox: the Feedback button, the planner's "feedback: ..." shortcut, and Settings, Feedback with "Open as GitHub issue".
- A built-in Hadron harness. Every session now starts from instructions that teach it the board, chat, questions, reports and widgets, with your workspace prompt, the launch profile's prompt and the card's prompt added on top (Settings, Harness shows them composed). Sessions can call `hadron_guide` to read how any part of Hadron works.
- A model per card: pick Opus, Sonnet, Haiku or any model id on a card, on a launch profile, or as the workspace default, and set the planner's. A running session is switched with `/model`. Settings, Models edits the list.
- Planner policy per workspace, with the global policy as the fallback, and a new `user_only` policy: the planner answers and clears nothing itself and only relays what you said in chat.
- The planner can relay your answer from chat (`question_answer` with `on_behalf_of`), and `gate_withdraw` takes back a gate that no longer applies.
- The `no_report_for` rule trigger fires when a running session goes quiet, with the last report in the message.
- Questions can say what the session does meanwhile, and approvals say whether they can be undone (yes, no or partly), how, and show the command with its language.
- Two workspaces can use the same root folder; their card worktrees no longer collide.
- This changelog, and a "What's new" window: after an update, from the Help menu, and from Settings, Updates. The update-available pill in the header shows the highlights.

### Changed
- The header no longer shows the Hadron name, mark or version. The version is in the Settings title and in Settings, Updates.
- Notices Hadron types into the planner now carry a middle dot that nothing a user, session or rule types can contain: `[KEY nick · report]`, `[KEY nick · answer]`, `[rule · name]`. A line without the dot is you typing.
- Every Claude session is launched with a conversation id Hadron stores, so a restart always resumes the same conversation.
- A card session can read only its own screen and status; the planner drives card sessions but not itself.
- A card session can set its own stage, custom fields and linked-item fields, and nothing else on the card.
- Moving a waiting card by hand keeps its return column true.
- Settings, Prompts is now Settings, Harness: the workspace prompt defaults to empty, and the built-in harness sits underneath it.

## [0.1.0] - 2026-11-08

### Added
- The first release: workspaces with a board of columns, where every card is a Claude Code session and one planner per workspace is the session you talk to.
- Chat with the planner and per card, questions with options and notes, approvals, gates, reports, and widgets in a sandboxed frame.
- Fields, filters and rules with a dry run; integrations written as sandboxed scripts; a dashboard of blocks.
- An MCP server with one tool per action, so any Claude can drive Hadron.
- Config history with revert, git worktrees per card, and self-update from GitHub Releases.
