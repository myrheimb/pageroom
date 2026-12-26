import { createRoot, type Root } from "react-dom/client";
import { act } from "react";
import type { Editor } from "@tiptap/core";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Workspace } from "./Workspace";
import { api } from "../api";
import { ask, AskHost } from "../ui";
import { useStore } from "../store";
import type { TreeNode } from "../api";
import { setLanguage, t } from "../i18n";

const drag = vi.hoisted(() => ({ end: (() => {}) as (event: unknown) => unknown }));

const events = vi.hoisted(() => new Map<string, () => void>());
const dialogs = vi.hoisted(() => ({} as { ask: typeof import("../ui").ask }));

vi.mock("../api", () => ({
  api: Object.fromEntries(
    ["getPage", "savePage", "getSite", "getTree", "getChanges", "sync", "deletePage", "movePage", "reorderPages", "renameSlug", "addTranslation", "history", "stopPreview", "holdClose", "confirmClose", "showWindow", "importMediaData"].map((name) => [name, vi.fn()]),
  ),
  on: (event: string, callback: () => void) => {
    events.set(event, callback);
    return () => events.delete(event);
  },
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
vi.mock("../ui", async (importOriginal) => {
  const original = await importOriginal<typeof import("../ui")>();
  dialogs.ask = original.ask;
  return {
    ...original,
    ask: { prompt: vi.fn(async () => "renamed"), confirm: vi.fn(async () => true) },
    Menu: ({ items }: { items: { label?: string; run?: () => void }[] }) => (
      <>{items.map((item, index) => item.label && <button key={index} onClick={item.run}>{item.label}</button>)}</>
    ),
  };
});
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
  vi.mocked(api.holdClose).mockResolvedValue(undefined);
  vi.mocked(api.confirmClose).mockResolvedValue(undefined);
  vi.mocked(api.showWindow).mockResolvedValue(undefined);
  useStore.setState({ site: site as never, view: { kind: "pages", path: "content/about.md" }, toasts: [], publishOpen: false, flushers: new Set() });
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
  await act(async () => root.render(<><Workspace /><AskHost /></>));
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

const close = async () => {
  await act(async () => { events.get("app:closing")!(); });
  await settle();
};
const questions = () => Array.from(document.querySelectorAll(".dialog h2")).filter((heading) => heading.textContent === t.workspace.unsavedTitle);

describe("closing the app right after typing", () => {
  beforeEach(() => { vi.mocked(ask.confirm).mockImplementation(dialogs.ask.confirm); });
  afterEach(async () => {
    const unanswered = button(t.workspace.goBack);
    if (unanswered) await click(unanswered);
    vi.mocked(ask.confirm).mockImplementation(async () => true);
    setLanguage("en");
  });

  it("saves before closing, however long that takes", async () => {
    const release = holdSave();
    await type("sourdough");
    await close();
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(api.holdClose).toHaveBeenCalled();
    expect(api.savePage).toHaveBeenCalledWith(saved("sourdough"));
    expect(api.confirmClose).not.toHaveBeenCalled();
    await release();
    expect(api.confirmClose).toHaveBeenCalledTimes(1);
    expect(questions()).toHaveLength(0);
  });

  const failures = {
    "a failed save": { code: "io", message: "disk full" },
    "a page changed on disk": { code: "changed-on-disk" },
  };

  describe.each(Object.entries(failures))("after %s", (_, failure) => {
    beforeEach(async () => {
      vi.mocked(api.savePage).mockRejectedValue(failure);
      await type("sourdough");
      await close();
    });

    it("stays open and asks", () => {
      expect(questions()).toHaveLength(1);
      expect(api.showWindow).toHaveBeenCalled();
      expect(api.confirmClose).not.toHaveBeenCalled();
    });

    it("goes back to the page with the text", async () => {
      await click(button(t.workspace.goBack));
      expect(questions()).toHaveLength(0);
      expect(text()).toContain("sourdough");
      expect(api.confirmClose).not.toHaveBeenCalled();
    });

    it("closes without saving", async () => {
      await click(button(t.workspace.closeWithoutSaving));
      expect(api.confirmClose).toHaveBeenCalledTimes(1);
    });

    it("asks again when closing again after going back", async () => {
      await click(button(t.workspace.goBack));
      await close();
      expect(questions()).toHaveLength(1);
      expect(api.holdClose).toHaveBeenCalledTimes(2);
      expect(api.confirmClose).not.toHaveBeenCalled();
    });

    it("asks once when closing again during the question", async () => {
      await close();
      expect(questions()).toHaveLength(1);
      await click(button(t.workspace.closeWithoutSaving));
      expect(api.confirmClose).toHaveBeenCalledTimes(1);
    });
  });

  it("asks in Japanese", async () => {
    setLanguage("ja");
    vi.mocked(api.savePage).mockRejectedValue({ code: "io", message: "disk full" });
    await type("sourdough");
    await close();
    expect(document.body.textContent).toContain("保存されていない変更があります");
    expect(button("保存せずに終了")).toBeDefined();
    expect(button("編集に戻る")).toBeDefined();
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

describe("keeping text through a move", () => {
  /** A small fake of the site folder, so a save to a path or version that is gone fails as it would. */
  let versions: Record<string, number>;
  let moved: TreeNode;
  const startPaths = ["content/about.md", "content/about.ja.md", "content/news.md", "content/posts/trip.md"];
  const relocate = (node: TreeNode, from: string, to: string): TreeNode => {
    const moved = (path: string) => path === from || path.startsWith(from + "/") ? to + path.slice(from.length) : path;
    return { ...node, path: moved(node.path), translations: node.translations?.map((translation) => ({ ...translation, path: moved(translation.path) })), children: node.children?.map((child) => relocate(child, from, to)) };
  };
  const rename = (from: string, to: string) => {
    for (const path of Object.keys(versions)) {
      if (path !== from && !path.startsWith(from + "/")) continue;
      const target = to + path.slice(from.length);
      versions[target] = versions[path]! + 1; // moving adds an alias to the file
      files[target] = files[path]!;
      delete versions[path];
      delete files[path];
    }
    moved = relocate(moved, from, to);
    vi.mocked(api.getSite).mockResolvedValue({ ...site, tree: moved } as never);
  };
  /** Renames a page file and its Japanese translation, and returns the new path of the one asked for. */
  const moveFiles = (path: string, to: (file: string) => string) => {
    const primary = path.replace(".ja.md", ".md");
    for (const file of [primary, primary.replace(".md", ".ja.md")]) if (file in versions) rename(file, to(file));
    return to(path);
  };

  beforeEach(() => {
    moved = tree;
    versions = Object.fromEntries(startPaths.map((path) => [path, 1]));
    for (const path of startPaths) files[path] = "";
    vi.mocked(api.getPage).mockImplementation(async (path) => {
      if (!(path in versions)) throw { message: "gone" };
      return { ...page(path, files[path]), hash: "h" + versions[path] } as never;
    });
    vi.mocked(api.savePage).mockImplementation(async (request) => {
      if (!(request.path in versions) || request.baseHash !== "h" + versions[request.path]) throw { code: "changed-on-disk" };
      if (request.body !== undefined) files[request.path] = request.body;
      versions[request.path]!++;
      return { ...page(request.path, files[request.path]), hash: "h" + versions[request.path] } as never;
    });
    vi.mocked(api.movePage).mockImplementation(async (path, section) => {
      const into = (file: string) => section + file.slice(file.lastIndexOf("/"));
      if (path.endsWith(".md")) return moveFiles(path, into);
      rename(path, into(path));
      return into(path);
    });
    vi.mocked(api.renameSlug).mockImplementation(async (path) => moveFiles(path, (file) => file.replace(/[^/.]+(?=(\.ja)?\.md$)/, "renamed")));
    vi.mocked(api.reorderPages).mockImplementation(async (paths) => {
      for (const path of paths) if (path in versions) versions[path]!++;
    });
  });

  const nothing = async () => {};
  const inJapanese = () => click(button("ja", host.querySelector('.editor-toolbar [role="group"]')!));
  const inTrip = () => click(row("Trip"));
  const dragTo = async (moved: object, target: string) => {
    await act(async () => { void drag.end({ active: { data: { current: { node: moved } } }, over: { id: target } }); });
    await settle();
  };
  const moveFromMenu = async () => {
    await click(button(t.pageTree.moveToSection, row("About")));
    await click(Array.from(document.querySelectorAll(".dialog .list-item")).find((item) => item.textContent?.includes("Posts")));
  };
  const fromTree = () => click(button(t.pageTree.changeAddress, row("About")));
  const fromSidePanel = () => click(button(t.pageSettings.change, host.querySelector(".editor-layout aside")!));
  const posts = tree.children![2]!;

  const moves = {
    "move to section": [nothing, moveFromMenu, "content/posts/about.md"],
    "move to section, translation open": [inJapanese, moveFromMenu, "content/posts/about.ja.md"],
    "drag into a folder": [nothing, () => dragTo(about, "into:content/posts"), "content/posts/about.md"],
    "drag into a folder, translation open": [inJapanese, () => dragTo(about, "into:content/posts"), "content/posts/about.ja.md"],
    "drag the folder that holds it": [inTrip, () => dragTo(posts, "into:content/archive"), "content/archive/posts/trip.md"],
    "drag to reorder": [nothing, () => dragTo(about, "end:content"), "content/about.md"],
    "drag to reorder into another folder": [nothing, () => dragTo(about, "end:content/posts"), "content/posts/about.md"],
    "change address": [nothing, fromTree, "content/renamed.md"],
    "change address, translation open": [inJapanese, fromTree, "content/renamed.ja.md"],
    "change address from the side panel": [inTrip, fromSidePanel, "content/posts/renamed.md"],
  } as const;

  const keptAndSaves = async (path: string) => {
    expect(openPath()).toBe("/" + path + "/");
    expect(files[path]).toContain("sourdough");
    expect(text()).toContain("sourdough");
    await type(" and rye");
    await act(async () => { await vi.advanceTimersByTimeAsync(900); });
    expect(files[path]).toContain("and rye");
    expect(document.body.textContent).not.toContain(t.pageEditor.conflictTitle);
    expect(useStore.getState().toasts).toEqual([]);
  };

  it.each(Object.entries(moves))("has the text at the new path and keeps saving: %s", async (_, [open, move, path]) => {
    await open();
    await type("sourdough");
    await move();
    await keptAndSaves(path);
  });

  const locked = () => host.querySelector(".editor-layout")!.closest("[inert]") !== null;

  it.each([
    ["drag into a folder", () => dragTo(about, "into:content/posts"), api.movePage],
    ["change address from the side panel", fromSidePanel, api.renameSlug],
  ] as const)("takes no typing while the move runs: %s", async (_, move, call) => {
    if (call === api.renameSlug) await inTrip();
    let release = () => {};
    vi.mocked(call).mockImplementationOnce(() => new Promise((resolve) => { release = () => resolve("content/news.md"); }));
    await move();
    expect(locked()).toBe(true);
    await act(async () => { release(); await vi.advanceTimersByTimeAsync(0); });
    expect(locked()).toBe(false);
  });

  it("says so instead of adding pictures pasted just before the move", async () => {
    let finish = () => {};
    let release = () => {};
    vi.mocked(api.importMediaData).mockImplementationOnce(() => new Promise((resolve) => { finish = () => resolve({ ref: "one.jpg" } as never); }));
    vi.mocked(api.movePage).mockImplementationOnce(() => new Promise((resolve) => { release = () => resolve("content/posts/about.md"); }));
    const paste = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(paste, "clipboardData", { value: { files: ["one.jpg", "two.jpg"].map((name) => new File([name], name, { type: "image/jpeg" })), getData: () => "" } });
    await act(async () => { editor().view.dom.dispatchEvent(paste); });
    await act(() => vi.waitFor(() => expect(api.importMediaData).toHaveBeenCalled()));
    await dragTo(about, "into:content/posts");
    expect(locked()).toBe(true);
    await act(async () => { finish(); await vi.advanceTimersByTimeAsync(900); });
    expect(useStore.getState().toasts).toMatchObject(["one.jpg", "two.jpg"].map((name) => ({ kind: "error", title: t.pageEditor.couldntAdd(name) })));
    expect(api.importMediaData).toHaveBeenCalledTimes(1);
    expect(host.querySelector(".prose-editor img")).toBeNull();
    await act(async () => { release(); await vi.advanceTimersByTimeAsync(900); });
    expect(api.savePage).not.toHaveBeenCalledWith(expect.objectContaining({ body: expect.stringContaining("one.jpg") }));
  });

  it("follows a page that moved although putting it in order failed", async () => {
    vi.mocked(api.reorderPages).mockRejectedValueOnce({ message: "no" });
    await type("sourdough");
    await dragTo(about, "end:content/posts");
    expect(openPath()).toBe("/content/posts/about.md/");
    expect(files["content/posts/about.md"]).toContain("sourdough");
    expect(locked()).toBe(false);
  });

  it("stays on another page opened while the move ran", async () => {
    let release = () => {};
    const move = vi.mocked(api.movePage).getMockImplementation()!;
    vi.mocked(api.movePage).mockImplementationOnce((path, section) => new Promise((resolve) => { release = () => resolve(move(path, section)); }));
    await dragTo(about, "into:content/posts");
    await click(row("News"));
    await act(async () => { release(); await vi.advanceTimersByTimeAsync(0); });
    expect(openPath()).toBe("/content/news.md/");
  });
});
