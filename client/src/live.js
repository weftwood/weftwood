// Weftwood live blocks ("weft-live").
import { activateTree, deactivate, move } from "./index.js";

const PAUSE = "[data-weft-pause=live]";
let blocks = new Map(), paused, on, ctl, hide, wake, at, sure;
// How often to ask before trying a stream again, on a network that holds streams back.
let polls = 0, probe = 12, cut = 0;

const state = (s, el = document.documentElement) => s ? el.setAttribute("data-weft-live", s) : el.removeAttribute("data-weft-live");
const key = (n) => n.id || n.getAttribute?.("data-k");
const range = (b, out = []) => {
  for (let n = b.start; (n = n.nextSibling) !== b.end; ) out.push(n);
  return out;
};
const copy = (nodes) => nodes.map((n) => n.cloneNode(true));

const drop = (n) => {
  if (n.querySelectorAll) for (const e of [n, ...n.querySelectorAll("[data-island]")].reverse()) try { deactivate(e); } catch (x) { reportError(x); }
  n.remove();
};

// The page changes only where the server's new markup (b) differs from its last
// (a). So what visitors and scripts have changed stays: text in a field, an open
// menu, a class. Returns false for a node to replace.
const patch = (n, a, b) => {
  if (!a.getAttributeNames) { if (a.data !== b.data) n.data = b.data; return 1; }
  // isEqualNode is fast, but does not see what is in a template.
  if (a.isEqualNode(b) && (!(a.content || a.querySelector("template")) || a.outerHTML === b.outerHTML)) return 1;
  // An island renders itself. With other props, it starts again.
  if (a.dataset?.island || b.dataset?.island || a.content) return;
  // What someone is typing stays, too.
  const typing = n === document.activeElement && n.value !== a.defaultValue, text = b.defaultValue;
  for (const k of new Set([...a.getAttributeNames(), ...b.getAttributeNames()]))
    if (a.getAttribute(k) !== b.getAttribute(k)) b.hasAttribute(k) ? n.setAttributeNode(b.getAttributeNode(k).cloneNode()) : n.removeAttribute(k);
  // A custom element may have filled itself before the first look at it.
  if (sure || b.firstChild || !/-/.test(n.nodeName)) patchAll(n, [...n.childNodes], [...a.childNodes], [...b.childNodes], null);
  // Once a field has been used, its attributes alone do not change it.
  if (n.select && !typing && a.defaultValue !== text) n.value = text;
  if (a.defaultChecked !== b.defaultChecked) n.checked = b.defaultChecked;
  if (a.defaultSelected !== b.defaultSelected) n.selected = b.defaultSelected;
  return 1;
};

const patchAll = (parent, nodes, was, now, end) => {
  // Something else has added or removed nodes here, so replace them all.
  if (nodes.length !== was.length || nodes.some((n, i) => n.nodeName !== was[i].nodeName)) was = [];
  const from = new Map(), used = new Set(), kept = new Set();
  // Pairs the nodes that have the same ID, in order.
  const pair = (id) => {
    const ids = new Map();
    was.forEach((n, i) => {
      const k = !used.has(i) && id(n);
      if (k) ids.has(k) ? ids.get(k).push(i) : ids.set(k, [i]);
    });
    for (const n of now) {
      const i = from.has(n) ? null : ids.get(id(n))?.shift();
      if (i != null) from.set(n, i), used.add(i);
    }
  };
  const kind = (n) => !key(n) && n.nodeName + (n.dataset?.island || "");
  pair((n) => key(n) && n.nodeName + key(n));
  // Where nodes were added or removed, those that are as before stay.
  if (was.map(kind) + "" !== now.map(kind) + "") pair((n) => !key(n) && n.outerHTML);
  pair(kind);
  const out = now.map((n) => {
    const i = from.get(n);
    if (i == null || !patch(nodes[i], was[i], n)) return n;
    kept.add(nodes[i]);
    return nodes[i];
  });
  for (const n of nodes) kept.has(n) || drop(n);
  let at = nodes.find((n) => kept.has(n)) ?? end;
  for (const n of out) {
    // When the element after this one is next, this one goes further down, and only it moves.
    if (n === at || (n.getAttributeNames && at !== end && n === at.nextSibling)) at = n.nextSibling;
    else move(parent, n, at);
  }
};

const update = ([id, hash, html]) => {
  const b = blocks.get(id), parent = b?.end.parentNode;
  if (!parent?.isConnected) return;
  const r = document.createRange();
  r.selectNode(b.start); // so that a <tr> is parsed as part of its table
  const now = [...r.createContextualFragment(html).childNodes], was = copy(now);
  sure = b.sure;
  patchAll(parent, range(b), b.was, now, b.end);
  b.sure = 1;
  b.was = was;
  b.hash = hash;
  activateTree(parent);
};

const stop = () => { ctl?.abort(); ctl = null; wake?.(); };
const start = () => { ctl || paused || document.hidden || !blocks.size || run(); };

const run = async () => {
  const { signal } = (ctl = new AbortController());
  await 0; // nav.js sets the address after it has changed the page
  at = location.href.split("#")[0];
  for (let fails = 0; !signal.aborted; ) {
    const req = new AbortController(), once = polls > 0, t = Date.now();
    let timer, got, late;
    const limit = (ms) => { clearTimeout(timer); timer = setTimeout(() => { late = 1; req.abort(); }, ms); };
    signal.onabort = () => req.abort();
    limit(1e4);
    try {
      let has = "1";
      for (const b of blocks.values()) has += `,${b.id}:${b.hash}`;
      const res = await fetch(`${location.pathname}${location.search || "?"}&weft-live=${once ? "once" : "stream"}`, {
        // Without the list, which proxies could find too long, the server sends all blocks.
        headers: { "Weft-Live": has.length > 4e3 ? "1" : has }, cache: "no-store", signal: req.signal,
      });
      if (signal.aborted) return;
      if (res.status === 204) { // This page, or the visitor's access to it, is gone.
        ctl = null;
        clearTimeout(timer);
        return state("ended");
      }
      if (res.ok && /event-stream/.test(res.headers.get("content-type"))) {
        const rd = res.body.pipeThrough(new TextDecoderStream()).getReader();
        for (let buf = "", r; !(r = await rd.read()).done && !signal.aborted; ) {
          const parts = (buf += r.value).split("\n\n");
          buf = parts.pop();
          limit(5e4); // The server writes something every 20 seconds.
          if (!got) state("on");
          got = 1;
          fails = 0;
          for (const p of parts) if (p[0] === "d") try { update(JSON.parse(p.slice(6))); } catch (x) { reportError(x); }
        }
      }
    } catch {}
    clearTimeout(timer);
    req.abort();
    if (signal.aborted) return;
    if (!got) { fails++; state("off"); }
    const short = Date.now() - t < 5e3;
    if (got && !once) cut = short ? cut + 1 : 0;
    if (once && got) polls--;
    else if (once) polls = 0, probe = 12; // The server was gone, so this was not about streams.
    else if (got ? cut > 1 : late || fails > 1) {
      polls = probe;
      probe = Math.min(2 * probe, 360);
    } else if (!cut && got) probe = 12;
    // Not all visitors at the same time, after the server was gone.
    const ms = !got ? Math.random() * Math.min(3e4, 1e3 * 2 ** fails) : once || polls ? 5e3 : Math.random() * 2e3;
    await new Promise((r) => { wake = r; setTimeout(r, ms); });
  }
};

// Finds the blocks on the page, after it has changed and before its islands start.
const find = () => {
  const found = new Map(), w = document.createTreeWalker(document, 128);
  for (let n, start; (n = w.nextNode()); ) {
    const [, id, hash] = /^\/?w:v:([\w-]+):?(\w*)$/.exec(n.data) || [];
    if (!id) continue;
    if (!hash) start = n;
    else if (start?.data === "w:v:" + id && start.parentNode === n.parentNode) {
      let b = blocks.get(id);
      if (b?.end !== n) b = { id, hash, start, end: n }, b.was = copy(range(b));
      found.set(id, b);
    }
  }
  // A block in a layout can use the address, too.
  const same = at === location.href.split("#")[0] && found.size === blocks.size && [...found].every(([id, b]) => blocks.get(id) === b);
  blocks = found;
  mark();
  if (!same) {
    stop();
    blocks.size ? paused ? state("paused") : start() : state();
  }
};

const mark = () => {
  for (const b of document.querySelectorAll(PAUSE)) b.setAttribute("aria-pressed", !!paused);
};

/** Keep the live blocks of the page up to date. */
export function startLive() {
  if (on) return;
  on = 1;
  find();
  document.addEventListener("click", (e) => {
    if (!e.target.closest?.(PAUSE)) return;
    paused = !paused;
    mark();
    stop();
    paused && blocks.size ? state("paused") : start();
  });
  // Browsers allow six connections to a site over HTTP/1.1, for all tabs together.
  document.addEventListener("visibilitychange", () => {
    clearTimeout(hide);
    if (document.hidden) hide = setTimeout(stop, 1e4);
    else start();
  });
  addEventListener("pagehide", stop); // or the browser could not keep the page for Back
  addEventListener("pageshow", start);
  addEventListener("online", () => wake?.());
  addEventListener("weft:change", find);
}
