// Weftwood enhanced navigation ("weft-nav").
import { start, activateTree, deactivate } from "./index.js";

const P = "data-weft-pending", S = "data-weft-slow";
const M = "meta[name],link[rel=modulepreload],script[type=module][src]";
const CSS = "[data-weft-announcer]{position:fixed;clip-path:inset(50%)}[tabindex='-1']:focus:not(:focus-visible){outline:none}";

let on, lock, reload, nid = 0, st = 0, ann, bid = "";
const loaded = new Set(), busy = new Set();

const U = (s, b = location.href) => new URL(s, b);
const http = (u) => /^https?:$/.test(u.protocol);
const same = (u) => http(u) && u.origin === location.origin;
const q = (r, s) => r.querySelector(s);
const qa = (r, s) => [...r.querySelectorAll(s)];
const ga = (e, k) => e?.getAttribute?.(k);
// A full load must not be intercepted again (it would loop on the same failure).
const leave = (u) => { lock = 1; location.assign(u); };

const chain = (r) => {
  const s = [], c = [], w = document.createTreeWalker(r, 128);
  for (let n, m; (n = w.nextNode()); ) if ((m = /^(\/)?w:l:([\w-]+)(?::([0-9a-f]{16}))?$/.exec(n.data))) {
    if (m[1]) {
      const t = s.pop();
      if (m[3] || !t || t[0] !== m[2] || t[2].parentNode !== n.parentNode) return;
      t[3] = n;
    } else {
      if (!m[3] || c.length - s.length) return;
      s.push((c[c.length] = [m[2], m[3], n]));
    }
  }
  return s.length ? 0 : c;
};

const range = (o, c) => {
  const out = [];
  for (let n = o.nextSibling; n && n !== c; n = n.nextSibling) out.push(n);
  return out;
};

const clear = (id, f) => {
  if (f) { busy.delete(f); f.toggleAttribute(P, false); }
  if (id == null || id === nid) {
    clearTimeout(st);
    const H = document.documentElement;
    H.toggleAttribute(P, false);
    H.toggleAttribute(S, false);
    if (id == null) { busy.forEach((x) => x.toggleAttribute(P, false)); busy.clear(); }
  }
};

function onNavigate(ev) {
  const d = document, { destination: dst, sourceElement: el, formData: fd, signal: sig, navigationType: nt } = ev;
  const dest = U(dst.url), form = fd && (el?.form || el?.closest?.("form"));
  const ft = ga(el, "formtarget") || el?.target || form?.target;
  if (
    lock || !ev.canIntercept || ev.hashChange || ev.downloadRequest || nt === "reload" ||
    (reload && !fd) || !same(dest) || /^\/(assets|__weft)\//.test(dest.pathname) ||
    el?.closest?.("[data-weft-nav=off]") || el?.hasAttribute?.("download") ||
    /\bexternal\b/i.test(el?.rel) || (ft && ft !== "_self")
  ) return;
  if (form && busy.has(form)) return ev.preventDefault();

  try { navigation.updateCurrentEntry({ state: { ...navigation.currentEntry?.getState(), s: [scrollX, scrollY] } }); } catch {}

  const saved = nt === "traverse" ? dst.getState()?.s : 0, prev = location.href, fid = form?.id;
  const mp = (ga(form && el !== form ? el : 0, "formenctype") || form?.enctype) === "multipart/form-data";
  const setURL = (u) => { if (u !== location.href) { lock = 1; try { history.replaceState(history.state, "", u); } finally { lock = 0; } } };
  // GET: retry as a full load. POST: never resubmit; restore the URL and tell the form.
  const fail = (u, go) => go ? leave(u) : (setURL(prev), form?.dispatchEvent(new Event("weft:error", { bubbles: true })));

  ev.intercept({
    scroll: "manual",
    focusReset: "manual",
    async handler() {
      const id = ++nid, H = d.documentElement, B = d.body, H0 = d.head, ad = (n) => d.adoptNode(n), addCSS = [];
      clearTimeout(st);
      H.toggleAttribute(P, true);
      H.toggleAttribute(S, false);
      st = setTimeout(() => id === nid && H.toggleAttribute(S, true), 120);
      if (form) { busy.add(form); form.toggleAttribute(P, true); }
      try {
        const res = await fetch(dest.href, {
          method: fd ? "POST" : "GET",
          headers: { "Weft-Nav": "1" },
          signal: sig,
          body: fd ? (mp ? fd : new URLSearchParams([...fd].filter(([, v]) => typeof v === "string"))) : undefined,
        }).catch(() => {});
        if (sig.aborted) return;
        if (!res) return fail(dest.href, !fd);

        const rd = res.headers.get("Weft-Redirect");
        if (rd) {
          try { const u = U(rd); if (http(u)) return leave(u.href); } catch {}
          return fail(dest.href, !fd);
        }
        // Response URLs carry no fragment; keep the link's (as browsers do).
        const fu = U(res.url || dest.href), go = !fd || res.redirected;
        if (!fu.hash) fu.hash = dest.hash;
        const url = fu.href;
        if (!same(fu) || !/text\/html/i.test(res.headers.get("content-type") || "")) return fail(url, go);
        const doc = new DOMParser().parseFromString(await res.text(), "text/html");
        if (sig.aborted) return;

        const nb = q(doc, "meta[name=weft-build]")?.content;
        if (!nb || (bid && nb !== bid)) {
          // New build: GET -> full load. A 422 still shows its errors, and the
          // next navigation is a full load.
          if (go || res.status !== 422) return fail(url, go);
          reload = 1;
        }

        const H1 = doc.head, waits = [];
        const css = new Map(qa(H0, "link[rel=stylesheet]").map((e) => [e.href, e]));
        for (const e of [...H1.children]) {
          if (e.rel === "stylesheet" && ga(e, "href")) {
            const u = U(ga(e, "href"), url).href;
            if (!css.delete(u)) {
              const l = ad(e);
              H0.append(l);
              addCSS.push(l);
              waits.push(new Promise((r) => { const t = setTimeout(r, 5e3); l.onload = l.onerror = () => (clearTimeout(t), r()); }));
            }
          } else if (e.type === "module" && ga(e, "src")) {
            const u = U(ga(e, "src"), url);
            if (same(u) && !loaded.has(u.href)) waits.push(import(u.href).then(() => loaded.add(u.href)));
          }
        }
        const ok = await Promise.all(waits).then(() => 1, () => 0);
        if (sig.aborted || !ok) { addCSS.forEach((l) => l.remove()); return !sig.aborted && fail(url, go); }

        d.title = doc.title;
        const mg = (e) => !(e.name ? /^(viewport|weft-build|weft-dev-)/.test(e.name) : ga(e, "src")?.startsWith("/__weft/"));
        const wb = q(H0, "meta[name=weft-build]");
        qa(H0, M).forEach((e) => mg(e) && e.remove());
        qa(H1, M).forEach((e) => mg(e) && (e.name && wb ? wb.before(ad(e)) : H0.append(ad(e))));

        const live = chain(B), next = chain(doc.body);
        let k = 0;
        if (live && next) while (k < live.length && k < next.length && live[k][0] === next[k][0] && live[k][1] === next[k][1]) k++;
        const out = k ? range(live[k - 1][2], live[k - 1][3]) : [...B.childNodes].filter((n) => n !== ann);
        const is = [];
        for (const n of out) if (n.nodeType === 1) {
          if (n.hasAttribute("data-island")) is.push(n);
          is.push(...qa(n, "[data-island]"));
        }
        for (let i = is.length; i--; ) try { deactivate(is[i]); } catch (e) { globalThis.reportError?.(e); }

        let box;
        if (!k) {
          ann.remove();
          for (const [a, b] of [[H, doc.documentElement], [B, doc.body]]) {
            for (const { name: ak } of [...a.attributes]) if (ak !== P && ak !== S && !b.hasAttribute(ak)) a.removeAttribute(ak);
            for (const { name: ak, value: av } of b.attributes) if (ga(a, ak) !== av) a.setAttribute(ak, av);
          }
          B.replaceChildren(...[...doc.body.childNodes].map(ad), ann);
          box = q(B, "main") || B;
        } else {
          out.forEach((n) => n.remove());
          live[k - 1][3].before(...range(next[k - 1][2], next[k - 1][3]).map(ad));
          box = live[k - 1][2].parentElement || B;
        }
        activateTree(k ? box : B);
        css.forEach((l) => l.remove());
        setURL(url);

        let tgt;
        if (res.status === 422) {
          const f = (fid && d.getElementById(fid)) || q(box, "form") || box;
          tgt = q(f, "[aria-invalid=true]") || q(f, "[role=alert]");
        } else {
          if (saved) scrollTo(...saved);
          else if (fu.hash[1]) try { tgt = d.getElementById(decodeURIComponent(fu.hash.slice(1))); } catch {}
          tgt ? tgt.scrollIntoView() : !saved && scrollTo(0, 0);
          tgt = tgt || (!saved && q(box, "[autofocus]")) || q(box, "h1") || box;
        }
        if (tgt) {
          if (tgt.tabIndex < 0 && !tgt.hasAttribute("tabindex")) {
            tgt.tabIndex = -1;
            tgt.addEventListener("blur", () => tgt.removeAttribute("tabindex"), { once: true });
          }
          tgt.focus({ preventScroll: res.status !== 422 });
        }
        ann.textContent = "";
        queueMicrotask(() => (ann.textContent = d.title));
      } finally {
        clear(id, form);
      }
    },
  });
}

/** Start islands and install enhanced navigation when Navigation API exists. */
export function startNav() {
  start();
  if (on || !globalThis.navigation) return;
  on = 1;
  const d = document;
  bid = q(d, "meta[name=weft-build]")?.content || "";
  qa(d, "script[type=module][src]").forEach((s) => loaded.add(s.src));
  try { const s = new CSSStyleSheet(); s.replaceSync(CSS); d.adoptedStyleSheets.push(s); } catch {}
  const t = d.createElement("template");
  t.innerHTML = '<div data-weft-announcer role=status aria-live=polite></div>';
  d.body?.append((ann = t.content.firstChild));
  addEventListener("pageshow", (e) => e.persisted && clear());
  navigation.addEventListener("navigate", onNavigate);
}
