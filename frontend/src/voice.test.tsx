import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";
import { ChatLine } from "./components/Chat";
import { reloadVoiceSettings, resetConversationView, resetVoiceView, VoiceHelperSetting } from "./components/Voice";
import { fireConversation, fireDevices, fireMicLevel, fireVoiceModel, fireVoiceState, message, mocks, reset, state } from "./test/fakeApi";

vi.mock("./api", async () => (await import("./test/fakeApi")).apiMock);

beforeEach(() => {
  reset();
  resetVoiceView();
  resetConversationView();
});

async function app() {
  const user = userEvent.setup();
  render(<App />);
  await screen.findByRole("heading", { name: "Acme" });
  return user;
}

describe("the chat header's speaker", () => {
  it("asks once, then turns voice on and speaks at once with the Mac voice", async () => {
    const user = await app();
    await user.click(await screen.findByRole("button", { name: "Turn voice on" }));
    const intro = screen.getByRole("dialog", { name: "Turn voice on" });
    expect(intro).toHaveTextContent("Hadron will read questions and replies aloud.");
    await user.click(within(intro).getByRole("button", { name: "Turn On" }));
    expect(mocks.voice_settings_set).toHaveBeenCalledWith({ enabled: true, seen: true });
    expect(mocks.voice_test).toHaveBeenCalledWith({ engine: "say", text: "Hi, I'm Hadron. I'll read questions and replies aloud." });
    await screen.findByRole("button", { name: "Voice is on. Click to turn it off" });
    // No settings tab for voice.
    await user.click(screen.getByRole("button", { name: "Settings" }));
    expect(within(screen.getByRole("navigation", { name: "Settings sections" })).queryByRole("button", { name: "Voice" })).toBeNull();
  });

  it("shows a level meter while speaking and stops on click", async () => {
    state.voice.enabled = true;
    state.voice.seen = true;
    const user = await app();
    await screen.findByRole("button", { name: "Voice is on. Click to turn it off" });
    act(() => fireVoiceState({ speaking: true, queue: 0, current: { id: "x", text: "hi", source: "question", outcome: "spoken", started_at: "" } }));
    await user.click(screen.getByRole("button", { name: "Stop speaking" }));
    expect(mocks.voice_stop).toHaveBeenCalled();
  });

  it("opens the options: voices with samples, what to read, when, mute and quiet hours", async () => {
    state.voice.enabled = true;
    state.voice.seen = true;
    const user = await app();
    await user.click(await screen.findByRole("button", { name: "Voice options" }));
    const pop = screen.getByRole("dialog", { name: "Voice options" });
    await within(pop).findByRole("radio", { name: "Aria" });
    expect(within(pop).getByRole("status", { name: "Theo is downloading" })).toBeInTheDocument();
    await user.click(within(pop).getByRole("radio", { name: "Theo" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ voice: "theo" });
    mocks.voice_test.mockResolvedValueOnce({ id: "s", position: 1, queued: true, outcome: "spoken", engine: "say", note: "Your Mac's sound is off." });
    await user.click(within(pop).getByRole("button", { name: "Play a sample of Aria" }));
    expect(mocks.voice_test).toHaveBeenLastCalledWith({ voice: "aria", wait: true });
    await within(pop).findByText("Your Mac's sound is off.");
    await user.click(within(pop).getByRole("checkbox", { name: "Finished cards" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ events: { done: false } });
    await user.click(within(pop).getByRole("radio", { name: "Only when I ask" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ reply_mode: "on_press" });
    await user.click(within(pop).getByRole("button", { name: "For 1 hour" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ mute: "1h" });
    await user.click(within(pop).getByRole("checkbox", { name: "Quiet hours" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ quiet_hours: { enabled: true, from: "22:00", to: "08:00" } });
    // Nothing technical anywhere, beyond the one status line of the listening model.
    expect(pop.textContent?.replace(/Listening model/g, "")).not.toMatch(/kokoro|server|url|model|engine|http|MB/i);
  });
});

describe("microphone and speaker", () => {
  it("picks devices in the speaker menu, keeps the list live, and marks a chosen one that is unplugged", async () => {
    state.voice.enabled = true;
    state.voice.seen = true;
    const user = await app();
    await user.click(await screen.findByRole("button", { name: "Voice options" }));
    const pop = screen.getByRole("dialog", { name: "Voice options" });
    const speaker = await within(pop).findByRole("combobox", { name: "Speaker" });
    await within(speaker).findByRole("option", { name: "Beta Buds" });
    expect(within(speaker).getByRole("option", { name: "System default (MacBook Speakers)" })).toBeInTheDocument();
    expect(mocks.voiceDevicesWatch).toHaveBeenLastCalledWith(true);
    await user.selectOptions(speaker, "Beta Buds");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ output_device: "bt-1" });
    const mic = within(pop).getByRole("combobox", { name: "Microphone" });
    await user.selectOptions(mic, "Acme USB Mic");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ input_device: "usb-1" });
    // The buds run out of battery: the list updates, and the choice stays, marked.
    act(() => fireDevices({ inputs: state.devices.inputs, outputs: state.devices.outputs.filter((d) => d.uid !== "bt-1"), input: "usb-1", output: "bt-1" }));
    await within(speaker).findByRole("option", { name: "The chosen speaker (not connected)" });
    expect((speaker as HTMLSelectElement).value).toBe("bt-1");
    await user.selectOptions(speaker, "System default (MacBook Speakers)");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ output_device: "" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(mocks.voiceDevicesWatch).toHaveBeenLastCalledWith(false));
  });

  it("has the same two pickers in Settings, General", async () => {
    const user = await app();
    await user.click(screen.getByRole("button", { name: "Settings" }));
    await user.click(within(screen.getByRole("navigation", { name: "Settings sections" })).getByRole("button", { name: "General" }));
    const mic = await screen.findByRole("combobox", { name: "Microphone" });
    await within(mic).findByRole("option", { name: "Acme USB Mic" });
    expect(screen.getByRole("combobox", { name: "Speaker" })).toBeInTheDocument();
    await user.selectOptions(mic, "Acme USB Mic");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ input_device: "usb-1" });
    // The microphone test is here too, and reports the stage that failed.
    await user.click(screen.getByRole("button", { name: "Test microphone" }));
    expect(mocks.micTest).toHaveBeenCalled();
    act(() => fireMicLevel({ level: 0, peak: 0, sound: false, done: true, error: "could not start the microphone Acme USB Mic (capture, open): denied" }));
    expect(screen.getByText(/Acme USB Mic \(capture, open\)/)).toBeInTheDocument();
  });
});

describe("the speak button on a bubble", () => {
  it("reads the message, and stops it when pressed while it speaks", async () => {
    state.voice.enabled = true;
    const user = userEvent.setup();
    render(<ChatLine m={message({ id: "m7", text: "The build passed." })} />);
    await act(() => reloadVoiceSettings());
    await user.click(await screen.findByRole("button", { name: "Read this message aloud" }));
    expect(mocks.voice_speak).toHaveBeenCalledWith({ message_id: "m7" });
    act(() => fireVoiceState({ speaking: true, queue: 0, current: { id: "v", text: "The build passed.", source: "speak", message_id: "m7", outcome: "spoken", started_at: "" } }));
    await user.click(screen.getByRole("button", { name: "Stop reading this message" }));
    expect(mocks.voice_stop).toHaveBeenCalledWith({ keep_queue: true });
  });

  it("stays hidden while voice is off", async () => {
    render(<ChatLine m={message({ id: "m8", text: "Hi." })} />);
    await waitFor(() => expect(mocks.voice_settings_get).toHaveBeenCalled());
    expect(screen.queryByRole("button", { name: "Read this message aloud" })).toBeNull();
  });
});

describe("dictation", () => {
  it("holds the mic button to dictate and puts the text into the composer", async () => {
    const user = await app();
    const mic = (await screen.findAllByRole("button", { name: "Hold to dictate (or hold ⌥Space)" }))[0];
    state.dictationText = "merge the billing fix";
    await user.pointer({ keys: "[MouseLeft>]", target: mic });
    expect(mocks.dictationStart).toHaveBeenCalled();
    await user.pointer({ keys: "[/MouseLeft]", target: mic });
    expect(mocks.dictationStop).toHaveBeenCalled();
    await waitFor(() => expect(screen.getAllByRole("textbox").some((t) => (t as HTMLTextAreaElement).value === "merge the billing fix")).toBe(true));
    expect(mocks.chat_send).not.toHaveBeenCalled();
  });
});

describe("conversation", () => {
  it("starts from the planner header, shows the orb through a turn, and ends on Esc", async () => {
    const user = await app();
    await user.click(screen.getByRole("button", { name: "Talk to the planner" }));
    expect(mocks.conversationStart).toHaveBeenCalledWith(expect.any(String), "", "the planner");
    await waitFor(() => expect(document.querySelector(".orb")).toHaveClass("listening"));
    // The live hadron's canvas sits in the orb; without WebGL or 2D (as here) the CSS orb draws it.
    await waitFor(() => expect(document.querySelector(".orb canvas.orbgl")).toHaveAttribute("data-orb", "none"));
    expect(screen.getByText("Listening")).toBeInTheDocument();
    // Who it talks to shows while it waits for the user, not only once it answers.
    expect(document.querySelector(".orbto")).toHaveTextContent("Planner");
    // The header button now ends it.
    expect(screen.getAllByRole("button", { name: "End the conversation" })).toHaveLength(2);
    // The grace window before a turn is sent says the user can carry on.
    act(() => fireConversation({ state: "ending", level: 0, grace: 0.5, binding: { workspace_id: "w1", label: "the planner" } }));
    expect(screen.getByText("Sending…")).toBeInTheDocument();
    expect(screen.getByText("Keep talking to add more")).toBeInTheDocument();
    expect(document.querySelector<HTMLElement>(".orb.ending")?.style.getPropertyValue("--grace")).toBe("0.5");
    act(() => fireConversation({ state: "thinking", level: 0, heard: "what needs me", binding: { workspace_id: "w1", label: "the planner" } }));
    expect(screen.getAllByText("Thinking…").length).toBeGreaterThan(0);
    expect(screen.getByText("what needs me")).toBeInTheDocument();
    act(() => fireConversation({ state: "speaking", level: 0, binding: { workspace_id: "w1", label: "the planner" } }));
    expect(screen.getByText("Speaking")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(mocks.conversationStop).toHaveBeenCalled();
    await waitFor(() => expect(document.querySelector(".orb")).toBeNull());
  });

  it("names the card it talks to, and says so after a switch from the planner", async () => {
    await app();
    act(() => fireConversation({ state: "listening", level: 0, note: "Now talking to billing-fix", binding: { workspace_id: "w1", card_id: "c1", label: "billing-fix" } }));
    expect(document.querySelector(".orbto")).toHaveTextContent("billing-fix");
    expect(screen.getByText("Now talking to billing-fix")).toBeInTheDocument();
    act(() => fireConversation({ state: "thinking", level: 0, binding: { workspace_id: "w1", card_id: "c1", label: "billing-fix" } }));
    expect(screen.getByText("Talking to billing-fix")).toBeInTheDocument();
    expect(document.querySelector(".orbto")).toHaveTextContent("billing-fix");
  });

  it("ends when the orb is clicked, and shows why it could not start", async () => {
    const user = await app();
    await user.click(screen.getByRole("button", { name: "Talk to the planner" }));
    await user.click(document.querySelector(".orb") as HTMLElement);
    expect(mocks.conversationStop).toHaveBeenCalled();
    mocks.conversationStart.mockRejectedValueOnce(new Error("macOS does not let Hadron use the microphone"));
    await user.click(screen.getByRole("button", { name: "Talk to the planner" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("macOS does not let Hadron use the microphone");
  });
});

describe("the voice helper setting", () => {
  it("is on with Haiku by default, picks Sonnet, and turns off", async () => {
    const user = userEvent.setup();
    render(<VoiceHelperSetting />);
    const box = await screen.findByRole("checkbox", { name: "Answer quick questions at once" });
    expect(box).toBeChecked();
    const model = screen.getByRole("combobox", { name: "Voice helper model" });
    expect(model).toHaveValue("haiku");
    await user.selectOptions(model, "sonnet");
    expect(mocks.voice_settings_set).toHaveBeenCalledWith({ helper_model: "sonnet" });
    await user.click(box);
    expect(mocks.voice_settings_set).toHaveBeenCalledWith({ helper: false });
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "Answer quick questions at once" })).not.toBeChecked());
    expect(screen.queryByRole("combobox", { name: "Voice helper model" })).toBeNull();
    expect(state.voice.helper_off).toBe(true);
  });
});

describe("hearing problems", () => {
  it("shows the listening model in the speaker menu, and Try again after a failed download", async () => {
    const user = await app();
    await user.click(await screen.findByRole("button", { name: "Voice options" }));
    const pop = screen.getByRole("dialog", { name: "Voice options" });
    act(() => fireVoiceModel({ state: "downloading", installed: false, installing: true, done: 45, total: 100, percent: 45, dir: "/tmp" }));
    expect(within(pop).getByText("Downloading 45%")).toBeInTheDocument();
    act(() => fireVoiceModel({ state: "failed", installed: false, installing: false, done: 0, total: 100, dir: "/tmp", error: "Couldn't download the listening model: the network blocks huggingface.co (HTTP 403)." }));
    expect(within(pop).getByRole("alert")).toHaveTextContent("the network blocks huggingface.co");
    await user.click(within(pop).getByRole("button", { name: "Try again" }));
    expect(mocks.voice_model_install).toHaveBeenCalled();
    act(() => fireVoiceModel({ state: "ready", installed: true, installing: false, done: 100, total: 100, dir: "/tmp" }));
    expect(within(pop).getByText("Ready")).toBeInTheDocument();
  });

  it("tests the microphone and says plainly when it gives no sound", async () => {
    const user = await app();
    await user.click(await screen.findByRole("button", { name: "Voice options" }));
    const pop = screen.getByRole("dialog", { name: "Voice options" });
    await user.click(within(pop).getByRole("button", { name: "Test microphone" }));
    expect(mocks.micTest).toHaveBeenCalled();
    act(() => fireMicLevel({ level: 0.5, peak: 0.5, sound: true, done: false }));
    expect(within(pop).getByRole("meter", { name: "Microphone level" })).toHaveAttribute("aria-valuenow", "50");
    act(() => fireMicLevel({ level: 0, peak: 0, sound: false, done: true }));
    expect(within(pop).getByText(/No sound from the microphone/)).toBeInTheDocument();
  });

  it("names the microphone it heard, and the device and stage when none started", async () => {
    const user = await app();
    await user.click(await screen.findByRole("button", { name: "Voice options" }));
    const pop = screen.getByRole("dialog", { name: "Voice options" });
    await user.click(within(pop).getByRole("button", { name: "Test microphone" }));
    act(() => fireMicLevel({ level: 0.2, peak: 0.4, sound: true, done: true, input: "MacBook Pro Microphone" }));
    expect(within(pop).getByText("Hadron hears your microphone (MacBook Pro Microphone).")).toBeInTheDocument();
    await user.click(within(pop).getByRole("button", { name: "Test microphone" }));
    act(() => fireMicLevel({ level: 0, peak: 0, sound: false, done: true, error: "could not start the microphone Acme Virtual Audio (engine, engine start): error -10868" }));
    expect(within(pop).getByText(/Acme Virtual Audio \(engine, engine start\)/)).toBeInTheDocument();
  });

  it("shows the model's download on the orb when Hadron can't listen yet", async () => {
    const user = await app();
    mocks.conversationStart.mockRejectedValueOnce(new Error("Hadron is getting its listening model (12%). It can listen once that's done."));
    await user.click(screen.getByRole("button", { name: "Talk to the planner" }));
    act(() => fireVoiceModel({ state: "downloading", installed: false, installing: true, done: 30, total: 100, percent: 30, dir: "/tmp" }));
    expect(await screen.findByText(/Getting the listening model… 30%/)).toBeInTheDocument();
    act(() => fireVoiceModel({ state: "failed", installed: false, installing: false, done: 0, total: 100, dir: "/tmp", error: "Couldn't download the listening model: the file arrived damaged, so Hadron deleted it." }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("arrived damaged");
    await user.click(within(alert).getByRole("button", { name: "Try again" }));
    expect(mocks.voice_model_install).toHaveBeenCalled();
  });

  it("says on the orb when the microphone gives no sound", async () => {
    const user = await app();
    await user.click(screen.getByRole("button", { name: "Talk to the planner" }));
    act(() => fireConversation({ state: "listening", level: 0, note: "No sound from the microphone. Pick another in the speaker menu, or check System Settings → Privacy & Security → Microphone.", binding: { workspace_id: "w1", label: "the planner" } }));
    expect(screen.getByText(/No sound from the microphone/)).toBeInTheDocument();
  });
});
