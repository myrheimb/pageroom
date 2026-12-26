import { createRoot, type Root } from "react-dom/client";
import { act } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { EditorView } from "@codemirror/view";
import { loadSiteFonts, RangeRow } from "./Appearance";
import { Workspace } from "./Workspace";
import { api } from "../api";
import { useStore } from "../store";
import { AskHost } from "../ui";
import { t } from "../i18n";
// Loaded up front, so no test waits on how fast the CSS editor loads.
import "./CodeEditor";

const events = vi.hoisted(() => new Map<string, () => void>());

vi.mock("../api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api")>()),
  api: Object.fromEntries(["getStyle", "saveStyle", "getChanges", "sync", "holdClose", "confirmClose", "showWindow"].map((name) => [name, vi.fn()])),
  on: (event: string, callback: () => void) => {
    events.set(event, callback);
    return () => events.delete(event);
  },
}));
vi.mock("./Media", () => ({ MediaView: () => <div>media-screen</div> }));
vi.mock("./Preview", () => ({ HugoDownloadPrompt: () => null, PreviewPane: () => null, SitePreview: () => null }));
vi.mock("../dialogs/Publish", () => ({ PublishDialog: () => <div>publish-dialog</div>, ConflictResolver: () => null }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const renderRadius = (value: number) => {
  const host = document.createElement("div");
  act(() => createRoot(host).render(<RangeRow label="Corners" unit="px" min={0} max={24} value={value} unsetValue={-1} onChange={() => {}} />));
  return host;
};

describe("rounded corners slider", () => {
  it("shows 0 as square corners, not as theme default", () => {
    const host = renderRadius(0);
    expect(host.textContent).toContain("0px");
    expect(host.textContent).not.toContain(t.appearance.themeDefault);
    expect(host.querySelector("button")).not.toBeNull();
  });

  it("shows -1 as theme default with nothing to reset", () => {
    const host = renderRadius(-1);
    expect(host.textContent).toContain(t.appearance.themeDefault);
    expect(host.querySelector("button")).toBeNull();
  });
});

describe("site fonts", () => {
  it("registers each font file with its site file URL", () => {
    const sources: unknown[][] = [];
    const added: unknown[] = [];
    class FakeFontFace {
      constructor(...args: unknown[]) { sources.push(args); }
      load() { return Promise.resolve(this); }
    }
    vi.stubGlobal("FontFace", FakeFontFace);
    Object.defineProperty(document, "fonts", { configurable: true, value: { add: (face: unknown) => added.push(face), delete: () => {} } });

    loadSiteFonts([{ family: "Manrope", fallback: "system", files: [{ path: "fonts/manrope.woff2", weight: "200 800", style: "normal" }] }]);

    expect(sources).toEqual([["Manrope", 'url("/site-file/static/fonts/manrope.woff2")', { weight: "200 800", style: "normal", unicodeRange: undefined }]]);
    expect(added).toHaveLength(1);
    vi.unstubAllGlobals();
  });
});

describe("saving the style before moving on", () => {
  const tokens = { primary: "", background: "", text: "", heading: "", headingFont: "", bodyFont: "", fontSize: 0, contentWidth: 0, radius: -1 };
  const site = { info: { title: "Bakery", baseURL: "", languages: ["en"], prefs: {} }, git: { remote: "origin" }, tree: { path: "content", kind: "section", title: "Home", children: [] } };
  let host: HTMLElement;
  let root: Root;

  const wait = (milliseconds = 0) => act(async () => { await vi.advanceTimersByTimeAsync(milliseconds); });
  const click = async (element: Element | null | undefined) => {
    await act(async () => (element as HTMLElement).click());
    await wait();
  };
  const publish = () => click(Array.from(host.querySelectorAll("button")).find((button) => button.textContent?.trim().startsWith(t.workspace.publish)));
  const getLatest = () => click(host.querySelector(`[aria-label="${t.workspace.getLatest}"]`));
  const pickColor = (color: string) => act(async () => {
    const input = host.querySelector<HTMLInputElement>('input[type="color"]')!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, color);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const withColor = (color: string) => expect.objectContaining({ tokens: expect.objectContaining({ primary: color }) });
  /** Makes the next save wait until the returned function is called. */
  const holdSave = () => {
    let release = (_failure?: unknown) => {};
    vi.mocked(api.saveStyle).mockImplementationOnce(() => new Promise((resolve, reject) => { release = (failure) => (failure ? reject(failure) : resolve({} as never)); }));
    return (failure?: unknown) => act(async () => { release(failure); await vi.advanceTimersByTimeAsync(0); });
  };

  beforeEach(async () => {
    vi.useFakeTimers();
    vi.clearAllMocks();
    vi.mocked(api.getStyle).mockResolvedValue({ style: { tokens, customCSS: "" }, hook: { supported: true }, fonts: {} } as never);
    vi.mocked(api.saveStyle).mockResolvedValue({} as never);
    vi.mocked(api.getChanges).mockResolvedValue([]);
    vi.mocked(api.sync).mockResolvedValue({ state: "up-to-date" } as never);
    vi.mocked(api.holdClose).mockResolvedValue(undefined);
    vi.mocked(api.confirmClose).mockResolvedValue(undefined);
    vi.mocked(api.showWindow).mockResolvedValue(undefined);
    useStore.setState({ site: site as never, view: { kind: "appearance", tab: "style" }, toasts: [], publishOpen: false, flushers: new Set() });
    host = document.body.appendChild(document.createElement("div"));
    root = createRoot(host);
    await act(async () => root.render(<><Workspace /><AskHost /></>));
    await wait();
    vi.mocked(api.sync).mockClear();
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    host.remove();
    vi.useRealTimers();
  });

  it.each([
    ["publishing", publish, () => host.textContent!.includes("publish-dialog")],
    ["getting the latest", getLatest, () => vi.mocked(api.sync).mock.calls.length > 0],
  ])("is saved first: %s", async (_, leave, went) => {
    const release = holdSave();
    await pickColor("#aa0000");
    await wait(100);
    expect(api.saveStyle).not.toHaveBeenCalled();
    await leave();
    expect(api.saveStyle).toHaveBeenCalledWith(withColor("#aa0000"));
    expect(went()).toBe(false);
    await release();
    expect(went()).toBe(true);
    await wait(500);
    expect(api.saveStyle).toHaveBeenCalledTimes(1);
  });

  it("waits for a save that was already running", async () => {
    const release = holdSave();
    await pickColor("#aa0000");
    await wait(500);
    await publish();
    expect(host.textContent).not.toContain("publish-dialog");
    await release();
    expect(host.textContent).toContain("publish-dialog");
    expect(api.saveStyle).toHaveBeenCalledTimes(1);
  });

  it("does not publish until a failed save has gone through", async () => {
    vi.mocked(api.saveStyle).mockRejectedValue({ message: "disk full" });
    await pickColor("#aa0000");
    await wait(500);
    await publish();
    expect(host.textContent).not.toContain("publish-dialog");
    expect(useStore.getState().toasts[0]).toMatchObject({ title: t.appearance.couldntApply, body: "disk full" });
    vi.mocked(api.saveStyle).mockResolvedValue({} as never);
    await publish();
    expect(api.saveStyle).toHaveBeenLastCalledWith(withColor("#aa0000"));
    expect(host.textContent).toContain("publish-dialog");
  });

  it("never puts an older change back over a newer one", async () => {
    const release = holdSave();
    await pickColor("#aa0000");
    await wait(500);
    await pickColor("#00bb00");
    await wait(500);
    expect(api.saveStyle).toHaveBeenCalledTimes(1);
    await release({ message: "busy" });
    await publish();
    expect(api.saveStyle).toHaveBeenCalledTimes(2);
    expect(api.saveStyle).toHaveBeenLastCalledWith(withColor("#00bb00"));
    expect(host.textContent).toContain("publish-dialog");
  });

  const close = async () => {
    await act(async () => { events.get("app:closing")!(); });
    await wait();
  };
  const answer = (label: string) => click(Array.from(document.querySelectorAll(".dialog button")).find((button) => button.textContent === label));

  it("is saved before closing the app", async () => {
    const release = holdSave();
    await pickColor("#aa0000");
    await close();
    expect(api.saveStyle).toHaveBeenCalledWith(withColor("#aa0000"));
    expect(api.confirmClose).not.toHaveBeenCalled();
    await release();
    expect(api.confirmClose).toHaveBeenCalledTimes(1);
  });

  it("keeps the app open with a question when it can't be saved", async () => {
    vi.mocked(api.saveStyle).mockRejectedValue({ message: "disk full" });
    await pickColor("#aa0000");
    await close();
    expect(document.body.textContent).toContain(t.workspace.unsavedTitle);
    await answer(t.workspace.goBack);
    expect(api.confirmClose).not.toHaveBeenCalled();
    await close();
    await answer(t.workspace.closeWithoutSaving);
    expect(api.confirmClose).toHaveBeenCalledTimes(1);
  });

  describe("custom CSS", () => {
    const rejected = "</style>";
    const withCss = (customCSS: string) => expect.objectContaining({ customCSS });
    const press = (label: string) => click(Array.from(host.querySelectorAll("button")).find((button) => button.textContent?.trim().startsWith(label)));
    const toMedia = () => press(t.workspace.images);
    const onMedia = () => host.textContent!.includes("media-screen");
    const editor = () => EditorView.findFromDOM(host.querySelector<HTMLElement>(".cm-editor")!)!;
    const write = (css: string) => act(async () => { editor().dispatch({ changes: { from: 0, to: editor().state.doc.length, insert: css } }); });

    beforeEach(async () => {
      // CodeMirror measures text, which jsdom can't.
      Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
      vi.mocked(api.saveStyle).mockImplementation(async (style) => {
        if (style.customCSS.includes(rejected)) throw { message: "no HTML tags" };
        return {} as never;
      });
      await press(t.appearance.customCss);
      await vi.waitFor(() => expect(host.querySelector(".cm-editor")).not.toBeNull(), { timeout: 8_000 });
    });

    it.each([
      ["another screen", toMedia, onMedia],
      ["the Style tab", () => press(t.appearance.style), () => !!host.querySelector('input[type="color"]')],
    ])("is saved without Apply on leaving for %s", async (_, leave, went) => {
      await write("body { color: red }");
      expect(api.saveStyle).not.toHaveBeenCalled();
      await leave();
      expect(api.saveStyle).toHaveBeenCalledWith(withCss("body { color: red }"));
      expect(went()).toBe(true);
    });

    describe.each([
      ["applied", () => press(t.appearance.apply)],
      ["not applied", async () => {}],
    ])("that is rejected, %s", (_, apply) => {
      beforeEach(async () => {
        await write(rejected);
        await apply();
        await toMedia();
      });

      it("keeps the person there with the text and a message", () => {
        expect(onMedia()).toBe(false);
        expect(editor().state.doc.toString()).toBe(rejected);
        expect(useStore.getState().toasts[0]).toMatchObject({ title: t.appearance.couldntApply, body: "no HTML tags" });
      });

      it("can be undone and then left", async () => {
        vi.mocked(api.saveStyle).mockClear();
        await write("");
        await toMedia();
        expect(onMedia()).toBe(true);
        expect(api.saveStyle).not.toHaveBeenCalled();
      });

      it("can be corrected and then left", async () => {
        await write("p { margin: 0 }");
        await toMedia();
        expect(onMedia()).toBe(true);
        expect(api.saveStyle).toHaveBeenLastCalledWith(withCss("p { margin: 0 }"));
      });
    });
  });
});
