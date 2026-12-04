// Turns GitHub's alert syntax, which the pages in docs/ use so they read well
// on GitHub, into Fumadocs callouts:
//
//   > [!NOTE]            -> <Callout type="info" title="Note">
//   > Text of the note.
//
// NOTE, TIP, IMPORTANT, WARNING and CAUTION are GitHub's five kinds.
import type { Root, RootContent, Paragraph, Text } from 'mdast';

const kinds: Record<string, { type: string; title: string }> = {
  NOTE: { type: 'info', title: 'Note' },
  TIP: { type: 'idea', title: 'Tip' },
  IMPORTANT: { type: 'warn', title: 'Important' },
  WARNING: { type: 'warning', title: 'Warning' },
  CAUTION: { type: 'error', title: 'Caution' },
};

function visit(node: { children?: RootContent[] }) {
  const children = node.children;
  if (!children) return;
  for (let i = 0; i < children.length; i++) {
    const child = children[i];
    if (child.type === 'blockquote') {
      const first = child.children[0] as Paragraph | undefined;
      const text = first?.type === 'paragraph' ? (first.children[0] as Text | undefined) : undefined;
      const marker = text?.type === 'text' ? text.value.match(/^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*/) : null;
      if (first && text && marker) {
        const kind = kinds[marker[1]];
        text.value = text.value.slice(marker[0].length);
        if (text.value === '') first.children.shift();
        const body = first.children.length === 0 ? child.children.slice(1) : child.children;
        children[i] = {
          type: 'mdxJsxFlowElement',
          name: 'Callout',
          attributes: [
            { type: 'mdxJsxAttribute', name: 'type', value: kind.type },
            { type: 'mdxJsxAttribute', name: 'title', value: kind.title },
          ],
          children: body,
        } as unknown as RootContent;
        continue;
      }
    }
    visit(child as { children?: RootContent[] });
  }
}

export function remarkGithubAlerts() {
  return (tree: Root) => visit(tree);
}
