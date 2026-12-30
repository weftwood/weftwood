// The window: globals, location, history, storage, timers and scripts.

class Location {
  get href() { return host.url(); }
  set href(v) { this.assign(v); }
  assign(v) { go(v, false); }
  replace(v) { go(v, true); }
  reload() { host.navigate({ url: host.url(), method: "GET", replace: true, reload: true }); }
  toString() { return this.href; }
  toJSON() { return this.href; }
  get ancestorOrigins() { return []; }
}
for (const k of ["protocol", "host", "hostname", "port", "pathname", "search", "hash", "origin"]) {
  Object.defineProperty(Location.prototype, k, {
    get() { return new URL(host.url())[k]; },
    set(v) { const u = new URL(host.url()); u[k] = v; go(u.href, false); },
  });
}
const go = (v, replace) => {
  const url = parseURL(String(v), document.baseURI);
  if (!url) throw new DOMException(`'${v}' is not a valid URL.`, "SyntaxError");
  if (url[1] === "javascript:") return;
  host.navigate({ url: url[0], method: "GET", replace });
};
const location = new Location();

const history = {
  get length() { return host.historyLength(); },
  get state() { return copyOf(host.state()); },
  scrollRestoration: "auto",
  pushState(state, _, url) { setHistory(state, url, false); },
  replaceState(state, _, url) { setHistory(state, url, true); },
  back() { host.traverse(-1); },
  forward() { host.traverse(1); },
  go(n = 0) { if (n) host.traverse(n); else location.reload(); },
};
const copyOf = (json) => (json === "" ? null : JSON.parse(json));
function setHistory(state, url, replace) {
  const next = url == null ? location.href : new URL(url, document.baseURI).href;
  if (new URL(next).origin !== location.origin) throw new DOMException(`A history state object with URL '${next}' cannot be created in a document with origin '${location.origin}'.`, "SecurityError");
  host.setHistory(next, state === undefined || state === null ? "" : JSON.stringify(state), replace);
}

class Storage {
  constructor(name) {
    const read = () => host.storage(name);
    hide(this, "_get", (k) => read()[k]);
    return new Proxy(this, {
      get(t, k) {
        if (k === "length") return Object.keys(read()).length;
        if (k === "getItem") return (key) => read()[String(key)] ?? null;
        if (k === "setItem") return (key, v) => host.setStorage(name, String(key), String(v));
        if (k === "removeItem") return (key) => host.setStorage(name, String(key), undefined);
        if (k === "clear") return () => { for (const key of Object.keys(read())) host.setStorage(name, key, undefined); };
        if (k === "key") return (i) => Object.keys(read())[i] ?? null;
        return typeof k === "string" ? read()[k] : undefined;
      },
      set(t, k, v) { host.setStorage(name, String(k), String(v)); return true; },
      deleteProperty(t, k) { host.setStorage(name, String(k), undefined); return true; },
      has: (t, k) => k in read(),
      ownKeys: () => Object.keys(read()),
      getOwnPropertyDescriptor: (t, k) => (k in read() ? { value: read()[k], writable: true, enumerable: true, configurable: true } : undefined),
    });
  }
}

const performance = { now: () => host.now(), timeOrigin: Date.now(), mark() {}, measure() {}, clearMarks() {}, clearMeasures() {}, getEntriesByName: () => [], getEntriesByType: () => [], getEntries: () => [] };
const timer = (repeat) => (fn, ms = 0, ...args) => host.setTimer(typeof fn === "function" ? () => guard(() => fn(...args)) : () => { throw missing("setTimeout with a string"); }, Math.max(0, Number(ms) || 0), repeat);
const setTimeout = timer(false), setInterval = timer(true);
const clearTimeout = (id) => { if (id) host.clearTimer(Number(id)); };
const queueMicrotask = (fn) => { Promise.resolve().then(() => guard(fn)); };

const crypto = {
  getRandomValues(a) { const b = bytesOf(a), r = new Uint8Array(host.random(b.length)); b.set(r); return a; },
  randomUUID() {
    const b = new Uint8Array(host.random(16));
    b[6] = (b[6] & 15) | 64;
    b[8] = (b[8] & 63) | 128;
    const h = [...b].map((x) => x.toString(16).padStart(2, "0")).join("");
    return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
  },
  get subtle() { throw missing("crypto.subtle"); },
};

function structuredClone(value) {
  const seen = new Map();
  const copy = (v) => {
    if (typeof v === "function" || typeof v === "symbol" || v instanceof Node) throw new DOMException(`${typeof v === "function" ? "A function" : "A value"} could not be cloned.`, "DataCloneError");
    if (typeof v !== "object" || v === null) return v;
    if (seen.has(v)) return seen.get(v);
    const keep = (c) => (seen.set(v, c), c);
    if (v instanceof Date) return keep(new Date(v));
    if (v instanceof RegExp) return keep(new RegExp(v.source, v.flags));
    if (v instanceof Map) { const m = keep(new Map()); for (const [k, x] of v) m.set(copy(k), copy(x)); return m; }
    if (v instanceof Set) { const s = keep(new Set()); for (const x of v) s.add(copy(x)); return s; }
    if (v instanceof ArrayBuffer) return keep(v.slice(0));
    if (ArrayBuffer.isView(v)) return keep(v.slice());
    if (v instanceof Error) { const e = keep(new Error(v.message)); e.name = v.name; return e; }
    const out = keep(Array.isArray(v) ? new Array(v.length) : {});
    for (const k of Object.keys(v)) out[k] = copy(v[k]);
    return out;
  };
  return copy(value);
}

// Everything is on screen, since there is no layout.
class IntersectionObserver {
  constructor(fn, options = {}) { this._fn = fn; this._on = new Set(); this.root = options.root ?? null; this.rootMargin = options.rootMargin ?? "0px"; this.thresholds = [options.threshold ?? 0].flat(); }
  observe(target) {
    if (this._on.has(target)) return;
    this._on.add(target);
    setTimeout(() => {
      if (!this._on.has(target)) return;
      const box = new DOMRect(), seen = isVisible(target);
      guard(() => this._fn([{ target, isIntersecting: seen, intersectionRatio: seen ? 1 : 0, boundingClientRect: box, intersectionRect: box, rootBounds: box, time: performance.now() }], this));
    }, 0);
  }
  unobserve(t) { this._on.delete(t); }
  disconnect() { this._on.clear(); }
  takeRecords() { return []; }
}
class ResizeObserver {
  constructor(fn) { this._fn = fn; this._on = new Set(); }
  observe(target) {
    this._on.add(target);
    const size = [{ inlineSize: 0, blockSize: 0 }];
    setTimeout(() => { if (this._on.has(target)) guard(() => this._fn([{ target, contentRect: new DOMRect(), borderBoxSize: size, contentBoxSize: size, devicePixelContentBoxSize: size }], this)); }, 0);
  }
  unobserve(t) { this._on.delete(t); }
  disconnect() { this._on.clear(); }
}

const navigator = {
  userAgent: host.userAgent, language: "en-US", languages: ["en-US", "en"], onLine: true, cookieEnabled: true, platform: "", vendor: "", maxTouchPoints: 0, hardwareConcurrency: 4,
  clipboard: { async writeText(s) { this._text = String(s); }, async readText() { return this._text ?? ""; } },
  sendBeacon(url, body) { fetch(url, { method: "POST", body, keepalive: true }).catch(() => {}); return true; },
  vibrate: () => false,
};

const consoleText = (v) => {
  if (typeof v === "string") return v;
  if (v instanceof Error) return v.stack || String(v);
  if (v instanceof Element) return serialize(v.cloneNode(false));
  try { return typeof v === "object" && v !== null ? JSON.stringify(v) : String(v); } catch { return String(v); }
};
const console = {};
for (const level of ["log", "info", "debug", "warn", "error", "trace"]) console[level] = (...args) => host.log(level, args.map(consoleText).join(" "));
for (const k of ["group", "groupCollapsed", "groupEnd", "time", "timeEnd", "timeLog", "count", "clear", "table", "dir"]) console[k] = () => {};
console.assert = (ok, ...args) => { if (!ok) console.error("Assertion failed:", ...args); };

class Window extends EventTarget {}
Object.setPrototypeOf(global, Window.prototype);

const unavailable = (name) => class { constructor() { throw missing(name); } };
class CSSStyleSheet { constructor() { this.cssRules = []; } replaceSync() {} async replace() { return this; } insertRule() { return 0; } deleteRule() {} }
const CSS = {
  escape: (s) => String(s).replace(/^(-?)([0-9])|^-$|[^-\w\u0080-\uffff]/g, (c, dash, digit) => (digit ? `${dash}\\${digit.charCodeAt(0).toString(16)} ` : "\\" + c)),
  supports: () => false,
};
const mediaQuery = (media) => {
  const q = new EventTarget();
  return Object.assign(q, { media, matches: host.media(String(media)), onchange: null, addListener() {}, removeListener() {} });
};

const globals = {
  ...plain,
  window, self: window, frames: window, parent: window, top: window, document, location, history, navigator, performance, console, crypto, customElements, CSS, NodeFilter,
  EventTarget, Event, CustomEvent, UIEvent, MouseEvent, PointerEvent, WheelEvent, KeyboardEvent, FocusEvent, InputEvent, SubmitEvent, ErrorEvent, PromiseRejectionEvent, MessageEvent, ToggleEvent, CommandEvent,
  PopStateEvent, HashChangeEvent, FormDataEvent, StorageEvent, DOMException, Window,
  Node, NodeList, HTMLCollection, CharacterData, Text, Comment, DocumentType, DocumentFragment, Attr, NamedNodeMap, DOMTokenList, CSSStyleDeclaration, CSSStyleSheet, DOMRect, Element, SVGElement, MathMLElement, HTMLElement, HTMLUnknownElement,
  Document, HTMLDocument, DOMParser, TreeWalker, MutationObserver, IntersectionObserver, ResizeObserver, ValidityState, RadioNodeList, HTMLFormControlsCollection,
  HTMLTableSectionElement, HTMLTableElement, HTMLTableRowElement, HTMLTableCellElement, HTMLAnchorElement, HTMLImageElement, Image: class extends HTMLImageElement { constructor(w, h) { const el = create("img"); if (w !== undefined) el.width = w; if (h !== undefined) el.height = h; return el; } },
  HTMLScriptElement, HTMLLinkElement, HTMLStyleElement, HTMLMetaElement, HTMLBaseElement, HTMLTemplateElement, HTMLSlotElement, HTMLIFrameElement, HTMLCanvasElement, HTMLMediaElement, HTMLVideoElement, HTMLAudioElement,
  HTMLDetailsElement, HTMLDialogElement, HTMLLabelElement, HTMLInputElement, HTMLTextAreaElement, HTMLOptionElement, HTMLOptGroupElement, HTMLSelectElement, HTMLButtonElement, HTMLFieldSetElement, HTMLLegendElement, HTMLOutputElement, HTMLFormElement,
  Option: class { constructor(text = "", value, _, selected) { const o = create("option"); o.textContent = text; if (value !== undefined) o.value = value; if (selected) o._selected = true; return o; } },
  URL, URLSearchParams, TextEncoder, TextDecoder, TextDecoderStream, Blob, File, FileList, FileReader, FormData, AbortSignal, AbortController, ReadableStream, Headers, Request, Response, EventSource, fetch,
  localStorage: new Storage("local"), sessionStorage: new Storage("session"), Storage,
  setTimeout, setInterval, clearTimeout, clearInterval: clearTimeout, queueMicrotask, structuredClone,
  requestAnimationFrame: (fn) => setTimeout(() => fn(performance.now()), 16), cancelAnimationFrame: clearTimeout,
  requestIdleCallback: (fn) => setTimeout(() => fn({ didTimeout: false, timeRemaining: () => 10 }), 1), cancelIdleCallback: clearTimeout,
  atob: (s) => { const out = host.atob(String(s)); if (out === null) throw new DOMException("The string to be decoded is not correctly encoded.", "InvalidCharacterError"); return out; },
  btoa: (s) => { s = String(s); if (/[^\0-\xff]/.test(s)) throw new DOMException("The string to be encoded contains characters outside of the Latin1 range.", "InvalidCharacterError"); return host.base64(Uint8Array.from(s, (c) => c.charCodeAt(0)).buffer); },
  reportError: reportException,
  getComputedStyle: (el) => new CSSStyleDeclaration(el, true),
  matchMedia: mediaQuery,
  alert: (s = "") => host.log("alert", String(s)),
  // A person who reads "Are you sure?" presses OK.
  confirm: (s = "") => { host.log("confirm", `${s} (webtest answers OK)`); return true; },
  prompt: () => { throw missing("prompt"); },
  open: () => { throw missing("window.open"); },
  close() {}, focus() {}, blur() {}, print() {}, stop() {}, scroll() {}, scrollTo() {}, scrollBy() {}, getSelection: () => null,
  postMessage(data) { setTimeout(() => fire(window, "message", { data: structuredClone(data), origin: location.origin, source: window }, MessageEvent), 0); },
  innerWidth: 1280, innerHeight: 720, outerWidth: 1280, outerHeight: 720, devicePixelRatio: 1, scrollX: 0, scrollY: 0, pageXOffset: 0, pageYOffset: 0, isSecureContext: true, crossOriginIsolated: false, closed: false, name: "",
  screen: { width: 1280, height: 720, availWidth: 1280, availHeight: 720, colorDepth: 24, orientation: { type: "landscape-primary", angle: 0, addEventListener() {} } },
  WebSocket: unavailable("WebSocket"), Worker: unavailable("Worker"), SharedWorker: unavailable("SharedWorker"), BroadcastChannel: unavailable("BroadcastChannel"), XMLHttpRequest: unavailable("XMLHttpRequest (use fetch)"),
  origin: undefined,
};
for (const k in globals) Object.defineProperty(global, k, { value: globals[k], writable: true, configurable: true, enumerable: false });
for (const k of ["location", "origin"]) Object.defineProperty(global, k, { get: () => (k === "origin" ? location.origin : location), set: (v) => { if (k === "location") location.href = v; }, configurable: true });

// Go numbers and dates without a language package: English only.
const english = (locales) => locales === undefined || /^en\b/i.test(String([locales].flat()[0]));
Number.prototype.toLocaleString = function (locales, options = {}) {
  const unknown = Object.keys(options).filter((k) => !/^(minimumFractionDigits|maximumFractionDigits|useGrouping)$/.test(k));
  if (!english(locales) || unknown.length) throw missing(`toLocaleString with ${unknown[0] ?? locales}`);
  const n = Number(this);
  if (!Number.isFinite(n)) return Number.isNaN(n) ? "NaN" : n < 0 ? "-∞" : "∞";
  const min = options.minimumFractionDigits ?? 0, max = options.maximumFractionDigits ?? Math.max(min, 3);
  let [whole, part = ""] = Math.abs(n).toFixed(max).split(".");
  while (part.length > min && part.endsWith("0")) part = part.slice(0, -1);
  if (options.useGrouping !== false) whole = whole.replace(/\B(?=(\d{3})+$)/g, ",");
  return (n < 0 && /[1-9]/.test(whole + part) ? "-" : "") + whole + (part && "." + part);
};
for (const k of ["toLocaleString", "toLocaleDateString", "toLocaleTimeString"]) Date.prototype[k] = function () { throw missing(`Date.${k}`); };
// Packages make formatters when they load, so only the use of one is an error.
global.Intl = new Proxy({}, {
  get: (_, name) => typeof name === "symbol" ? undefined : function () {
    return new Proxy({}, { get(_, method) { if (typeof method !== "symbol") throw missing(`Intl.${name}`); } });
  },
});

// ---------- scripts ----------

const javascript = /^(|module|(text|application)\/(x-)?(java|ecma)script)$/i;
function runScript(el) {
  const type = (el.getAttribute("type") ?? "").trim();
  if (!javascript.test(type) || (!el.hasAttribute("src") && !el.textContent)) return;
  el._started = true;
  if (el.hasAttribute("nomodule")) return;
  const module = lower(type) === "module", src = el.hasAttribute("src") ? el.src : "";
  document._script = module ? null : el;
  let ok = false;
  try { ok = host.runScript(src, src ? "" : el.textContent, module, el.getAttribute("nonce") ?? ""); } catch (e) { reportException(e); ok = true; }
  document._script = null;
  if (src) fire(el, ok ? "load" : "error");
}

function load(tree) {
  build(tree, document, true);
  window.addEventListener("weftwood:island-error", (e) => host.fail(e.detail, `island ${e.target.dataset?.island}: `));
  document.readyState = "loading";
  const all = select(document, "script", false);
  const later = (s) => s.src && (s.defer || s.async || lower(s.type) === "module") || lower(s.type) === "module";
  for (const s of all) if (!later(s) && s._isScript && s.isConnected) runScript(s);
  document.readyState = "interactive";
  for (const s of all) if (later(s) && s._isScript && s.isConnected) runScript(s);
  for (const el of select(document, "*", false)) for (const k of el._attrs.keys()) if (/^on[a-z]+$/.test(k)) inlineHandler(el, k);
  select(document, "[autofocus]", true).find(focusable)?.focus();
  fire(document, "DOMContentLoaded", { bubbles: true });
  document.readyState = "complete";
  fire(window, "load");
  fire(window, "pageshow", { persisted: false });
}

function inlineHandler(el, name) {
  const run = host.inlineHandler(el.localName, name, el.getAttribute(name));
  if (run) el[name] = function (event) { return run.call(this, event); };
}
