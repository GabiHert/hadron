import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";
import { mocks, reset, state } from "./test/fakeApi";

vi.mock("./api", async () => (await import("./test/fakeApi")).apiMock);

let changed: ((e: { entities: string[] }) => void)[] = [];

beforeEach(() => {
  reset();
  changed = [];
  mocks.onChanged.mockImplementation(((cb: (e: { entities: string[] }) => void) => {
    changed.push(cb);
    return () => {
      changed = changed.filter((c) => c !== cb);
    };
  }) as never);
});

async function openTab() {
  const user = userEvent.setup();
  render(<App />);
  await screen.findByRole("heading", { name: "Acme" });
  await user.click(screen.getByRole("button", { name: "Settings" }));
  await user.click(within(screen.getByRole("navigation", { name: "Settings sections" })).getByRole("button", { name: "Remote" }));
  await screen.findByRole("heading", { name: "Remote" });
  return user;
}

const push = async () => {
  await act(async () => {
    for (const cb of [...changed]) cb({ entities: ["remote"] });
  });
};

describe("Settings → Remote", () => {
  it("shows each remote state", async () => {
    await openTab();
    const status = () => screen.getByRole("status");
    await waitFor(() => expect(status()).toHaveTextContent("Not paired"));
    const cases: [Partial<typeof state.remote>, string][] = [
      [{ available: false, state: "unavailable" }, "Not available in this build"],
      [{ available: true, paired: true, state: "off" }, "Off"],
      [{ enabled: true, state: "connecting" }, "Connecting…"],
      [{ state: "online" }, "Online"],
      [{ state: "offline", since: new Date(2026, 0, 5, 9, 7).toISOString() }, "Offline since 5 Jan 09:07"],
    ];
    for (const [patch, text] of cases) {
      state.remote = { ...state.remote, ...patch };
      await push();
      await waitFor(() => expect(status()).toHaveTextContent(text));
    }
    const now = new Date();
    now.setHours(14, 5, 0, 0);
    state.remote = { ...state.remote, since: now.toISOString() };
    await push();
    await waitFor(() => expect(status()).toHaveTextContent(/^Offline since 14:05$/));
  });

  it("pairs with a code and a workspace", async () => {
    const user = await openTab();
    const pair = await screen.findByRole("button", { name: "Pair" });
    expect(pair).toBeDisabled();
    expect(screen.getByRole("combobox", { name: "Workspace for remote requests" })).toHaveValue("w1");
    await user.type(screen.getByRole("textbox", { name: "Pairing code" }), "abcd-efgh");
    expect(screen.getByRole("textbox", { name: "Pairing code" })).toHaveValue("ABCD-EFGH");
    await user.click(pair);
    await waitFor(() => expect(mocks.remote_pair).toHaveBeenCalledWith({ code: "ABCD-EFGH", workspace_id: "w1" }));
    expect(await screen.findByText("Paired.")).toBeInTheDocument();
    expect(await screen.findByText("Paired with Pessoal · requests go to Acme")).toBeInTheDocument();
  });

  it("shows the pair error as a toast", async () => {
    const user = await openTab();
    await user.type(await screen.findByRole("textbox", { name: "Pairing code" }), "bad");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect(await screen.findByText("the pairing code is not valid or has expired")).toBeInTheDocument();
  });

  it("switches and unpairs", async () => {
    state.remote = { ...state.remote, paired: true, enabled: true, state: "online", remote_workspace_name: "Pessoal", local_workspace_id: "w1", local_workspace_name: "Acme" };
    const user = await openTab();
    const box = await screen.findByRole("checkbox", { name: "Take remote requests" });
    expect(box).toBeChecked();
    expect(screen.queryByRole("combobox", { name: "Workspace for remote requests" })).not.toBeInTheDocument();
    await user.click(box);
    await waitFor(() => expect(mocks.remote_enable).toHaveBeenCalledWith({ enabled: false }));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "Take remote requests" })).not.toBeChecked());

    const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
    await user.click(screen.getByRole("button", { name: "Unpair" }));
    expect(confirm).toHaveBeenCalledWith("Unpair this Hadron? The phone app stops sending it requests until you pair again.");
    expect(mocks.remote_unpair).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Unpair" }));
    await waitFor(() => expect(mocks.remote_unpair).toHaveBeenCalled());
    expect(await screen.findByText("Unpaired.")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Pair" })).toBeInTheDocument();
    confirm.mockRestore();
  });

  it("shows the last error and pending count", async () => {
    state.remote = { ...state.remote, paired: true, state: "offline", last_error: "the server is unreachable", pending: 2 };
    await openTab();
    expect(await screen.findByText("Last error: the server is unreachable")).toBeInTheDocument();
    expect(screen.getByText("2 remote requests pending")).toBeInTheDocument();
    state.remote = { ...state.remote, last_error: "invalid_token", pending: 1 };
    await push();
    expect(await screen.findByText("Last error: This Mac must be paired again. Enter a new pairing code.")).toBeInTheDocument();
    expect(screen.queryByText(/invalid_token/)).not.toBeInTheDocument();
    expect(screen.getByText("1 remote request pending")).toBeInTheDocument();
  });
});
