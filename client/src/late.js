// Weftwood streaming late sections ("weft-late").
import { activateTree, deactivate } from "./index.js";

const S = "<weft-late shell>", H = "data-weft-hold";
let on, navd;

const parse = (s) => Document.parseHTMLUnsafe(s);
const fail = () => document.documentElement.setAttribute("data-weft-late", "failed");

// Chrome shows a section while it is arriving, so islands wait for its end.
const go = () => {
  document.documentElement.removeAttribute(H);
  activateTree();
};

// Finds the markers of a section and stops the islands between them. In browsers
// that leave <template for> to this module they are comments. Ids end in "-", so
// none is the start of another.
const find = (id) => {
  const w = document.createTreeWalker(document, 192);
  for (let n, o; (n = w.nextNode()); ) if (n.data.includes(`name="${id || "w:"}`)) {
    if (!id) return 1;
    if (o && n.parentNode === o.parentNode) {
      document.documentElement.toggleAttribute(H, o.nodeType < 8);
      for (let e = o; (e = e.nextSibling) !== n; ) if (e.querySelectorAll)
        for (const i of [e, ...e.querySelectorAll("[data-island]")].reverse()) try { deactivate(i); } catch (x) { reportError(x); }
      return [o, n];
    }
    o = n;
  }
};

// Without markers, the page is another one by now.
const swap = (t) => {
  const [o, n] = find(t.getAttribute("for")) || [];
  t.remove();
  if (o) {
    // Late work redirected to the address in the title of this <noscript>. The
    // sections that are still missing are no failure.
    if (t.title) return (navd = !location.replace(t.title));
    while (o.nextSibling !== n) o.nextSibling.remove();
    o.replaceWith(t.content);
    n.remove();
    go();
  }
};

/** Register <weft-late> for streamed initial document loads. */
export function startLate() {
  on || (on = 1, customElements.define("weft-late", class extends HTMLElement {
    async connectedCallback() {
      const id = this.getAttribute("for");
      const t = this.previousElementSibling;
      this.remove();
      if (id) {
        // One stands before the section and one after it. No markers: Chrome placed it.
        t?.getAttribute("for") === id ? swap(t) : find(id) || go();
      } else {
        for (const s of document.head.querySelectorAll("[type=module]"))
          if (!s.async && s.src.startsWith(origin + "/")) await import(s.src).catch(reportError);
        activateTree();
      }
    }
  }));
  const check = () => {
    navd || find() && fail();
    go();
  };
  document.readyState > "i" ? addEventListener("DOMContentLoaded", check) : check();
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
        parts = buf.split("</weft-late>");
        buf = parts.pop();
        for (let p of parts) if ((p = parse(p).querySelector("template,noscript")) && swap(p)) return;
        if (r.done) return find() && fail();
      }
    } catch { sig.aborted || fail(); }
  }];
}
