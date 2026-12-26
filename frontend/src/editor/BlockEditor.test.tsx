import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import type { Editor } from "@tiptap/core";
import { describe, expect, it, vi } from "vitest";
import { BlockEditor, type BlockEditorHandle } from "./BlockEditor";
import { setLanguage, t } from "../i18n";

vi.stubGlobal("requestAnimationFrame", () => 0);
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

async function mount(markdown: string) {
  const onChange = vi.fn();
  const ref = createRef<BlockEditorHandle>();
  const host = document.createElement("div");
  document.body.append(host);
  await act(async () =>
    createRoot(host).render(
      <BlockEditor
        ref={ref}
        markdown={markdown}
        resolveImage={(src) => src}
        pickImage={async () => null}
        prompt={async () => null}
        addContactForm={async () => false}
        addPageBlock={async () => false}
        pasteImage={async () => null}
        onChange={onChange}
      />,
    ),
  );
  return { host, onChange, ref };
}

describe("opening a page", () => {
  it("doesn't report a change for a body with an inline image", async () => {
    const { onChange, ref } = await mount("Our story ![Ola](ola.jpg)\n");
    await act(async () => {
      ref.current!.focus();
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(onChange).not.toHaveBeenCalled();
  });

  it("reports an edit", async () => {
    const { host, onChange } = await mount("Our story ![Ola](ola.jpg) Ola N.\n");
    const paragraph = host.querySelector(".ProseMirror p")!;
    await act(async () => {
      paragraph.textContent = "Our story, edited";
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(onChange).toHaveBeenCalled();
  });
});

describe.each(["en", "ja"])("the block menu in %s", (language) => {
  /** Types on an empty page and returns the names in the block menu, in order. */
  const menu = async (typed: string) => {
    setLanguage(language);
    const { host } = await mount("");
    const { editor } = host.querySelector(".prose-editor") as HTMLElement & { editor: Editor };
    await act(async () => {
      editor.commands.insertContent(typed);
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    const names = Array.from(document.querySelectorAll(".slash .s-name"), (name) => name.textContent);
    await act(async () => {
      editor.commands.clearContent();
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    return names;
  };

  it("lists Button first for /button", async () => {
    expect((await menu("/button"))[0]).toBe(t.slash.button);
  });

  it("lists blocks found by their name before those found by their description", async () => {
    // The banner comes before the button in the menu, and only its description has the word.
    expect(await menu(language === "en" ? "/button" : "/ボタン")).toEqual([t.slash.button, t.slash.hero]);
  });
});
