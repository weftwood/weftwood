// Weftwood styles from data ("weft-style"). The generated CSS reads a variable
// such as --share from the attribute data-style-share with a typed attr(). This
// does the same in browsers that do not have it.
export function startStyle(names) {
  if (CSS.supports("width", "attr(x type(*))")) return;
  const attrs = names.map((n) => "data-style-" + n), any = attrs.map((a) => `[${a}]`).join();
  const set = (el, a) => {
    const name = "--" + a.slice(11), v = el.getAttribute(a);
    el.style.removeProperty(name);
    // Data must not load a file. With attr(), the browser sees to that.
    if (v !== null && !/\\|(url|src|image|set)\(/i.test(v)) el.style.setProperty(name, v);
  };
  const all = (el) => {
    for (const e of [el, ...el.querySelectorAll(any)]) for (const a of attrs) if (e.hasAttribute(a)) set(e, a);
  };
  new MutationObserver((changes) => {
    for (const c of changes) {
      if (c.attributeName) set(c.target, c.attributeName);
      for (const n of c.addedNodes) if (n.getAttribute) all(n);
    }
  }).observe(document, { subtree: true, childList: true, attributeFilter: attrs });
  all(document.documentElement);
}
