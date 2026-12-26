import { createRoot, type Root } from "react-dom/client";
import { act } from "react";
import type { Editor } from "@tiptap/core";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PageEditor } from "./PageEditor";
import { api } from "../api";
import { useStore } from "../store";
import { t } from "../i18n";

const events = vi.hoisted(() => ({ listeners: new Set<(paths: string[]) => unknown>() }));

vi.mock("../api", () => ({
  api: Object.fromEntries(["getPage", "savePage", "getTree", "getChanges", "importMedia", "importMediaData", "listMedia"].map((name) => [name, vi.fn()])),
  on: (event: string, listener: (paths: string[]) => unknown) => {
    if (event !== "files:dropped") return () => {};
    events.listeners.add(listener);
    return () => events.listeners.delete(listener);
  },
  resolveImageRef: (src: string) => src,
  siteFileURL: (path: string) => "/files/" + path,
  translate: (error: unknown) => error,
}));
vi.mock("./PageSettings", () => ({ PageSettings: () => null }));

// TipTap scrolls to the selection one frame after focus, and jsdom can't measure text for that scroll.
vi.stubGlobal("requestAnimationFrame", () => 0);
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement;
let root: Root;

const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
const editor = () => (host.querySelector(".prose-editor") as HTMLElement & { editor: Editor }).editor;
const pictures = () => {
  const sources: string[] = [];
  editor().state.doc.descendants((node) => { if (node.type.name === "image") sources.push(node.attrs.src); });
  return sources;
};
const selectPicture = () =>
  act(async () => {
    editor().state.doc.descendants((node, pos) => { if (node.type.name === "image") editor().commands.setNodeSelection(pos); });
  });
const drop = async (...names: string[]) => {
  await act(async () => { events.listeners.forEach((listener) => listener(names.map((name) => "/home/ola/" + name))); });
  await settle();
};
const paste = async (...names: string[]) => {
  const event = new Event("paste", { bubbles: true, cancelable: true });
  const files = names.map((name) => new File([name], name, { type: "image/jpeg" }));
  Object.defineProperty(event, "clipboardData", { value: { files, getData: () => "" } });
  await act(async () => { editor().view.dom.dispatchEvent(event); });

  // Reading a file takes jsdom a few timer turns.
  await act(() => vi.waitFor(() => expect(api.importMediaData).toHaveBeenCalledTimes(names.length)));
  await settle();
};
const click = async (label: string) => {
  await act(async () => Array.from(document.querySelectorAll("button")).find((button) => button.textContent?.trim().startsWith(label))!.click());
  await settle();
};
const imported = (paths: string[]) => ({
  imported: paths.map((path) => ({ name: path.split("/").pop()!, ref: path.split("/").pop()!, page: "content/a.md" })),
  failed: [],
});

const withLocation = (paths: string[]) => ({ ...imported(paths), imported: imported(paths).imported.map((picture) => ({ ...picture, stripped: true })) });

const notAdded = () => expect(useStore.getState().toasts).toMatchObject([{ kind: "error", title: t.pageEditor.couldntAdd("one.jpg") }]);

async function open(body: string, extra: { parseError?: string } = {}) {
  vi.mocked(api.getPage).mockResolvedValue({ path: "content/a.md", url: "/a/", isSection: false, fields: { title: "A" }, keys: ["title"], body, hash: "h1", ...extra } as never);
  await act(async () => root.render(<PageEditor path="content/a.md" onPathChange={() => {}} onRename={async () => {}} onDeleted={() => {}} />));
  await settle();
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.importMedia).mockImplementation(async (paths) => imported(paths) as never);
  vi.mocked(api.importMediaData).mockImplementation(async (name) => ({ name, ref: name, page: "content/a.md" }) as never);
  vi.mocked(api.listMedia).mockResolvedValue([]);
  vi.mocked(api.savePage).mockResolvedValue({ hash: "h2", fields: {} } as never);
  vi.mocked(api.getChanges).mockResolvedValue([]);
  useStore.setState({ toasts: [] });
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

const three = ["one.jpg", "two.jpg", "three.jpg"];
const places = {
  "an empty page": ["", () => {}],
  "the end of a paragraph": ["Hello\n", () => editor().commands.setTextSelection(6)],
  "the middle of a paragraph": ["Hello\n", () => editor().commands.setTextSelection(3)],
  "a selected word": ["Hello\n", () => editor().commands.setTextSelection({ from: 1, to: 6 })],
} as const;

describe("dropping pictures on a page", () => {
  it.each(Object.entries(places))("adds all of them in order: %s", async (_, [body, select]) => {
    await open(body);
    await act(async () => { select(); });
    await drop(...three);
    expect(pictures()).toEqual(three);
    expect(editor().state.doc.textContent).toBe(body.replace("\n", ""));
  });

  it.each([
    ["alone on the page", "![Old](old.jpg)\n"],
    ["above text", "![Old](old.jpg)\n\nHello\n"],
  ])("keeps a picture that was selected, %s", async (_, body) => {
    await open(body);
    await selectPicture();
    await drop(...three);
    expect(pictures()).toEqual(["old.jpg", ...three]);
  });

  it("goes to the image picker alone while that is open", async () => {
    await open("Hello\n");
    const before = editor().getHTML();
    await click(t.editor.coverAdd);
    await drop(...three);
    expect(api.importMedia).toHaveBeenCalledTimes(1);
    expect(api.importMedia).toHaveBeenCalledWith(three.map((name) => "/home/ola/" + name), "content/a.md");
    expect(editor().getHTML()).toBe(before);
  });

  it("says once that location details were removed from a picture dropped on the picker", async () => {
    vi.mocked(api.importMedia).mockImplementationOnce(async (paths) => withLocation(paths) as never);
    await open("");
    await click(t.editor.coverAdd);
    await drop("one.jpg");
    expect(useStore.getState().toasts).toMatchObject([{ kind: "info", title: t.pageEditor.imageAdded, body: t.pageEditor.privacyStripped }]);
  });

  it("says so instead of adding one to a page with a format problem", async () => {
    vi.mocked(api.importMedia).mockImplementationOnce(async (paths) => withLocation(paths) as never);
    await open("", { parseError: "bad front matter" });
    await drop("one.jpg");
    expect(api.importMedia).not.toHaveBeenCalled();
    notAdded();
  });

  it("goes to the page again after the picker is closed", async () => {
    await open("");
    await click(t.editor.coverAdd);
    await click(t.common.cancel);
    await drop("one.jpg");
    expect(pictures()).toEqual(["one.jpg"]);
  });

  it("still replaces a selected picture with Replace", async () => {
    vi.mocked(api.listMedia).mockResolvedValue([{ path: "content/new.jpg", name: "new.jpg", ref: "new.jpg", page: "content/a.md" }] as never);
    await open("![Old](old.jpg)\n");
    await selectPicture();
    await settle();
    await click(t.common.replace);
    await act(async () => document.querySelector<HTMLElement>(".media-tile")!.click());
    await click(t.mediaPicker.useThis);
    expect(pictures()).toEqual(["new.jpg"]);
  });

  it("says that location details were removed from an added picture", async () => {
    vi.mocked(api.importMedia).mockImplementationOnce(async (paths) => withLocation(paths) as never);
    await open("");
    await drop("one.jpg");
    expect(useStore.getState().toasts).toMatchObject([{ kind: "info", title: t.pageEditor.imageAdded, body: t.pageEditor.privacyStripped }]);
  });

  it("says so instead of adding one while the page is being moved", async () => {
    await open("");
    host.setAttribute("inert", "");
    await drop("one.jpg");
    expect(api.importMedia).not.toHaveBeenCalled();
    expect(pictures()).toEqual([]);
    notAdded();
  });

  it.each([
    ["a move starts", async () => host.setAttribute("inert", "")],
    ["the page is left", () => act(async () => root.render(null))],
  ])("says so when %s while one is imported", async (_, interrupt) => {
    let finish = () => {};
    vi.mocked(api.importMedia).mockImplementationOnce((paths) => new Promise((resolve) => { finish = () => resolve(withLocation(paths) as never); }));
    await open("");
    await drop("one.jpg");
    await interrupt();
    await act(async () => { finish(); });
    notAdded();
  });
});

describe("pasting picture files", () => {
  it.each(Object.entries(places).filter(([name]) => name !== "a selected word"))("adds all of them in order: %s", async (_, [body, select]) => {
    await open(body);
    await act(async () => { select(); });
    await paste(...three);
    expect(pictures()).toEqual(three);
    expect(editor().state.doc.textContent).toBe(body.replace("\n", ""));
  });

  it("replaces selected text with all of them", async () => {
    await open("Hello\n");
    await act(async () => { editor().commands.setTextSelection({ from: 1, to: 6 }); });
    await paste(...three);
    expect(pictures()).toEqual(three);
    expect(editor().state.doc.textContent).toBe("");
  });

  it.each([
    ["alone on the page", "![Old](old.jpg)\n"],
    ["above text", "![Old](old.jpg)\n\nHello\n"],
  ])("keeps a picture that was selected, %s", async (_, body) => {
    await open(body);
    await selectPicture();
    await paste(...three);
    expect(pictures()).toEqual(["old.jpg", ...three]);
  });

  it("keeps a divider that was selected", async () => {
    await open("Hello\n\n---\n");
    await act(async () => {
      editor().state.doc.descendants((node, pos) => { if (node.type.name === "horizontalRule") editor().commands.setNodeSelection(pos); });
    });
    await paste(...three);
    expect(pictures()).toEqual(three);
    expect(editor().getHTML()).toContain("<hr");
  });

  it("says so when the page is left while one is imported", async () => {
    let finish = () => {};
    vi.mocked(api.importMediaData).mockImplementationOnce(() => new Promise((resolve) => { finish = () => resolve({ ref: "one.jpg" } as never); }));
    await open("");
    await paste("one.jpg");
    await act(async () => root.render(null));
    await act(async () => { finish(); });
    await settle();
    notAdded();
  });
});
