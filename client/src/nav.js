// Weftwood enhanced navigation ("weft-nav").
import { start, activateTree, deactivate } from "./index.js";

const P = "data-weft-pending", S = "data-weft-slow", F = "data-weft-failed";
const A = "link[rel=stylesheet],link[rel=modulepreload],script[type=module][src]";
const M = "[name],[property],[rel=canonical],[rel=alternate],[type*=ld],link[rel=modulepreload],script[type=module][src]";
const CSS = "[data-weft-announcer]{position:fixed;clip-path:inset(50%)}[tabindex='-1']:focus:not(:focus-visible){outline:none}::view-transition{pointer-events:none}";

let lock, reload, nid = 0, st, ann, la;
// The build that this page came from. Without one, the browser navigates.
let bid;
// The link under the pointer, its hover timer, and the one prefetched page.
let link, hover, pf;
// The form that onSubmit is sending: { el, fd }.
let sent;
// The history entry and the address of the page that is shown, while the browser is
// already at another entry. So both are right, too, after a navigation that was stopped.
let shown;
// The module that keeps what people typed, once a page has had a field.
let fields;
const look = () => fields || (q(document, "input,textarea,select") && import("./fields.js").then((m) => (fields = m), () => {}));
// The text about a form that could not be sent.
let note;
const loaded = new Set(), busy = new Set(), warm = new Set();
// URLs not to prefetch. The value is true for what is no page of this app, such as
// a download, which the browser opens itself.
const never = new Map();

const U = (s, b = location.href) => new URL(s, b);
const http = (u) => /^https?:$/.test(u?.protocol);
const same = (u) => http(u) && u.origin === location.origin;
const q = (r, s) => r.querySelector(s);
const qa = (r, s) => [...r.querySelectorAll(s)];
const ga = (e, k) => e?.getAttribute?.(k);
const key = (u) => u.pathname + u.search;
// Firefox sets the async property of every script it parses in a detached page.
const lazy = (e) => e.hasAttribute("async");
const html = (r) => /text\/html/i.test(r.headers.get("content-type"));
// Unlike DOMParser, this keeps declarative shadow roots.
const parse = async (r) => Document.parseHTMLUnsafe(await r.text());
// Links and forms the browser handles itself.
const skip = (el, u, target) =>
  !same(u) || /^\/(assets|__weft)\//.test(u.pathname) || el?.closest?.("[data-weft-nav=off]") ||
  el?.hasAttribute?.("download") || /\bexternal\b/i.test(el?.rel) || (target && target !== "_self");
// A full load must not be intercepted again (it would loop on the same failure).
// If it saves a file, or the visitor stops it, this page goes on.
const leave = (u) => { lock = 1; location.assign(u); lock = 0; };
const say = (s) => { ann.textContent = ""; queueMicrotask(() => (ann.textContent = s)); };
const closeMenus = () => qa(document, ":popover-open:not([popover=manual])").forEach((e) => e.hidePopover());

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

// The @view-transition rule that applies, as for page loads by the browser: the
// last one outside media queries that do not match.
const rule = (rules, last) => {
  for (const r of rules) try {
    if (r.navigation) last = r;
    else if (r.cssRules && !r.selectorText && matchMedia(r.media?.mediaText || "").matches) last = rule(r.cssRules, last);
  } catch {} // a stylesheet from another origin
  return last;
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

const drop = () => { clearTimeout(hover); pf?.c.abort(); pf = null; };
const fresh = () => pf && Date.now() - pf.t < 1e4;

const prefetch = (a) => {
  const u = URL.parse(ga(a, "href"), document.baseURI);
  if (!u) return;
  const k = key(u), net = navigator.connection;
  if (
    reload || skip(a, u, ga(a, "target")) || a.closest("[data-weft-prefetch=off]") ||
    k === key(location) || never.has(k) || net?.saveData || /2g/.test(net?.effectiveType)
  ) return;
  drop();
  const c = new AbortController();
  pf = { k, c, t: Date.now() };
  pf.r = fetch(u.href, { headers: { "Weft-Nav": "prefetch" }, signal: c.signal }).then(async (res) => {
    // Only a page the server lets us keep; anything else waits for the click.
    if (!res.ok || !html(res) || /no-store/i.test(res.headers.get("cache-control"))) {
      never.set(k, res.headers.has("Weft-Redirect"));
      return c.abort();
    }
    const doc = await parse(res);
    // Put the scripts and styles this page lacks in the HTTP cache.
    qa(document.head, A).forEach((e) => warm.add(e.href || e.src));
    for (const e of qa(doc.head, A)) {
      const f = U(ga(e, "href") || ga(e, "src"), res.url);
      if (same(f) && !warm.has(f.href)) {
        warm.add(f.href);
        fetch(f.href).then((r) => r.blob()).catch(() => {});
      }
    }
    return [res, doc];
  }).catch(() => {});
};

// Resting on a link or pressing it loads its page; leaving it forgets the page.
const onPointer = (e) => {
  const a = e.type === "pointercancel" ? 0 : e.target.closest?.("a[href]");
  if (a !== link) {
    drop();
    link = a;
    if (a) hover = setTimeout(prefetch, 65, a);
  }
  if (a && e.type === "pointerdown" && !e.button && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) && !fresh()) {
    clearTimeout(hover);
    prefetch(a);
  }
};

// Once Safari's Navigation API sees a form, form-action 'self' also blocks later
// links to other origins of the same site, such as app.example.com to
// example.com. So there, send forms as calls to navigate().
const onSubmit = (e) => {
  const f = e.target, el = e.submitter || f, at = (k) => ga(e.submitter, "form" + k) ?? ga(f, k);
  const m = at("method"), post = /^post$/i.test(m), a = at("action"), u = a ? U(a, document.baseURI) : U("");
  if (e.defaultPrevented || lock || (reload && !post) || /^dialog$/i.test(m) || skip(el, u, at("target"))) return;
  e.preventDefault();
  const fd = new FormData(f, e.submitter);
  if (!post) u.search = new URLSearchParams([...fd].map(([k, v]) => [k, v.name ?? v]));
  sent = { el, fd: post && fd };
  try {
    const r = navigation.navigate(u.href);
    for (const k in r) r[k].catch(() => {});
  } finally { sent = 0; }
};

function onNavigate(ev) {
  const d = document, { destination: dst, signal: sig, navigationType: nt } = ev;
  const { el, fd } = sent || { el: ev.sourceElement, fd: ev.formData };
  const dest = U(dst.url), form = fd && (el?.form || el?.closest?.("form"));
  const ft = ga(el, "formtarget") || el?.target || form?.target;
  if (
    lock || !ev.canIntercept || (ev.hashChange && !sent) || ev.downloadRequest || nt === "reload" ||
    (!fd && (reload || never.get(key(dest)))) || skip(el, dest, ft)
  ) {
    // The browser goes there itself, also after leave(). If it only saves a file, this
    // page stays, but the menu that the link was in closes.
    if (!dst.sameDocument) closeMenus();
    return;
  }
  if (form && busy.has(form)) return ev.preventDefault();

  try { navigation.updateCurrentEntry({ state: { ...navigation.currentEntry?.getState(), s: [scrollX, scrollY] } }); } catch {}

  // Use the prefetched page once, or forget it.
  const hit = !fd && fresh() && pf.k === key(dest) && pf;
  if (hit) { pf = null; sig.addEventListener("abort", () => hit.c.abort()); }
  drop();

  const dir = nt === "traverse" && dst.index < navigation.currentEntry.index ? "back" : "forward";
  const saved = nt === "traverse" ? dst.getState()?.s : 0, prev = (shown ||= [navigation.currentEntry?.key, location.href])[1];
  const mp = (ga(form && el !== form ? el : 0, "formenctype") || form?.enctype) === "multipart/form-data";
  const setURL = (u) => { if (u !== location.href) { lock = 1; try { history.replaceState(history.state, "", u); } finally { lock = 0; } } };
  // GET: retry as a full load. POST: never resubmit; restore the URL and tell the form.
  const fail = (u, go) => {
    if (go) return leave(u);
    setURL(prev);
    fields?.keep(shown[0]);
    shown = 0;
    if (!form?.dispatchEvent(new Event("weft:error", { bubbles: true, cancelable: true }))) return;
    note = d.createElement("p");
    note.setAttribute(F, "");
    note.textContent = ga(form.closest(`[${F}-text]`), F + "-text") ||
      "Something went wrong, and this may not be saved. Please try again." + (mp && [...fd.values()].some((v) => v.name) ? " A smaller file may help." : "");
    el !== form && el.isConnected ? el.before(note) : form.append(note);
    say(note.textContent);
  };

  ev.intercept({
    scroll: "manual",
    focusReset: "manual",
    async handler() {
      const id = ++nid, H = d.documentElement, B = d.body, H0 = d.head, addCSS = [];
      la?.abort();
      const ac = new AbortController();
      // setURL ends this navigation too, but the page may still be streaming.
      sig.addEventListener("abort", () => lock || ac.abort());
      let streaming;
      clearTimeout(st);
      H.toggleAttribute(P, true);
      H.toggleAttribute(S, false);
      st = setTimeout(() => id === nid && H.toggleAttribute(S, true), 120);
      if (form) { note?.remove(); busy.add(form); form.toggleAttribute(P, true); }
      try {
        const got = hit && await hit.r;
        if (sig.aborted) return;
        const res = got ? got[0] : await fetch(dest.href, {
          method: fd ? "POST" : "GET",
          referrer: prev, // the address is the new one already
          headers: { "Weft-Nav": "1" },
          signal: ac.signal,
          body: fd ? (mp ? fd : new URLSearchParams([...fd].filter(([, v]) => typeof v === "string"))) : undefined,
        }).catch(() => {});
        // A page prefetched while a form was being sent may predate its effect.
        if (fd) { drop(); never.clear(); }
        if (sig.aborted) return;
        if (!res) return fail(dest.href, !fd);

        // Response URLs carry no fragment; keep the link's (as browsers do).
        const fu = U(res.url || dest.href), go = !fd || res.redirected;
        fu.hash = fu.hash || dest.hash;
        const url = fu.href;
        const to = res.headers.get("Weft-Redirect") || (!html(res) && go && url);
        if (to) {
          if (!http(URL.parse(to, url))) return fail(url, go);
          // No page of this app. The browser may save it as a file, and then this
          // page stays, so return to its history entry first.
          never.set(key(dest), true);
          lock = 1;
          if (nt === "push") await navigation.back().finished.catch(() => {});
          return leave(to);
        }
        if (!same(fu) || !html(res)) return fail(url, go);
        let doc, pump;
        if (got) doc = got[1];
        else if (res.headers.get("Weft-Late") && res.body) [doc, pump] = await (await import("./late.js")).readShell(res);
        else doc = await parse(res);
        if (sig.aborted) return;
        if (!doc) return fail(url, go);

        const nb = q(doc, "meta[name=weft-build]")?.content;
        // The page of the form that was sent: with errors (422), or a row more or less (200).
        const again = !go && (res.status === 422 || (nb && res.ok));
        if (nb !== bid) {
          // New build: GET -> full load. A form still shows its errors or rows, and
          // the next navigation is a full load.
          if (!again) return fail(url, go);
          reload = 1;
        }

        const H1 = doc.head, waits = [];
        const css = new Map(qa(H0, "link[rel=stylesheet]").map((e) => [e.href, e]));
        for (const e of [...H1.children]) {
          if (e.rel === "stylesheet" && ga(e, "href")) {
            const u = U(ga(e, "href"), url).href;
            if (!css.delete(u)) {
              H0.append(e); // this also adopts it
              addCSS.push(e);
              waits.push(new Promise((r) => { e.onload = e.onerror = r; setTimeout(r, 5e3); }));
            }
          } else if (e.type === "module" && ga(e, "src") && !lazy(e)) {
            const u = U(ga(e, "src"), url);
            if (same(u) && !loaded.has(u.href)) waits.push(import(u.href).then(() => loaded.add(u.href)));
          }
        }
        const ok = await Promise.all(waits).catch(() => 0);
        if (sig.aborted || !ok) { addCSS.forEach((l) => l.remove()); return !sig.aborted && fail(url, go); }

        const swap = () => {
          if (sig.aborted) return addCSS.forEach((l) => l.remove());
          // A new page has no open menu or dialog, not even one in a layout that stays.
          qa(d, "dialog:modal").forEach((e) => e.close());
          closeMenus();
          note?.remove();
          d.title = doc.title;
          // Of the form that was sent, or of the link that was used on the same page with
          // data-weft-scroll=off, the new page has a copy: the one with the same place among
          // those like it. An index over all forms would also count the one in a new toast.
          const me = again ? form : el?.closest?.("[data-weft-scroll=off]") && fu.pathname === U(prev).pathname && el;
          const like = (e) => again ? ga(e, "id") || ga(e, "method") + ga(e, "action") : e.textContent;
          // Without such an element, this looks for <undefined> and finds nothing.
          const copies = () => qa(d, me?.localName).filter((e) => like(e) === like(me));
          const nth = copies().indexOf(me), [left, top] = saved || (me ? [scrollX, scrollY] : [0, 0]);
          fields?.keep(shown[0], fd && go && form);
          fields?.turn(nt === "traverse" && navigation.currentEntry.key, again && form, res.ok);
          shown = 0;
          const mg = (e) => !(lazy(e) || /^(viewport|weft-build|weft-dev-|\/__weft\/)/.test(e.name || ga(e, "src")));
          qa(H0, M).filter(mg).forEach((e) => e.remove());
          q(H0, "meta[name=weft-build]").before(...qa(H1, M).filter(mg));

          const live = chain(B), next = chain(doc.body);
          let k = 0;
          while (live?.[k] && live[k][0] === next?.[k]?.[0] && live[k][1] === next[k][1]) k++;
          const out = k ? range(live[k - 1][2], live[k - 1][3]) : [...B.childNodes].filter((n) => n !== ann);
          const is = [];
          for (const n of out) if (n.nodeType === 1) {
            is.push(n, ...qa(n, "[data-island]")); // nothing happens to a node that is no island
          }
          for (const n of is.reverse()) try { deactivate(n); } catch (e) { reportError(e); }

          let box;
          if (!k) {
            ann.remove();
            for (const [a, b] of [[H, doc.documentElement], [B, doc.body]]) {
              for (const { name: ak } of [...a.attributes]) if (ak !== P && ak !== S && !b.hasAttribute(ak)) a.removeAttribute(ak);
              for (const { name: ak, value: av } of b.attributes) if (ga(a, ak) !== av) a.setAttribute(ak, av);
            }
            B.replaceChildren(...doc.body.childNodes, ann);
            box = q(B, "main") || B;
          } else {
            out.forEach((n) => n.remove());
            // The layouts that stay have their links marked for the old page.
            const cur = "data-weft-current", C = "aria-current", at = (a) => ga(a, cur) + ga(a, "href");
            const marks = new Map(qa(doc, `[${cur}]`).map((a) => [at(a), ga(a, C)]));
            for (const a of qa(B, `[${cur}]`)) marks.get(at(a)) ? a.setAttribute(C, marks.get(at(a))) : a.removeAttribute(C);
            live[k - 1][3].before(...range(next[k - 1][2], next[k - 1][3]));
            box = live[k - 1][2].parentElement || B;
          }
          H.removeAttribute("data-weft-late");
          H.removeAttribute("data-weft-hold"); // of a section that the old page was receiving
          const copy = copies()[nth];
          fields?.fill(copy);
          activateTree(k ? box : B);
          css.forEach((l) => l.remove());
          setURL(url);

          let tgt;
          if (again) {
            const f = copy || box; // the box if the form has another address now
            tgt = q(f, "[aria-invalid=true]") || q(f, "[role=alert]") || q(f, "[autofocus]");
          } else {
            if (!saved && fu.hash[1]) try { tgt = d.getElementById(decodeURIComponent(fu.hash.slice(1))); } catch {}
            tgt ? tgt.scrollIntoView() : scrollTo({ left, top, behavior: "instant" }); // as after a full load
            tgt = tgt || copy || (!saved && q(box, "[autofocus]:not(dialog *,[popover] *)")) || q(box, "h1") || box;
          }
          if (tgt) {
            if (tgt.tabIndex < 0 && !tgt.hasAttribute("tabindex")) {
              tgt.tabIndex = -1;
              tgt.addEventListener("blur", () => tgt.removeAttribute("tabindex"), { once: true });
            }
            tgt.focus({ preventScroll: !again });
          }
          say(d.title);
        };
        // A swipe back may have been animated by the browser already.
        const vt = go && !ev.hasUAVisualTransition && rule(d.styleSheets);
        if (vt?.navigation === "auto") {
          const t = d.startViewTransition({ update: swap, types: [...vt.types, dir] });
          // This rejects when the browser skips the animation, as in a hidden tab.
          t.ready.catch(() => {});
          await t.updateCallbackDone;
        } else swap();
        if (pump && id === nid && !ac.signal.aborted) { streaming = 1; la = ac; pump(ac.signal); }
      } finally {
        if (!streaming) ac.abort();
        clear(id, form);
      }
    },
  });
}

/**
 * Start islands and install enhanced navigation. Browsers whose Navigation API
 * does not name the clicked link or button (Chrome 102 to 134) navigate
 * normally: a form's encoding and data-weft-nav=off could not be respected.
 */
export function startNav() {
  start();
  const d = document;
  if (bid || !("sourceElement" in (globalThis.NavigateEvent?.prototype ?? {}))) return;
  bid = q(d, "meta[name=weft-build]")?.content;
  if (!bid) return;
  qa(d, "script[type=module][src]").forEach((s) => loaded.add(s.src));
  const s = new CSSStyleSheet();
  s.replaceSync(CSS);
  d.adoptedStyleSheets.push(s);
  ann = d.createElement("div");
  ann.setAttribute("data-weft-announcer", "");
  ann.role = "status";
  ann.ariaLive = "polite";
  d.body?.append(ann);
  addEventListener("pageshow", (e) => e.persisted && (clear(), drop()));
  for (const t of ["pointerover", "pointerdown", "pointercancel"]) d.addEventListener(t, onPointer);
  navigation.addEventListener("navigate", onNavigate);
  // A navigation would abort the request before onNavigate runs, and send the form again.
  // A button that closes a dialog sends nothing.
  addEventListener("submit", (e) => busy.has(e.target) && e.submitter?.formMethod !== "dialog" && e.preventDefault(), true);
  addEventListener("weft:change", look);
  look();
  if (/^Apple/.test(navigator.vendor) && origin === location.origin) addEventListener("submit", onSubmit);
}
