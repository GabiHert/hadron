import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";
import type { RemoteWorkspace } from "./api";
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

const push = async (entity = "remote") => {
  await act(async () => {
    for (const cb of [...changed]) cb({ entities: [entity] });
  });
};

let list: RemoteWorkspace[] = [];

beforeEach(() => {
  list = ["Alpha", "Bravo", "Charlie"].map((name, i) => ({ workspace_id: `w${i + 1}`, name, shared: true, default: i === 0 }));
  mocks.remote_workspaces.mockImplementation(async () => list.map((w) => ({ ...w })));
  mocks.remote_workspace_share.mockImplementation(async (a: { workspace_id: string; shared: boolean }) => {
    list = list.map((w) => (w.workspace_id === a.workspace_id ? { ...w, shared: a.shared } : w));
    return { ...list.find((w) => w.workspace_id === a.workspace_id)! };
  });
});

const paired = () => {
  state.remote = { ...state.remote, paired: true, enabled: true, state: "online", remote_workspace_name: "Pessoal", local_workspace_id: "w1", local_workspace_name: "Alpha" };
};
const box = (name: string) => screen.getByRole("checkbox", { name });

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
    expect(await screen.findByText("Paired with Pessoal · default workspace: Acme")).toBeInTheDocument();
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

describe("Settings → Remote → Workspaces on your phone", () => {
  const INTRO = "Every workspace is shown on the phone, new ones too, unless you uncheck it here. A hidden workspace's name is not sent.";
  const LIMITS = "Hiding cannot catch nicknames, old names, other spellings, or what is inside files.";
  const REFUSED = "Requests that name no workspace are refused until you show Alpha again.";
  const NONE = "No workspace is shown on the phone.";

  it("says what hiding cannot catch", async () => {
    paired();
    await openTab();
    expect(await screen.findByText(LIMITS)).toBeInTheDocument();
  });

  it("lists every workspace in order, checked, and marks the default", async () => {
    paired();
    await openTab();
    expect(await screen.findByRole("heading", { name: "Workspaces on your phone" })).toBeInTheDocument();
    expect(screen.getByText(INTRO)).toBeInTheDocument();
    const boxes = within(await screen.findByRole("group", { name: "Workspaces on your phone" })).getAllByRole("checkbox");
    expect(boxes).toEqual([box("Alpha (default)"), box("Bravo"), box("Charlie")]);
    for (const b of boxes) expect(b).toBeChecked();
    expect(screen.queryByText(REFUSED)).not.toBeInTheDocument();
    expect(screen.queryByText(NONE)).not.toBeInTheDocument();
  });

  it("is not there while unpaired", async () => {
    await openTab();
    await screen.findByRole("button", { name: "Pair" });
    expect(screen.queryByRole("heading", { name: "Workspaces on your phone" })).not.toBeInTheDocument();
    expect(mocks.remote_workspaces).not.toHaveBeenCalled();
  });

  it("appears after pairing", async () => {
    const user = await openTab();
    await user.type(await screen.findByRole("textbox", { name: "Pairing code" }), "abcd-efgh");
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect(await screen.findByRole("checkbox", { name: "Alpha (default)" })).toBeChecked();
  });

  it("saves on click and with the keyboard, and explains a hidden default and an empty list", async () => {
    paired();
    const user = await openTab();
    await user.click(await screen.findByRole("checkbox", { name: "Bravo" }));
    expect(mocks.remote_workspace_share).toHaveBeenLastCalledWith({ workspace_id: "w2", shared: false });
    await waitFor(() => expect(box("Bravo")).not.toBeChecked());
    box("Alpha (default)").focus();
    await user.keyboard(" ");
    expect(mocks.remote_workspace_share).toHaveBeenLastCalledWith({ workspace_id: "w1", shared: false });
    expect(await screen.findByText(REFUSED)).toBeInTheDocument();
    expect(box("Alpha (default)")).toHaveFocus();
    await user.click(box("Charlie"));
    expect(await screen.findByText(NONE)).toBeInTheDocument();
    await user.click(box("Alpha (default)"));
    await waitFor(() => expect(screen.queryByText(REFUSED)).not.toBeInTheDocument());
    expect(screen.queryByText(NONE)).not.toBeInTheDocument();
  });

  it("does not fire twice while saving, and keeps the click through a reload", async () => {
    paired();
    let done = () => {};
    mocks.remote_workspace_share.mockImplementation(
      (a: { workspace_id: string; shared: boolean }) =>
        new Promise((resolve) => {
          done = () => {
            list = list.map((w) => (w.workspace_id === a.workspace_id ? { ...w, shared: a.shared } : w));
            resolve({ ...list[1] });
          };
        }),
    );
    const user = await openTab();
    await user.click(await screen.findByRole("checkbox", { name: "Bravo" }));
    expect(box("Bravo")).not.toBeChecked();
    expect(box("Bravo")).toHaveAttribute("aria-disabled", "true");
    await user.click(box("Bravo"));
    await push();
    expect(box("Bravo")).not.toBeChecked();
    expect(mocks.remote_workspace_share).toHaveBeenCalledTimes(1);
    await act(async () => done());
    expect(box("Bravo")).not.toBeChecked();
    expect(box("Bravo")).not.toHaveAttribute("aria-disabled", "true");
  });

  it("reverts with a toast when saving fails", async () => {
    paired();
    mocks.remote_workspace_share.mockImplementation(async () => {
      throw new Error("could not save");
    });
    const user = await openTab();
    await user.click(await screen.findByRole("checkbox", { name: "Bravo" }));
    expect(await screen.findByText("could not save")).toBeInTheDocument();
    expect(box("Bravo")).toBeChecked();
  });

  it("reloads when workspaces or remote change", async () => {
    paired();
    await openTab();
    await screen.findByRole("checkbox", { name: "Bravo" });
    list = list.map((w) => (w.workspace_id === "w2" ? { ...w, name: "Delta" } : w));
    await push("workspaces");
    expect(await screen.findByRole("checkbox", { name: "Delta" })).toBeInTheDocument();
    list = list.map((w) => (w.workspace_id === "w2" ? { ...w, shared: false } : w));
    await push("remote");
    await waitFor(() => expect(box("Delta")).not.toBeChecked());
  });
});
