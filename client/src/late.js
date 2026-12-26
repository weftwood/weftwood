// Weftwood streaming late sections ("weft-late").
import { activateTree, deactivate } from "./index.js";

const E = "weft-late", K = "data-" + E, Q = `[${K}]`, W = "w:a:", S = `<${E} shell></${E}>`;
let on, navd;

const ga = (e, k) => e.getAttribute(k);
const qa = (r, s) => r.querySelectorAll(s);
const parse = (s) => Document.parseHTMLUnsafe(s);
const fail = () => document.head.parentNode.setAttribute(K, "failed");

const find = (id) => {
  const b = document.body, w = b && document.createTreeWalker(b, 128), tag = W + id;
  for (let n, o; w && (n = w.nextNode()); ) {
    if (!id && n.data.startsWith(W)) return 1;
    if (n.data === tag) o = n;
    else if (o && n.data === "/" + tag && n.parentNode === o.parentNode) return [o, n];
  }
};

const swap = (t) => {
  if (!t || !t.content) return;
  const pair = find(ga(t, K));
  t.remove();
  if (!pair) return;
  const [o, c] = pair, p = o.parentNode;
  for (let n = o.nextSibling, x; n; n = x) {
    x = n === c ? 0 : n.nextSibling;
    if (n.querySelectorAll) {
      const a = [n, ...qa(n, "[data-island]")];
      for (let i = a.length; i--; ) try { deactivate(a[i]); } catch (e) { reportError(e); }
    }
    n.remove();
  }
  o.before(t.content);
  o.remove();
  activateTree(p);
};

/** Register <weft-late> for streamed initial document loads. */
export function startLate() {
  const d = document;
  on || (on = 1, customElements.define(E, class extends HTMLElement {
    async connectedCallback() {
      const id = ga(this, "for");
      this.remove();
      if (id) {
        for (const t of qa(d, Q)) if (ga(t, K) === id) return swap(t);
      } else if (ga(this, "shell") != null) {
        for (const s of qa(d.head, "[type=module]"))
          if (!s.async && s.src.startsWith(origin + "/")) await import(s.src).catch(reportError);
        activateTree();
      }
    }
  }));
  const check = () => !navd && find() && fail();
  d.readyState > "i" ? addEventListener("DOMContentLoaded", check) : check();
}

/** Read the shell of a streamed navigation response and return a background pump. */
export async function readShell(res) {
  navd = 1;
  const rd = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = "", r, parts;
  try {
    while ((parts = buf.split(S)).length < 2) {
      if ((r = await rd.read()).done) return [parse(buf)];
      buf += r.value;
    }
  } catch { return []; }
  buf = parts[1];
  return [parse(parts[0]), async (sig) => {
    sig.onabort = () => rd.cancel().catch(() => 0);
    try {
      for (r = {}; !sig.aborted; r = await rd.read()) {
        buf += r.value || "";
        parts = buf.split(`</${E}>`);
        buf = parts.pop();
        for (const p of parts) swap(qa(parse(p), Q)[0]);
        if (r.done) return find() && fail();
      }
    } catch { sig.aborted || fail(); }
  }];
}
