import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";
import { ChatLine } from "./components/Chat";
import { resetVoiceView } from "./components/Voice";
import { fireVoiceState, message, mocks, reset, state } from "./test/fakeApi";

vi.mock("./api", async () => (await import("./test/fakeApi")).apiMock);

beforeEach(() => {
  reset();
  resetVoiceView();
});

async function openTab() {
  const user = userEvent.setup();
  render(<App />);
  await screen.findByRole("heading", { name: "Acme" });
  await user.click(screen.getByRole("button", { name: "Settings" }));
  await user.click(within(screen.getByRole("navigation", { name: "Settings sections" })).getByRole("button", { name: "Voice" }));
  await screen.findByRole("heading", { name: "Voice" });
  return user;
}

describe("Settings → Voice", () => {
  it("turns voice on, picks a reply mode, a voice, an event and a workspace override", async () => {
    const user = await openTab();
    const speak = screen.getByRole("checkbox", { name: "Speak" });
    expect(speak).not.toBeChecked();
    await user.click(speak);
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ enabled: true });
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "Speak" })).toBeChecked());

    await user.selectOptions(screen.getByRole("combobox", { name: "Read planner replies" }), "on_press");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ reply_mode: "on_press" });
    expect(within(screen.getByRole("combobox", { name: "Read planner replies" })).getByRole("option", { name: "Only when Hadron isn't focused" })).toBeInTheDocument();

    await waitFor(() => expect(screen.getAllByRole("option", { name: "am_michael" }).length).toBeGreaterThan(0));
    await user.selectOptions(screen.getByRole("combobox", { name: "Kokoro voice" }), "am_michael");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ voices: { kokoro: "am_michael" } });

    await user.click(screen.getByRole("checkbox", { name: "A card is done" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ events: { done: false } });

    await user.selectOptions(screen.getByRole("combobox", { name: "Voice for Acme" }), "off");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ workspaces: { w1: { voice: "off" } } });
    await waitFor(() => expect(state.voice.workspaces.w1?.voice).toBe("off"));
    await user.selectOptions(screen.getByRole("combobox", { name: "Voice for Acme" }), "inherit");
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ workspaces: { w1: null } });

    await user.click(screen.getByRole("button", { name: "Mute 1 hour" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ mute: "1h" });
    await screen.findByRole("button", { name: "Unmute" });

    await user.click(screen.getAllByRole("button", { name: "Test" })[0]);
    expect(mocks.voice_test).toHaveBeenCalled();
  });
});

describe("the title-bar speaker", () => {
  it("is hidden while voice is off, mutes on click, and stops speech while speaking", async () => {
    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole("heading", { name: "Acme" });
    expect(screen.queryByRole("button", { name: "Mute voice for an hour" })).toBeNull();

    state.voice.enabled = true;
    const { reloadVoiceSettings } = await import("./components/Voice");
    await act(() => reloadVoiceSettings());
    await user.click(await screen.findByRole("button", { name: "Mute voice for an hour" }));
    expect(mocks.voice_settings_set).toHaveBeenLastCalledWith({ mute: "1h" });
    await screen.findByRole("button", { name: /Voice muted until/ });

    act(() => fireVoiceState({ speaking: true, queue: 0, current: { id: "x", text: "hi", source: "question", outcome: "spoken", started_at: "" } }));
    await user.click(screen.getByRole("button", { name: "Stop speaking" }));
    expect(mocks.voice_stop).toHaveBeenCalledWith();
  });
});

describe("the speak button on a bubble", () => {
  it("reads the message, and stops it when pressed while it speaks", async () => {
    state.voice.enabled = true;
    const user = userEvent.setup();
    const m = message({ id: "m7", text: "The build passed." });
    render(<ChatLine m={m} />);
    const btn = await screen.findByRole("button", { name: "Read this message aloud" });
    await user.click(btn);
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
