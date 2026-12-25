import { useEffect, useMemo, useRef, useState } from "react";
import { FileText, FolderInput } from "lucide-react";
import { api, type TreeNode } from "../api";
import { findTranslation, useStore } from "../store";
import { Dialog } from "../ui";
import { holds, PageTree } from "./PageTree";
import { PageEditor, type PageEditorHandle } from "./PageEditor";
import { t } from "../i18n";

export function PagesView({ initial }: { initial?: string }) {
  const { site, pageListHidden, changes, refresh, go, flushAll, error } = useStore();
  const [selected, setSelected] = useState<string | undefined>(initial);
  const [moving, setMoving] = useState<string | null>(null);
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
      {!(pageListHidden && selected) && <PageTree tree={site.tree} selected={selected} languages={site.info.languages ?? []} changed={changed} onOpen={open} onChanged={afterChange} onDeleted={(node) => afterDelete((path) => holds(node, path))} labelFor={labelFor} />}
      <div style={{ minWidth: 0, minHeight: 0 }}>
        {selected ? (
          <PageEditor key={selected} ref={editor} path={selected} onPathChange={(p) => afterChange(p)} onDeleted={() => {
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
              if (!(await flushAll())) return close();
              const np = await api.movePage(moving, section);
              close();
              await afterChange(selected === moving ? np : undefined);
            } catch (e) { error(e); } finally { picking.current = false; }
          }}
        />
      )}
    </div>
  );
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
