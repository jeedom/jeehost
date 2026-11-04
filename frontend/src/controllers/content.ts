// Keep text nodes stable and defer only the content being selected. Status
// polling and controls elsewhere on the page continue to update normally.
const deferredContent = new Map<Node, () => void>();
export function cancelContentUpdate(node: Node) { deferredContent.delete(node); }
export function containsSelection(node: Node) {
  const selection = window.getSelection();
  if (!selection || selection.isCollapsed) return false;
  for (let i = 0; i < selection.rangeCount; i++) {
    if (selection.getRangeAt(i).intersectsNode(node)) return true;
  }
  return false;
}
export function updateContent(node: Node, render: () => void) {
  deferredContent.delete(node);
  if (containsSelection(node)) deferredContent.set(node, render);
  else render();
}
export function setText(node: Node, value: unknown) {
  const text = value == null ? '' : String(value);
  // Most fields are unchanged between polls. Skip selection work as well as DOM
  // writes, and discard a deferred value when the latest value returns to this text.
  if (node.textContent === text) { deferredContent.delete(node); return; }
  updateContent(node, () => { if (node.textContent !== text) node.textContent = text; });
}
export function setChildren(node: Element, children: Node[] = []) {
  updateContent(node, () => {
    if (node.childNodes.length === children.length && children.every((child, i) => child.isEqualNode(node.childNodes[i]))) return;
    node.replaceChildren(...children);
  });
}
document.addEventListener('selectionchange', () => {
  for (const [node, render] of deferredContent) {
    if (!containsSelection(node)) {
      deferredContent.delete(node);
      if (node.isConnected) render();
    }
  }
});
