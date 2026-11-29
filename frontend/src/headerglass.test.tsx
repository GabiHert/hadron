// The workspace tab menu under its tab, the tab strip keeping its place, the newest chat line above
// the glass composer, the glass top bar, the Settings list scrolling, and the restore nudge switch.
import css from "./styles/app.css?raw";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";
import { GeneralTab } from "./components/GeneralTab";
import { revealInStrip, tabMenuPlace } from "./components/WorkspaceManage";
import { atEnd, useGlassOverlay } from "./state/useGlassOverlay";
import { message, mocks, reset, state, ws } from "./test/fakeApi";

vi.mock("./api", async () => (await import("./test/fakeApi")).apiMock);

beforeEach(() => reset());
afterEach(() => vi.restoreAllMocks());

const rect = (left: number, top: number, width: number, height: number) => ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;

async function openApp() {
  const user = userEvent.setup();
  render(<App />);
  await screen.findByRole("heading", { name: "Acme" });
  return user;
}
const tab = (name: RegExp) => within(screen.getByRole("tablist", { name: "Workspaces" })).getByRole("tab", { name });

describe("the workspace tab menu", () => {
  const view = { width: 1200, height: 800 };
  const menuBox = { width: 180, height: 130 };
  it("sits under its tab, left-aligned, inside the window", () => {
    // A tab at x 300: the menu starts at 300, 4px below the tab.
    expect(tabMenuPlace(rect(300, 6, 90, 30), 1, view, menuBox)).toEqual({ left: 300, top: 40 });
    // Zoomed 125%: client pixels are scaled back to the window's own.
    expect(tabMenuPlace(rect(375, 7.5, 112, 37.5), 1.25, { width: 1500, height: 1000 }, menuBox)).toEqual({ left: 300, top: 40 });
    // Near the right edge it stays inside the window; near the left too.
    expect(tabMenuPlace(rect(1150, 6, 40, 30), 1, view, menuBox).left).toBe(1200 - 180 - 8);
    expect(tabMenuPlace(rect(2, 6, 40, 30), 1, view, menuBox).left).toBe(8);
    // With no room below (a short window), it opens above its tab.
    expect(tabMenuPlace(rect(300, 200, 90, 30), 1, { width: 1200, height: 300 }, menuBox).top).toBe(200 - 130 - 4);
  });

  it("is a small menu in the window, outside the top bar's glass, styled like Hadron's other menus", async () => {
    await openApp();
    fireEvent.contextMenu(tab(/Work/));
    const menu = await screen.findByRole("menu", { name: "Actions for Work" });
    await waitFor(() => expect(menu.style.visibility).toBe("visible"));
    expect(menu.style.position).toBe("fixed");
    expect(menu.style.right).toBe("auto");
    // Inside the bar, its backdrop-filter and clipping cut the menu off under the panel below.
    expect(menu.closest("header")).toBeNull();
    expect(menu.closest(".win")).not.toBeNull();
    expect(menu).toHaveClass("wmenu-list", "wstabmenu");
    expect(css).toMatch(/\.wstabmenu\{width:max-content[^}]*z-index:1000/);
    expect(menu.querySelector('[role="menuitem"]')).toHaveFocus();
  });

  it("closes on Esc, on a click outside and when the window is resized", async () => {
    await openApp();
    fireEvent.contextMenu(tab(/Work/));
    await screen.findByRole("menu", { name: "Actions for Work" });
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("menu", { name: "Actions for Work" })).toBeNull());

    fireEvent.contextMenu(tab(/Work/));
    await screen.findByRole("menu", { name: "Actions for Work" });
    fireEvent.mouseDown(screen.getByRole("heading", { name: "Acme" }));
    await waitFor(() => expect(screen.queryByRole("menu", { name: "Actions for Work" })).toBeNull());

    fireEvent.contextMenu(tab(/Work/));
    await screen.findByRole("menu", { name: "Actions for Work" });
    fireEvent(window, new Event("resize"));
    await waitFor(() => expect(screen.queryByRole("menu", { name: "Actions for Work" })).toBeNull());
  });

  it("keeps a click inside the menu from closing it, and runs the item", async () => {
    const user = await openApp();
    fireEvent.contextMenu(tab(/Work/));
    const menu = await screen.findByRole("menu", { name: "Actions for Work" });
    fireEvent.mouseDown(within(menu).getByRole("menuitem", { name: "Rename" }));
    expect(screen.getByRole("menu", { name: "Actions for Work" })).toBeInTheDocument();
    await user.click(within(menu).getByRole("menuitem", { name: "Rename" }));
    expect(await screen.findByRole("textbox", { name: "Rename Work" })).toBeInTheDocument();
  });

  it("does not select a tab's name on a right-click or double click", () => {
    expect(css).toContain(".wsbar,.wsbar .ws{-webkit-user-select:none;user-select:none}");
  });

  it("lists the archived workspaces in their own labelled section", async () => {
    state.fx.workspaces.push(ws("w3", "Personal", { position: 2, archived: true }));
    const user = await openApp();
    fireEvent.contextMenu(tab(/Work/));
    const group = await screen.findByRole("group", { name: "Archived workspaces" });
    expect(within(group).getByText("Archived workspaces")).toBeInTheDocument();
    await user.click(within(group).getByRole("menuitem", { name: "Restore Personal" }));
    await waitFor(() => expect(mocks.workspace_archive).toHaveBeenCalledWith({ workspace_id: "w3", archived: false }));
  });

  it("has no archived section when nothing is archived", async () => {
    await openApp();
    fireEvent.contextMenu(tab(/Work/));
    await screen.findByRole("menu", { name: "Actions for Work" });
    expect(screen.queryByRole("group", { name: "Archived workspaces" })).toBeNull();
  });
});

describe("renaming in place", () => {
  it("focuses the field without scrolling the window", async () => {
    const focus = vi.spyOn(HTMLElement.prototype, "focus");
    const user = await openApp();
    await user.dblClick(tab(/Work/));
    const field = await screen.findByRole("textbox", { name: "Rename Work" });
    expect(field).toHaveFocus();
    expect(focus.mock.contexts.some((el, i) => el === field && (focus.mock.calls[i][0] as FocusOptions | undefined)?.preventScroll === true)).toBe(true);
  });

  it("scrolls only the tab strip, and only when the field is out of its view", () => {
    const bar = document.createElement("div");
    bar.className = "wsbar";
    const field = document.createElement("input");
    bar.appendChild(field);
    bar.getBoundingClientRect = () => rect(100, 0, 300, 30);
    field.getBoundingClientRect = () => rect(150, 0, 80, 22);
    revealInStrip(field);
    expect(bar.scrollLeft).toBe(0);
    field.getBoundingClientRect = () => rect(380, 0, 80, 22);
    revealInStrip(field);
    expect(bar.scrollLeft).toBe(64);
  });

  it("nothing above the tab strip can be scrolled sideways", () => {
    expect(css).toContain("html,body,#root,.win{overflow:clip}");
    expect(css).toMatch(/\.top\{position:relative;z-index:30;overflow-x:clip/);
  });
});

describe("the newest line above the glass composer", () => {
  function panel(composerHeight: { h: number }) {
    const el = document.createElement("aside");
    const head = document.createElement("div");
    head.className = "ghead";
    Object.defineProperty(head, "offsetHeight", { get: () => 50 });
    const wrap = document.createElement("div");
    wrap.className = "glasswrap";
    const chat = document.createElement("div");
    chat.className = "chat";
    wrap.appendChild(chat);
    const foot = document.createElement("div");
    foot.className = "composer";
    Object.defineProperty(foot, "offsetHeight", { get: () => composerHeight.h });
    el.append(head, wrap, foot);
    let top = 0;
    const size = { scroll: 2000, client: 600 };
    Object.defineProperty(chat, "scrollHeight", { get: () => size.scroll });
    Object.defineProperty(chat, "clientHeight", { get: () => size.client });
    Object.defineProperty(chat, "scrollTop", { get: () => top, set: (v: number) => (top = Math.min(v, size.scroll - size.client)) });
    document.body.appendChild(el);
    return { el, chat, size };
  }

  it("measures the composer and lands on the newest line", () => {
    const h = { h: 90 };
    const { el, chat } = panel(h);
    renderHook(() => useGlassOverlay({ current: el }, true));
    expect(el.style.getPropertyValue("--gf")).toBe("90px");
    expect(el.style.getPropertyValue("--gh")).toBe("50px");
    expect(atEnd(chat)).toBe(true);
  });

  // Collapsing a panel to its rail and expanding it, or the window folding and unfolding it, mounts a
  // new panel element. The hook measured only the first one, so the new panel had no --gf: the
  // spacer fell to 2px and the newest line sat under the composer, with the list at its end.
  it("measures a new panel element when the panel remounts, and lands it on the newest line", () => {
    const a = panel({ h: 90 });
    const ref: { current: HTMLElement | null } = { current: a.el };
    const { rerender } = renderHook(({ on }) => useGlassOverlay(ref, on), { initialProps: { on: true } });
    expect(a.el.style.getPropertyValue("--gf")).toBe("90px");
    // Collapsed: no panel element.
    ref.current = null;
    rerender({ on: true });
    // Expanded: a new element, with the same view and key.
    const b = panel({ h: 104 });
    b.chat.scrollTop = 0;
    ref.current = b.el;
    rerender({ on: true });
    expect(b.el.style.getPropertyValue("--gf")).toBe("104px");
    expect(atEnd(b.chat)).toBe(true);
  });

  it("re-pins when the composer grows while the newest line shows, and leaves a reader alone", () => {
    const h = { h: 90 };
    const { el, chat, size } = panel(h);
    let fire = () => {};
    vi.stubGlobal("ResizeObserver", class {
      constructor(cb: () => void) { fire = cb; }
      observe() {}
      disconnect() {}
    });
    renderHook(() => useGlassOverlay({ current: el }, true));
    // The composer grows by 40px (a longer message); the spacer grows the scroll range with it.
    h.h = 130;
    size.scroll += 40;
    fire();
    expect(el.style.getPropertyValue("--gf")).toBe("130px");
    expect(atEnd(chat)).toBe(true);
    // A reader who scrolled up keeps their place.
    chat.scrollTop = 200;
    h.h = 170;
    size.scroll += 40;
    fire();
    expect(chat.scrollTop).toBe(200);
    vi.unstubAllGlobals();
  });

  it("ends the conversation with a spacer as tall as the composer", () => {
    expect(css).toMatch(/\.glasswrap>:is\(\.chat,\.cbody\)::after\{content:"";flex:none;height:calc\(var\(--gf,0px\) \+ 2px\)/);
  });
});

describe("the glass top bar", () => {
  it("is frosted and floats over the window with glass on, and solid under Reduce transparency", () => {
    expect(css).toMatch(/:root\[data-glass="on"\] \.top\{position:absolute;top:0;left:0;right:0;[^}]*backdrop-filter:blur\(20px\)/);
    expect(css).toMatch(/prefers-reduced-transparency: reduce\)\{\s*:root\[data-glass="on"\] \.top\{background:var\(--side\);-webkit-backdrop-filter:none;backdrop-filter:none\}/);
    // The chats run under it; everything else starts below it.
    expect(css).toContain(':root[data-glass="on"] .shell>*{border-top:var(--topbar,0px) solid transparent}');
    expect(css).toContain(':root[data-glass="on"] :is(.ppanel,.cpanel)[data-overlay]>.ghead{top:var(--topbar,0px)}');
    // The tab menu stays opaque on it.
    expect(css).toContain(':root[data-glass="on"] .top .wmenu-list{background:var(--card)}');
  });

  it("keeps the delete dialog out of the bar, so the glass cannot trap it", async () => {
    const user = await openApp();
    fireEvent.contextMenu(tab(/Work/));
    await user.click(await screen.findByRole("menuitem", { name: "Archive or delete…" }));
    const dlg = await screen.findByRole("alertdialog", { name: "Delete Work?" });
    expect(dlg.closest("header")).toBeNull();
  });
});

describe("Settings in a short window", () => {
  it("scrolls the section list on its own and keeps the selected section in view", async () => {
    const seen: string[] = [];
    Element.prototype.scrollIntoView = vi.fn(function (this: Element) {
      seen.push(this.textContent ?? "");
    });
    const user = await openApp();
    await user.click(screen.getByRole("button", { name: "Settings" }));
    const nav = await screen.findByRole("navigation", { name: "Settings sections" });
    await user.click(within(nav).getByRole("button", { name: "Feedback" }));
    await waitFor(() => expect(seen).toContain("Feedback"));
    expect(css).toMatch(/\.snav\{overflow-y:auto;min-height:0/);
  });
});

describe("Settings → General: asking working sessions to continue", () => {
  const box = () => screen.findByRole("checkbox", { name: "Ask sessions that were working to continue" });

  it("is on by default and saves sessions.restore_nudge", async () => {
    render(<GeneralTab toast={vi.fn()} />);
    expect(await box()).toBeChecked();
    await userEvent.click(await box());
    await waitFor(() => expect(mocks.settings_update).toHaveBeenCalledWith({ values: { "sessions.restore_nudge": false } }));
  });

  it("is off and disabled when sessions are not resumed at all", async () => {
    state.fx.settings["sessions.restore_on_launch"] = false;
    render(<GeneralTab toast={vi.fn()} />);
    await waitFor(async () => expect(await box()).toBeDisabled());
    expect(await box()).not.toBeChecked();
  });
});

describe("a card's conversation under the glass composer", () => {
  it("ends a long reply that arrives while it is open fully above the composer, and keeps the placeholder on one line", async () => {
    type Cb = (e: { workspace_id: string; entities: string[] }) => void;
    const subs: Cb[] = [];
    mocks.onChanged.mockImplementation(((cb: Cb) => {
      subs.push(cb);
      return () => {};
    }) as never);
    // jsdom has no layout: each line is 120px, the view 200px, and the composer starts 2 lines tall.
    const composer = { h: 96 };
    const hOf = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetHeight")!;
    Object.defineProperty(HTMLElement.prototype, "offsetHeight", {
      configurable: true,
      get(this: HTMLElement) {
        return this.classList.contains("composer") ? composer.h : this.classList.contains("ghead") ? 48 : 0;
      },
    });
    const user = await openApp();
    await user.click(screen.getByRole("button", { name: "Open search-console" }));
    const panel = screen.getByRole("complementary", { name: "Card search-console" });
    const box = await within(panel).findByLabelText("Message about this card");
    // The placeholder is short, and an empty box keeps it to one line (ellipsized if the panel is narrow).
    expect(box).toHaveAttribute("placeholder", "Via the planner, tagged [ACME-508 search-console]");
    expect(css).toContain(".composer textarea:placeholder-shown{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}");
    expect(panel).toHaveAttribute("data-overlay");
    const log = within(panel).getByRole("log", { name: "Conversation" });
    expect(log).toHaveClass("cbody");
    let top = 0;
    // The spacer (::after) adds the composer's height to the end, as the CSS does.
    const scrollH = () => log.children.length * 120 + parseInt(panel.style.getPropertyValue("--gf") || "0", 10) + 4;
    Object.defineProperty(log, "clientHeight", { configurable: true, get: () => 200 });
    Object.defineProperty(log, "scrollHeight", { configurable: true, get: scrollH });
    Object.defineProperty(log, "scrollTop", { configurable: true, get: () => top, set: (v: number) => (top = Math.max(0, Math.min(v, scrollH() - 200))) });
    // A long planner reply lands while the chat is open.
    state.messages.push(message({ id: "m-long", channel: "card:c1", author: "planner", text: "The session's last update was at 00:04. ".repeat(30) }));
    act(() => subs.forEach((cb) => cb({ workspace_id: "w1", entities: ["messages"] })));
    await within(panel).findByText(/The session's last update was at 00:04/);
    expect(panel.style.getPropertyValue("--gf")).toBe("96px");
    await waitFor(() => expect(top).toBe(scrollH() - 200));
    // Its end sits above the composer: the last line's bottom is the spacer's height above the view's end.
    const lastBottom = log.children.length * 120 - top;
    expect(200 - lastBottom).toBeGreaterThanOrEqual(96);
    expect(css).toMatch(/\.glasswrap>:is\(\.chat,\.cbody\)::after\{content:"";flex:none;height:calc\(var\(--gf,0px\) \+ 2px\)/);
    Object.defineProperty(HTMLElement.prototype, "offsetHeight", hOf);
    mocks.onChanged.mockImplementation((() => () => {}) as never);
  });
});

describe("the planner panel after collapse and expand", () => {
  it("is measured again, so its newest line clears the composer", async () => {
    const user = userEvent.setup();
    await openApp();
    const first = document.querySelector<HTMLElement>(".ppanel")!;
    expect(first.style.getPropertyValue("--gf")).not.toBe("");
    await user.click(screen.getByRole("button", { name: "Collapse the planner" }));
    await screen.findByRole("navigation", { name: "Planner, collapsed" });
    await user.click(screen.getByRole("button", { name: "Expand the planner" }));
    await screen.findByRole("complementary", { name: "Planner" });
    const again = document.querySelector<HTMLElement>(".ppanel")!;
    expect(again).not.toBe(first);
    await waitFor(() => expect(again.style.getPropertyValue("--gf")).not.toBe(""));
  });
});
