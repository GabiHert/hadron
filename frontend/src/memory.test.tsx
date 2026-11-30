import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";
import { memCard, mocks, reset, state } from "./test/fakeApi";
import { resetTerm } from "./test/fakeTerm";
import { resetMemory } from "./state/useMemory";

vi.mock("./api", async () => (await import("./test/fakeApi")).apiMock);
vi.mock("./pty", async () => (await import("./test/fakeTerm")).ptyMock);
vi.mock("@xterm/xterm", async () => (await import("./test/fakeTerm")).xtermModule);
vi.mock("@xterm/addon-fit", async () => (await import("./test/fakeTerm")).fitModule);

const MB = 1 << 20;

beforeEach(() => {
  reset();
  resetTerm();
  resetMemory();
});

/** api-timeouts runs a 4.7 GB render under its session; dedupe-records is a plain 300 MB session that left a server running. */
function busyBoard() {
  const render = memCard("c2", "api-timeouts", 5200, { liveness: "working" });
  render.session!.count = 4;
  render.session!.procs = [
    { pid: 210, ppid: 202, start: 9, name: "chrome-headless-shell", footprint: 4700 * MB, peak: 4800 * MB },
    { pid: 200, ppid: 10, start: 5, name: "claude", footprint: 300 * MB, peak: 300 * MB },
  ];
  const plain = memCard("c3", "dedupe-records", 300, { footprint: 800 * MB, left: 500 * MB });
  state.memory.cards = [render, plain];
  state.memory.left = [{ pid: 400, ppid: 1, start: 77, name: "vite", footprint: 500 * MB, peak: 500 * MB, session_id: "s-old", workspace_id: "w1", card_id: "c3", kind: "card", owner: "dedupe-records", total: 500 * MB, count: 1 }];
  state.memory.totals = { hadron: 95 * MB, cards: 6000 * MB, sessions: 0, left: 500 * MB, board: 6095 * MB, others: 3 * 1024 * MB };
}

describe("memory on the board", () => {
  it("each card shows what its session and its processes use, a heavy one in the warning colour", async () => {
    busyBoard();
    render(<App />);
    const heavy = await screen.findByRole("button", { name: "Open api-timeouts" });
    await waitFor(() => expect(within(heavy).getByLabelText("Memory 5.1 GB")).toHaveClass("cmem", "heavy"));
    const plain = screen.getByRole("button", { name: "Open dedupe-records" });
    expect(within(plain).getByLabelText("Memory 800 MB")).not.toHaveClass("heavy");
    expect(within(plain).getByLabelText("Memory 800 MB").getAttribute("title")).toMatch(/500 MB left running outside it/);
    // A card with no memory reading shows none.
    expect(within(screen.getByRole("button", { name: "Open stale-warning" })).queryByLabelText(/^Memory/)).toBeNull();
  });

  it("the header meter opens where the memory goes: Hadron itself apart from its cards, what was left running, other apps", async () => {
    const user = userEvent.setup();
    busyBoard();
    render(<App />);
    const meter = await screen.findByRole("button", { name: /^Memory: Hadron and its sessions use 6\.0 GB/ });
    await user.click(meter);
    const pop = await screen.findByRole("dialog", { name: "Memory" });
    const hadron = within(pop).getByRole("region", { name: "Hadron itself" });
    expect(within(hadron).getByRole("heading")).toHaveTextContent("Hadron itself 95 MB");
    const cards = within(pop).getByRole("region", { name: "Cards" });
    expect(Array.from(cards.querySelectorAll(".nm.link")).map((b) => b.textContent)).toEqual(["api-timeouts", "dedupe-records"]);
    expect(within(pop).getByRole("region", { name: "Other apps" })).toHaveTextContent("Acme VM");
    const left = within(pop).getByRole("region", { name: "Left running" });
    expect(left).toHaveTextContent("vite");
    expect(left).toHaveTextContent("from dedupe-records");
    // Stop asks once more, then stops that one process by pid and start time.
    await user.click(within(left).getByRole("button", { name: "Stop vite" }));
    expect(mocks.process_stop).not.toHaveBeenCalled();
    await user.click(within(left).getByRole("button", { name: "Confirm stop vite" }));
    await waitFor(() => expect(mocks.process_stop).toHaveBeenCalledWith({ pid: 400, start: 77 }));
  });

  it("the meter warns under memory pressure", async () => {
    state.memory.system.pressure = "warning";
    render(<App />);
    const meter = await screen.findByRole("button", { name: /the Mac is short of memory \(warning\)/ });
    expect(meter).toHaveClass("membtn", "warn");
  });

  it("the popover sets a card's priority and puts an awake card to sleep", async () => {
    const user = userEvent.setup();
    busyBoard();
    render(<App />);
    await user.click(await screen.findByRole("button", { name: /^Memory:/ }));
    const pop = await screen.findByRole("dialog", { name: "Memory" });
    const seg = within(pop).getByRole("radiogroup", { name: "Priority of dedupe-records" });
    expect(within(seg).getByRole("radio", { name: "Normal" })).toHaveAttribute("aria-checked", "true");
    await user.click(within(seg).getByRole("radio", { name: "Low" }));
    await waitFor(() => expect(mocks.card_update).toHaveBeenCalledWith({ card_id: "c3", priority: "low" }));
    await user.click(within(pop).getByRole("button", { name: "Sleep dedupe-records" }));
    await waitFor(() => expect(mocks.session_sleep).toHaveBeenCalledWith({ card: "c3" }));
  });
});

describe("a card's priority", () => {
  it("shows a mark on a high or low card's face, nothing on a normal one", async () => {
    state.fx.cards.w1[1].priority = "high";
    state.fx.cards.w1[2].priority = "low";
    render(<App />);
    const high = await screen.findByRole("button", { name: "Open api-timeouts" });
    expect(within(high).getByLabelText("high priority")).toHaveTextContent("↑");
    expect(within(screen.getByRole("button", { name: "Open dedupe-records" })).getByLabelText("low priority")).toHaveTextContent("↓");
    expect(within(screen.getByRole("button", { name: "Open stale-warning" })).queryByLabelText(/priority/)).toBeNull();
  });

  it("is set in the card panel, which says what it does and lists the card's processes", async () => {
    const user = userEvent.setup();
    busyBoard();
    render(<App />);
    await user.click(await screen.findByRole("button", { name: "Open api-timeouts" }));
    const panel = screen.getByRole("complementary", { name: "Card api-timeouts" });
    const seg = within(panel).getByRole("radiogroup", { name: "Priority of api-timeouts" });
    expect(within(panel).getByText("Sleeps when idle")).toBeInTheDocument();
    await user.click(within(seg).getByRole("radio", { name: "High" }));
    await waitFor(() => expect(mocks.card_update).toHaveBeenCalledWith({ card_id: "c2", priority: "high" }));
    expect(await within(panel).findByText("Never sleeps on its own")).toBeInTheDocument();
    await user.click(within(panel).getByRole("tab", { name: "Context" }));
    const box = within(panel).getByLabelText("Memory", { selector: ".box" });
    expect(box).toHaveTextContent("chrome-headless-shell");
    expect(box).toHaveTextContent("4.6 GB");
  });
});
