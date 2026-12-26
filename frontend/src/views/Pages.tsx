import { useEffect, useMemo, useRef, useState } from "react";
import { FileText, FolderInput } from "lucide-react";
import { api, type TreeNode } from "../api";
import { findNode, findTranslation, useStore } from "../store";
import { Dialog } from "../ui";
import { holds, PageTree } from "./PageTree";
import { PageEditor, type PageEditorHandle } from "./PageEditor";
import { t } from "../i18n";

export function PagesView({ initial }: { initial?: string }) {
  const { site, pageListHidden, changes, refresh, go, flushAll, error } = useStore();
  const [selected, setSelected] = useState<string | undefined>(initial);
  const [moving, setMoving] = useState<string | null>(null);
  const [running, setRunning] = useState(0);
  const picking = useRef(false);
  const editor = useRef<PageEditorHandle>(null);
  useEffect(() => { if (initial) setSelected(initial); }, [initial]);
  useEffect(() => {
    const f = (e: Event) => setMoving((e as CustomEvent).detail);
    window.addEventListener("pageroom:move", f);
    return () => window.removeEventListener("pageroom:move", f);
  }, []);
  const changed = useMemo(() => new Set(changes.map((c) => c.path)), [changes]);
  if (!site) return null;
  const labels = site.info.sections ?? {};
  const labelFor = (s: TreeNode) => labels[s.path.split("/").pop() ?? ""]?.label || s.title;

  const open = async (p: string) => { if (await go({ kind: "pages", path: p })) setSelected(p); };
  const afterChange = async (p?: string) => {
    await refresh();
    if (p) open(p);
  };

  /**
   * Runs something that moves or rewrites page files, then brings the editor up to date.
   * Resolves to false, without running it, when there are unsaved edits.
   */
  const move = async (node: TreeNode, run: (movedTo: (path: string) => void) => Promise<void>) => {
    if (!(await flushAll())) return false;
    // Anything typed now would be saved to where the page no longer is.
    setRunning((count) => count + 1);
    let newPath = node.path;
    try {
      // A run that fails halfway may still have moved the page.
      try {
        await run((path) => { newPath = path; });
      } finally {
        await refresh();
        // Asks the editor, since another page may have been opened while the move ran.
        const current = editor.current?.path;
        if (current) {
          const next = movedPath(current, node, newPath);
          if (next === current) await editor.current?.sync();
          else await open(next);
        }
      }
    } finally {
      setRunning((count) => count - 1);
    }
    return true;
  };

  const afterDelete = (isDeleted: (path: string) => boolean) => {
    // Asks the editor, since another page may have been opened while the delete ran.
    if (editor.current && isDeleted(editor.current.path)) {
      editor.current.discard();
      setSelected(undefined);
    }
    refresh();
  };

  return (
    <div className={"pages-layout" + (pageListHidden && selected ? " no-tree" : "")}>
      {!(pageListHidden && selected) && <PageTree tree={site.tree} selected={selected} languages={site.info.languages ?? []} changed={changed} onOpen={open} onChanged={afterChange} onDeleted={(node) => afterDelete((path) => holds(node, path))} onMove={move} labelFor={labelFor} />}
      <div style={{ minWidth: 0, minHeight: 0 }} inert={running > 0}>
        {selected ? (
          <PageEditor key={selected} ref={editor} path={selected} onPathChange={(p) => afterChange(p)} onRename={async (rename) => {
            const node = findTranslation(site.tree, selected)?.node ?? findNode(site.tree, selected)!;
            await move(node, async (movedTo) => movedTo(await rename()));
          }} onDeleted={() => {
            // Deleting a page takes its translations with it.
            const translations = findTranslation(site.tree, selected)?.node.translations ?? [];
            afterDelete((path) => path === selected || translations.some((translation) => translation.path === path));
          }} />
        ) : (
          <div className="empty" style={{ marginTop: 60 }}>
            <div className="art"><FileText size={28} /></div>
            <h3>{t.pages.chooseTitle}</h3>
            <p>{t.pages.chooseHint}</p>
          </div>
        )}
      </div>
      {moving && (
        <MoveDialog
          tree={site.tree}
          labelFor={labelFor}
          onClose={() => setMoving(null)}
          onPick={async (section) => {
            // The dialog is still open while the move runs, so it can be picked from again.
            if (picking.current) return;
            picking.current = true;
            const close = () => setMoving((current) => (current === moving ? null : current));
            try {
              const ran = await move(findNode(site.tree, moving)!, async (movedTo) => {
                movedTo(await api.movePage(moving, section));
                close();
              });
              if (!ran) close();
            } catch (e) { error(e); } finally { picking.current = false; }
          }}
        />
      )}
    </div>
  );
}

/** Where the file at path is after node has moved to newPath. */
function movedPath(path: string, node: TreeNode, newPath: string) {
  if (newPath === node.path || !holds(node, path)) return path;
  if (node.kind === "section") return newPath + path.slice(node.path.length);
  const language = node.translations?.find((translation) => translation.path === path)?.language;
  const moved = findTranslation(useStore.getState().site!.tree, newPath)?.node.translations;
  return moved?.find((translation) => translation.language === language)?.path ?? newPath;
}

function MoveDialog({ tree, onClose, onPick, labelFor }: { tree: TreeNode; onClose: () => void; onPick: (s: string) => void; labelFor: (s: TreeNode) => string }) {
  const sections: { node: TreeNode; depth: number }[] = [];
  const walk = (n: TreeNode, d: number) => { sections.push({ node: n, depth: d }); n.children?.filter((c) => c.kind === "section").forEach((c) => walk(c, d + 1)); };
  walk(tree, 0);
  return (
    <Dialog open onClose={onClose} title={t.pages.moveTitle} description={t.pages.moveDescription}>
      <div className="card list" style={{ maxHeight: 360, overflow: "auto" }}>
        {sections.map(({ node, depth }) => (
          <div key={node.path} className="list-item clickable" style={{ paddingLeft: 14 + depth * 18 }} onClick={() => onPick(node.path)}>
            <FolderInput size={15} className="dim" /> {depth === 0 ? t.pages.topLevel : labelFor(node)}
          </div>
        ))}
      </div>
    </Dialog>
  );
}
