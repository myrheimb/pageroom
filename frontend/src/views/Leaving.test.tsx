import { createRoot, type Root } from "react-dom/client";
import { act } from "react";
import type { Editor } from "@tiptap/core";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Workspace } from "./Workspace";
import { api } from "../api";
import { useStore } from "../store";
import type { TreeNode } from "../api";
import { t } from "../i18n";

const drag = vi.hoisted(() => ({ end: (() => {}) as (event: unknown) => unknown }));

vi.mock("../api", () => ({
  api: Object.fromEntries(
    ["getPage", "savePage", "getSite", "getTree", "getChanges", "sync", "deletePage", "movePage", "reorderPages", "renameSlug", "addTranslation", "history", "stopPreview", "confirmClose"].map((name) => [name, vi.fn()]),
  ),
  on: () => () => {},
  resolveImageRef: (src: string) => src,
  siteFileURL: (path: string) => "/files/" + path,
  translate: (error: unknown) => error,
}));
vi.mock("@dnd-kit/core", async (importOriginal) => {
  const original = await importOriginal<typeof import("@dnd-kit/core")>();
  return {
    ...original,
    DndContext: (props: React.ComponentProps<typeof original.DndContext>) => {
      drag.end = props.onDragEnd as typeof drag.end;
      return <original.DndContext {...props} />;
    },
  };
});
vi.mock("../ui", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../ui")>()),
  ask: { prompt: vi.fn(async () => "renamed"), confirm: vi.fn(async () => true) },
  Menu: ({ items }: { items: { label?: string; run?: () => void }[] }) => (
    <>{items.map((item, index) => item.label && <button key={index} onClick={item.run}>{item.label}</button>)}</>
  ),
}));
vi.mock("./Dashboard", () => ({ Dashboard: () => null }));
vi.mock("./Media", () => ({ MediaView: () => <div>media-screen</div> }));
vi.mock("./Preview", () => ({ PreviewPane: () => null, SitePreview: () => null }));
vi.mock("./Menus", () => ({ MenusView: () => null }));
vi.mock("./Appearance", () => ({ AppearanceView: () => null }));
vi.mock("./Settings", () => ({ SettingsView: () => null }));
vi.mock("./History", () => ({ HistoryDialog: () => <div>history-dialog</div> }));
vi.mock("../dialogs/Publish", () => ({ PublishDialog: () => <div>publish-dialog</div>, ConflictResolver: () => null }));
vi.mock("../dialogs/WordPress", () => ({ ImportReport: () => null }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const node = (path: string, title: string, extra: Partial<TreeNode> = {}): TreeNode => ({ path, kind: "page", title, draft: false, weight: 0, bundle: false, url: "/" + title + "/", ...extra });
const about = node("content/about.md", "About", {
  translations: [{ language: "en", path: "content/about.md", url: "/about/" }, { language: "ja", path: "content/about.ja.md", url: "/ja/about/" }],
});
const tree = node("content", "Home", {
  kind: "section",
  url: "/",
  children: [
    about,
    node("content/news.md", "News"),
    node("content/posts", "Posts", { kind: "section", children: [node("content/posts/trip.md", "Trip")] }),
    node("content/archive", "Archive", { kind: "section", children: [] }),
  ],
});
const site = { info: { title: "Bakery", baseURL: "", languages: ["en", "ja", "nb"], prefs: {} }, git: { remote: "origin" }, tree };

const page = (path: string, body = "") => ({ path, url: "/" + path + "/", isSection: false, fields: { title: path }, keys: ["title"], body, hash: "h1" });
const files: Record<string, string> = {};

let host: HTMLElement;
let root: Root;

const settle = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const editor = () => (host.querySelector(".prose-editor") as HTMLElement & { editor: Editor }).editor;
const text = () => host.querySelector(".prose-editor")?.textContent;
const openPath = () => host.querySelector(".page-url .mono")?.textContent;
const type = (words: string) => act(async () => { editor().commands.insertContent(words); });
const click = async (element: Element | undefined | null) => {
  await act(async () => (element as HTMLElement).click());
  await settle();
};
const button = (label: string, scope: ParentNode = document) =>
  Array.from(scope.querySelectorAll("button")).find((candidate) => candidate.textContent?.trim().startsWith(label));
const row = (title: string) => Array.from(host.querySelectorAll('[role="treeitem"]')).find((candidate) => candidate.querySelector(".tname")?.textContent === title)!;

/** Makes the next save wait until the returned function is called. */
function holdSave() {
  let release = () => {};
  vi.mocked(api.savePage).mockImplementationOnce((request) => new Promise((resolve) => {
    release = () => {
      files[request.path] = request.body!;
      resolve(page(request.path, request.body) as never);
    };
  }));
  return () => act(async () => { release(); await vi.advanceTimersByTimeAsync(0); });
}

const saved = (words: string) => expect.objectContaining({ path: "content/about.md", body: expect.stringContaining(words) });

beforeEach(async () => {
  vi.useFakeTimers();
  vi.clearAllMocks();
  for (const path of Object.keys(files)) delete files[path];
  vi.mocked(api.getPage).mockImplementation(async (path) => page(path, files[path]) as never);
  vi.mocked(api.savePage).mockImplementation(async (request) => {
    if (request.body !== undefined) files[request.path] = request.body;
    return page(request.path, request.body) as never;
  });
  vi.mocked(api.getSite).mockResolvedValue(site as never);
  vi.mocked(api.getTree).mockResolvedValue(tree as never);
  vi.mocked(api.getChanges).mockResolvedValue([]);
  vi.mocked(api.sync).mockResolvedValue({ state: "up-to-date" } as never);
  vi.mocked(api.deletePage).mockResolvedValue(undefined);
  vi.mocked(api.movePage).mockResolvedValue("content/posts/about.md");
  vi.mocked(api.renameSlug).mockResolvedValue("content/renamed.md");
  vi.mocked(api.reorderPages).mockResolvedValue(undefined as never);
  vi.mocked(api.addTranslation).mockResolvedValue("content/about.nb.md");
  vi.mocked(api.stopPreview).mockResolvedValue(undefined as never);
  useStore.setState({ site: site as never, view: { kind: "pages", path: "content/about.md" }, toasts: [], publishOpen: false, flushers: new Set() });
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  await act(async () => root.render(<Workspace />));
  await settle();
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("leaving a page right after typing", () => {
  it("saves before opening another page", async () => {
    await type("sourdough");
    expect(api.savePage).not.toHaveBeenCalled();
    await click(row("News"));
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
    expect(openPath()).toBe("/content/news.md/");
  });

  it("saves before opening another screen", async () => {
    await type("sourdough");
    await click(button(t.workspace.images));
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
    expect(host.textContent).toContain("media-screen");
  });

  it("saves before opening another language", async () => {
    await type("sourdough");
    await click(button("ja", host.querySelector('.editor-toolbar [role="group"]')!));
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
    expect(openPath()).toBe("/content/about.ja.md/");
  });

  it("stays open until the save has finished", async () => {
    const release = holdSave();
    await type("sourdough");
    await click(row("News"));
    expect(openPath()).toBe("/content/about.md/");
    expect(api.getPage).not.toHaveBeenCalledWith("content/news.md");
    await release();
    expect(openPath()).toBe("/content/news.md/");
  });

  it("also saves what is typed while that save runs", async () => {
    const release = holdSave();
    await type("sourdough");
    await click(row("News"));
    await type(" and rye");
    await release();
    expect(api.savePage).toHaveBeenLastCalledWith(saved("sourdough and rye"));
    expect(openPath()).toBe("/content/news.md/");
  });

  it("keeps every caller waiting for text typed while a save runs", async () => {
    const releaseFirst = holdSave();
    const releaseSecond = holdSave();
    await type("sourdough");
    await click(row("News"));
    await type(" and rye");
    await click(button(t.workspace.publish));
    await releaseFirst();
    expect(openPath()).toBe("/content/about.md/");
    expect(host.textContent).not.toContain("publish-dialog");
    await releaseSecond();
    expect(openPath()).toBe("/content/news.md/");
    expect(host.textContent).toContain("publish-dialog");
  });

  it("goes where the person asked last", async () => {
    const releaseFirst = holdSave();
    const releaseSecond = holdSave();
    await type("sourdough");
    await click(row("News"));
    await type(" and rye");
    await click(button(t.workspace.images));
    await releaseFirst();
    await releaseSecond();
    expect(host.textContent).toContain("media-screen");
    expect(useStore.getState().view).toEqual({ kind: "media" });
  });

  it("waits for a save that was already running before reopening the page", async () => {
    const release = holdSave();
    await type("sourdough");
    await act(async () => { await vi.advanceTimersByTimeAsync(900); });
    await click(button(t.workspace.images));
    expect(host.textContent).not.toContain("media-screen");
    await release();
    expect(host.textContent).toContain("media-screen");
    vi.mocked(api.getPage).mockClear();
    await click(button(t.workspace.pages));
    await click(row("About"));
    expect(api.getPage).toHaveBeenCalledWith("content/about.md");
    expect(text()).toContain("sourdough");
  });

  it("publishes only after the save has finished", async () => {
    const release = holdSave();
    await type("sourdough");
    await act(async () => { await vi.advanceTimersByTimeAsync(900); });
    await click(button(t.workspace.publish));
    await click(button(t.workspace.images));
    expect(host.textContent).not.toContain("publish-dialog");
    expect(host.textContent).not.toContain("media-screen");
    await release();
    expect(host.textContent).toContain("publish-dialog");
    expect(host.textContent).toContain("media-screen");
  });
});

describe("leaving when the save does not go through", () => {
  const leave = {
    "another page": () => click(row("News")),
    "another screen": () => click(button(t.workspace.images)),
    "another language": () => click(button("ja", host.querySelector('.editor-toolbar [role="group"]')!)),
    "adding a language": () => click(button("+ nb")),
    "page history": () => click(host.querySelector(`[aria-label="${t.pageEditor.history}"]`)),
    "publishing": () => click(button(t.workspace.publish)),
    "switching site": () => click(button(t.workspace.switchSite)),
  };
  const stayed = () => {
    expect(openPath()).toBe("/content/about.md/");
    expect(text()).toContain("sourdough");
    expect(api.addTranslation).not.toHaveBeenCalled();
    expect(host.textContent).not.toContain("history-dialog");
    expect(host.textContent).not.toContain("publish-dialog");
    expect(useStore.getState().site).not.toBeNull();
  };

  it.each(Object.entries(leave))("stays with a message after a failed save: %s", async (_, go) => {
    vi.mocked(api.savePage).mockRejectedValue({ code: "io", message: "disk full" });
    await type("sourdough");
    await go();
    stayed();
    expect(host.textContent).toContain(t.pageEditor.notSaved);
    expect(useStore.getState().toasts[0]).toMatchObject({ title: t.pageEditor.couldntSave, body: "disk full" });
  });

  it.each(Object.entries(leave))("stays with a question when the page changed on disk: %s", async (_, go) => {
    vi.mocked(api.savePage).mockRejectedValue({ code: "changed-on-disk" });
    await type("sourdough");
    await go();
    stayed();
    expect(document.body.textContent).toContain(t.pageEditor.conflictTitle);
  });

  it("can be left after reloading a page that is gone", async () => {
    vi.mocked(api.savePage).mockRejectedValue({ code: "io", message: "gone" });
    await type("sourdough");
    await click(row("News"));
    vi.mocked(api.getPage).mockRejectedValueOnce({ message: "gone" });
    await click(button(t.pageEditor.reloadFromDisk));
    await click(button(t.workspace.images));
    expect(host.textContent).toContain("media-screen");
  });
});

describe("moving right after typing", () => {
  const pickPosts = () => click(Array.from(document.querySelectorAll(".dialog .list-item")).find((item) => item.textContent?.includes("Posts")));
  const moveFromMenu = async () => {
    await click(button(t.pageTree.moveToSection, row("About")));
    await pickPosts();
  };
  const dragTo = async (moved: object, target: string) => {
    await act(async () => { void drag.end({ active: { data: { current: { node: moved } } }, over: { id: target } }); });
    await settle();
  };
  const moves = {
    "move to section": [moveFromMenu, api.movePage],
    "drag into a folder": [() => dragTo(about, "into:content/posts"), api.movePage],
    "drag to reorder": [() => dragTo(about, "end:content"), api.reorderPages],
    "drag the folder that holds it": [() => dragTo(tree.children![2]!, "into:content/archive"), api.movePage],
    "change address": [() => click(button(t.pageTree.changeAddress, row("About"))), api.renameSlug],
  } as const;

  it.each(Object.entries(moves))("waits for the save: %s", async (_, [move, call]) => {
    const release = holdSave();
    await type("sourdough");
    await move();
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
    expect(call).not.toHaveBeenCalled();
    await release();
    expect(call).toHaveBeenCalled();
  });

  it.each(Object.entries(moves))("does not move when the save fails: %s", async (_, [move, call]) => {
    vi.mocked(api.savePage).mockRejectedValue({ code: "io", message: "disk full" });
    await type("sourdough");
    await move();
    expect(api.savePage).toHaveBeenCalled();
    expect(call).not.toHaveBeenCalled();
    expect(text()).toContain("sourdough");
    expect(document.querySelector(".dialog")).toBeNull();
  });

  it("closes the move dialog after the move", async () => {
    await moveFromMenu();
    expect(api.movePage).toHaveBeenCalledWith("content/about.md", "content/posts");
    expect(document.querySelector(".dialog")).toBeNull();
  });

  it("keeps the move dialog open when the move fails", async () => {
    vi.mocked(api.movePage).mockRejectedValueOnce({ message: "name taken" });
    await moveFromMenu();
    expect(document.querySelector(".dialog")).not.toBeNull();
    expect(useStore.getState().toasts[0]).toMatchObject({ body: "name taken" });
    await pickPosts();
    expect(api.movePage).toHaveBeenCalledTimes(2);
    expect(document.querySelector(".dialog")).toBeNull();
  });

  it("moves once when the folder is picked again while saving", async () => {
    const release = holdSave();
    await type("sourdough");
    await moveFromMenu();
    await pickPosts();
    await release();
    expect(api.movePage).toHaveBeenCalledTimes(1);
  });
});

describe("changing the address from the side panel", () => {
  it("does not change it when the save fails", async () => {
    await click(row("Trip"));
    vi.mocked(api.savePage).mockRejectedValue({ code: "io", message: "disk full" });
    await type("sourdough");
    await click(button(t.pageSettings.change, host.querySelector(".editor-layout aside")!));
    expect(api.savePage).toHaveBeenCalled();
    expect(api.renameSlug).not.toHaveBeenCalled();
    expect(text()).toContain("sourdough");
  });
});

describe("deleting right after typing", () => {
  const inTree = (label: string, title: string) => click(button(label, row(title)));
  const inEditor = () => click(button(t.pageEditor.deletePage, host.querySelector(".editor-toolbar")!));
  const deleteAbout = {
    "from the tree": () => inTree(t.pageTree.deletePage, "About"),
    "from the editor": inEditor,
  };
  const deletions = {
    "the open page from the tree": [() => settle(), () => inTree(t.pageTree.deletePage, "About")],
    "the open page in another language": [() => click(button("ja", host.querySelector('.editor-toolbar [role="group"]')!)), () => inTree(t.pageTree.deletePage, "About")],
    "the folder that holds it": [() => click(row("Trip")), () => inTree(t.pageTree.deleteSection, "Posts")],
    "the open page from the editor": [() => settle(), inEditor],
  } as const;
  const closedAndFree = async () => {
    expect(host.querySelector(".prose-editor")).toBeNull();
    expect(host.textContent).toContain(t.pages.chooseTitle);
    await click(row("News"));
    expect(openPath()).toBe("/content/news.md/");
    await click(button(t.workspace.images));
    expect(host.textContent).toContain("media-screen");
  };
  /** Makes the delete wait until the returned function is called. */
  const holdDelete = () => {
    let release = () => {};
    vi.mocked(api.deletePage).mockImplementationOnce(() => new Promise((resolve) => { release = () => resolve(); }));
    return () => act(async () => { release(); await vi.advanceTimersByTimeAsync(0); });
  };

  it.each(Object.entries(deletions))("closes the editor: %s", async (_, [open, remove]) => {
    await open();
    const release = holdDelete();
    await type("sourdough");
    await remove();
    await type(" and rye");
    const saves = vi.mocked(api.savePage).mock.calls.length;
    await release();
    await act(async () => { await vi.advanceTimersByTimeAsync(900); });
    expect(api.deletePage).toHaveBeenCalledTimes(1);
    expect(api.savePage).toHaveBeenCalledTimes(saves);
    await closedAndFree();
  });

  it.each(Object.entries(deleteAbout))("saves what was typed before deleting %s", async (_, remove) => {
    const release = holdSave();
    await type("sourdough");
    await remove();
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
    expect(api.deletePage).not.toHaveBeenCalled();
    await release();
    expect(api.deletePage).toHaveBeenCalledWith("content/about.md");
  });

  it("deletes a page that can't be saved", async () => {
    vi.mocked(api.savePage).mockRejectedValue({ code: "io", message: "disk full" });
    await type("sourdough");
    await inTree(t.pageTree.deletePage, "About");
    expect(api.deletePage).toHaveBeenCalledWith("content/about.md");
    await closedAndFree();
  });

  it("keeps the editor open when another page is deleted", async () => {
    await type("sourdough");
    await inTree(t.pageTree.deletePage, "News");
    await inTree(t.pageTree.deleteSection, "Posts");
    expect(openPath()).toBe("/content/about.md/");
    expect(text()).toContain("sourdough");
    await act(async () => { await vi.advanceTimersByTimeAsync(900); });
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
  });

  it.each(Object.entries(deleteAbout))("leaves a page opened during the delete alone: %s", async (_, remove) => {
    const release = holdDelete();
    await remove();
    await click(row("News"));
    await type("sourdough");
    await release();
    expect(openPath()).toBe("/content/news.md/");
    await act(async () => { await vi.advanceTimersByTimeAsync(900); });
    expect(api.savePage).toHaveBeenCalledWith(expect.objectContaining({ path: "content/news.md" }));
  });

  it.each(Object.entries(deleteAbout))("closes a translation opened during the delete: %s", async (_, remove) => {
    const release = holdDelete();
    await remove();
    await click(button("ja", host.querySelector('.editor-toolbar [role="group"]')!));
    expect(openPath()).toBe("/content/about.ja.md/");
    await release();
    await closedAndFree();
  });
});
