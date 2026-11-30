import { createRoot } from "react-dom/client";
import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WordPressImport } from "./WordPress";
import { api, type WPSummary } from "../api";
import { t } from "../i18n";

vi.mock("../api", () => ({
  api: {
    pickWordPressFile: vi.fn(() => Promise.resolve("/exports/bakery.xml")),
    peekWordPress: vi.fn(),
    importWordPress: vi.fn(),
    createSiteFromWordPress: vi.fn(),
  },
  on: () => () => {},
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const summary: WPSummary = { title: "Bakery", link: "http://bakery.local/", posts: 1, pages: 1, drafts: 0, images: 2, comments: 0, menuItems: 0, elementorPages: 0, skipped: [] };

function button(label: string): HTMLButtonElement {
  const match = [...document.querySelectorAll("button")].find((element) => element.textContent?.includes(label));
  if (!match) throw new Error(`no button labelled ${label}`);
  return match;
}

function checkbox(label: string): HTMLInputElement | undefined {
  return [...document.querySelectorAll("label")].find((element) => element.textContent?.includes(label))?.querySelector("input") ?? undefined;
}

async function openSummary(peeked: WPSummary) {
  vi.mocked(api.peekWordPress).mockResolvedValue(peeked);
  const host = document.createElement("div");
  document.body.append(host);
  await act(async () => createRoot(host).render(<WordPressImport mode="existing" onClose={() => {}} />));
  await act(async () => button(t.wordpress.chooseFile).click());
}

afterEach(() => {
  document.body.innerHTML = "";
  vi.clearAllMocks();
});

describe("allowing downloads from a local site", () => {
  it("shows an unticked box for a local export", async () => {
    await openSummary({ ...summary, localHost: "bakery.local" });

    const box = checkbox(t.wordpress.allowLocalHost("bakery.local"));
    expect(box).toBeDefined();
    expect(box!.checked).toBe(false);
  });

  it("hides the box when the export is not local", async () => {
    await openSummary(summary);

    expect(checkbox(t.wordpress.downloadImages)).toBeDefined();
    expect(document.body.textContent).not.toContain(t.wordpress.localHostHint);
  });

  it("hides the box when downloads are unticked", async () => {
    await openSummary({ ...summary, localHost: "bakery.local" });

    await act(async () => checkbox(t.wordpress.downloadImages)!.click());

    expect(checkbox(t.wordpress.allowLocalHost("bakery.local"))).toBeUndefined();
  });

  it("sends the choice with the import", async () => {
    vi.mocked(api.importWordPress).mockResolvedValue({ posts: 0, pages: 0, drafts: 0, images: 0, files: 0, menuItems: 0, comments: 0 });
    await openSummary({ ...summary, localHost: "bakery.local" });

    await act(async () => checkbox(t.wordpress.allowLocalHost("bakery.local"))!.click());
    await act(async () => button(t.wordpress.import).click());

    expect(api.importWordPress).toHaveBeenCalledWith("/exports/bakery.xml", true, true);
  });
});
