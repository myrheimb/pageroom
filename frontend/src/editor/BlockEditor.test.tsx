import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import { BlockEditor, type BlockEditorHandle } from "./BlockEditor";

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
