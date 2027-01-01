// Weftwood browser runtime ("bark").
//
// Fine-grained signals, island activation over Go-rendered HTML, keyed list
// reconciliation, and replay of events that arrive before an island is active.
//
// Islands are ordinary elements marked with data-island, so they never change
// the HTML content model (a <tbody> or <li> can be an island):
//
//   <div data-island="Counter" data-on="load" data-state='{"start":3}'>...</div>

// ---------- signals ----------

let current = null;
let owner = null;
const queue = new Set();

function track(subs) {
  if (current) {
    subs.add(current);
    current.deps.add(subs);
  }
}

function untrack(node) {
  for (const d of node.deps) d.delete(node);
  node.deps.clear();
}

// The state of an effect or computed: 0 is current, 1 must check the computeds that
// it read, because something behind them changed, and 2 must run again.
function notify(subs, state) {
  for (const node of [...subs]) {
    const old = node.state;
    if (!(old > state)) node.state = state;
    if (node.subs) old || notify(node.subs, 1);
    else {
      if (!queue.size) queueMicrotask(flush);
      queue.add(node);
    }
  }
}

function outdated(node) {
  for (const subs of node.deps) {
    if (node.state > 1) break;
    try {
      subs.pull?.(); // sets state to 2 if the value changed
    } catch {
      node.state = 2; // let the reader get the error
    }
  }
  const old = node.state;
  node.state = 0;
  return old > 1;
}

/** Run all pending effects now. Normally effects flush in a microtask. */
export function flush() {
  const q = [...queue];
  queue.clear();
  for (const e of q) if (!e.dead && outdated(e)) run(e);
}

function scoped(scope, observer, fn) {
  const previousOwner = owner;
  const previousObserver = current;
  owner = scope;
  current = observer;
  try {
    return fn();
  } finally {
    owner = previousOwner;
    current = previousObserver;
  }
}

function own(node, parent = owner) {
  node.children = new Set();
  node.cleanups = [];
  parent?.children.add(node);
  node.dispose = () => {
    if (node.dead) return;
    node.dead = true;
    parent?.children.delete(node);
    reset(node);
  };
  return node;
}

function reset(node) {
  if (node.deps) untrack(node);
  const callbacks = node.cleanups.splice(0);
  scoped(null, null, () => {
    for (const child of node.children) child.dispose();
    for (const fn of callbacks) fn();
  });
}

function initialize(node, observer, fn) {
  try {
    return scoped(node, observer, fn);
  } catch (err) {
    node.dispose();
    throw err;
  }
}

/** Run untracked setup in a child scope, passing its idempotent disposer. */
export function root(fn, parent = owner) {
  const node = own({}, parent);
  return initialize(node, null, () => fn(node.dispose));
}

/** Register cleanup for the current scope's disposal or effect re-run. */
export function onCleanup(fn) {
  if (!owner) throw new Error("weftwood: onCleanup requires an owner");
  owner.cleanups.push(fn);
}

function run(e) {
  reset(e);
  if (!e.dead) initialize(e, e, e.fn);
}

/** A writable reactive value. Call it to read (and track); .set/.update to write. */
export function signal(value) {
  const subs = new Set();
  const s = () => {
    track(subs);
    return value;
  };
  s.set = (next) => {
    if (Object.is(next, value)) return;
    value = next;
    notify(subs, 2);
  };
  s.update = (f) => s.set(f(value));
  s.peek = () => value;
  return s;
}

/** A lazily recomputed derived value. An equal value does not update its readers. */
export function computed(fn) {
  let value;
  const subs = new Set();
  const node = own({ subs, state: 2, deps: new Set() });
  subs.pull = () => {
    if (!node.state || !outdated(node)) return;
    reset(node);
    const next = initialize(node, node, fn);
    if (!Object.is(next, value)) {
      value = next;
      for (const x of subs) x.state = 2;
    }
  };
  return () => {
    if (node.dead) return scoped(null, null, fn);
    subs.pull();
    track(subs);
    return value;
  };
}

/** Run fn now and again whenever a signal it read changes. Returns a disposer. */
export function effect(fn) {
  const e = own({ fn, deps: new Set() });
  run(e);
  return e.dispose;
}

// ---------- templates (the compiler hoists static markup into these) ----------

/** Returns a factory that clones a parsed HTML fragment's first element. */
export function tpl(html) {
  let t;
  return () => {
    if (!t) {
      t = document.createElement("template");
      t.innerHTML = html;
    }
    return t.content.firstElementChild.cloneNode(true);
  };
}

// ---------- keyed lists ----------

// moveBefore keeps focus and playing media, but only takes nodes of the page.
export const move = (parent, node, ref) =>
  parent.moveBefore && node.isConnected ? parent.moveBefore(node, ref) : parent.insertBefore(node, ref);

/**
 * Keep parent's children in sync with items(), keyed by key(item).
 * Server-rendered rows (data-k attributes) are adopted, not re-rendered.
 * row(itemSignal, existingNodeOrNull) runs in a per-key scope and returns
 * the row element. Returns a disposer for the list's effects and row scopes.
 */
export function list(parent, items, key, row, place = reorder) {
  return root((dispose) => {
    const scope = owner;
    let rows = new Map();
    for (const n of parent.children) {
      const k = n.getAttribute("data-k");
      if (k == null) continue;
      if (rows.has(k)) throw new Error(`weftwood: duplicate list key "${k}"`);
      rows.set(k, { node: n });
    }
    effect(() => {
      // Look at all keys before any row changes.
      const next = new Map();
      for (const item of items()) {
        const k = String(key(item));
        if (next.has(k)) throw new Error(`weftwood: duplicate list key "${k}"`);
        next.set(k, item);
      }
      const nodes = [];
      for (const [k, item] of next) {
        let r = rows.get(k);
        if (r?.s) {
          r.s.set(item);
        } else {
          const existing = r?.node ?? null;
          const s = signal(item);
          r = root((dispose) => ({ node: row(s, existing), s, dispose }), scope);
          if (!existing) r.node.setAttribute("data-k", k);
        }
        next.set(k, r);
        nodes.push(r.node);
      }
      for (const [k, r] of rows) {
        if (!next.has(k)) {
          r.dispose?.();
          r.node.remove();
        }
      }
      place(parent, nodes);
      rows = next;
    });
    return dispose;
  });
}

// Move only the nodes outside the longest increasing subsequence of current positions.
// tails[n] is the index of the smallest position that ends a run of n + 1 nodes, and
// prev links each index to the one before it in its run.
export function reorder(parent, nodes) {
  const pos = new Map([...parent.children].map((n, i) => [n, i]));
  const a = nodes.map((n) => pos.get(n) ?? -1);
  const prev = [];
  const tails = [];
  for (let i = 0; i < a.length; i++) {
    if (a[i] < 0) continue;
    let lo = 0;
    let hi = tails.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (a[tails[mid]] < a[i]) lo = mid + 1;
      else hi = mid;
    }
    prev[i] = tails[lo - 1];
    tails[lo] = i;
  }
  let keep = tails[tails.length - 1];
  let anchor = null;
  for (let i = a.length - 1; i >= 0; i--) {
    if (i === keep) keep = prev[i];
    else move(parent, nodes[i], anchor);
    anchor = nodes[i];
  }
}

// ---------- islands ----------

export const ABI_VERSION = "0";

const defs = Object.create(null);
const pending = new WeakMap();
// The fields that a person changed before the code of their island was there, each with
// the last event of both types, and the later one of the two.
const edits = new Map();
const active = new WeakMap();
const cancel = new WeakMap();
const loading = new WeakSet();
const mismatches = new WeakSet();
const listened = new WeakSet();
const modules = new Map();
const loaders = Object.create(null);

function report(el, error) {
  pending.delete(el);
  el.dispatchEvent(new CustomEvent("weftwood:island-error", { detail: error, bubbles: true }));
}

function compatible(el) {
  const version = el.dataset.weft;
  // late.js holds islands back while the browser is receiving a section.
  if ((version ?? ABI_VERSION) === ABI_VERSION) return !el.closest("[data-weft-hold]");
  if (!mismatches.has(el)) {
    mismatches.add(el);
    report(el, new Error(`weftwood: incompatible island ABI ${version}`));
  }
  return false;
}

/** Register an island's setup function: setup(rootElement, state). */
export function island(name, setup) {
  defs[name] = setup;
}

/** Import the code of the named islands with load() once one of them activates. */
export function lazy(load, ...names) {
  for (const name of names) loaders[name] = load;
}

/** True once the island element has been activated. */
export function isActive(el) {
  return active.has(el);
}

function mount(el, setup) {
  root((dispose) => {
    active.set(el, dispose);
    onCleanup(() => active.delete(el));
    setup(el, JSON.parse(el.dataset.state || "{}"));
  });
  const again = (ev) => el.contains(ev?.target) && ev.target.dispatchEvent(new ev.constructor(ev.type, ev));
  for (const [f, { input, change, last }] of edits) if (!f.isConnected || f.closest("[data-island]") === el) {
    edits.delete(f);
    // A radio button has no events once another one is chosen.
    if (f.type === "radio" && !f.checked) continue;
    // An event that is still on its way reaches the island by itself. So does the next
    // change event of a field that someone is typing in.
    input?.eventPhase || again(input);
    change?.eventPhase || last === input && f === document.activeElement || again(change);
  }
  pending.get(el)?.forEach(again);
  pending.delete(el);
}

function load(url) {
  const record = modules.get(url.href) ?? { retries: 0 };
  modules.set(url.href, record);
  // Browsers can remember a failed URL in the document's module map.
  if (record.retries) url.searchParams.set("_weft_retry", record.retries);
  return record.promise ??= import(url.href).catch((error) => {
    record.promise = null;
    record.retries++;
    throw error;
  });
}

const stop = (el) => {
  cancel.get(el)?.();
  cancel.delete(el);
};

/** Activate one island in place, importing its definition when necessary. */
export function activate(el) {
  if (active.has(el) || loading.has(el) || !compatible(el)) return;
  stop(el);
  const { island: name, module } = el.dataset;
  const setup = defs[name];
  let get = !setup && loaders[name];
  if (module) {
    let url;
    try {
      url = new URL(module, el.ownerDocument.URL);
      if (!url.href.startsWith(el.ownerDocument.location.origin + "/")) {
        throw new Error("weftwood: expected a same-origin module URL");
      }
    } catch (error) {
      report(el, error);
      return;
    }
    if (!setup || modules.has(url.href)) get = () => load(url);
  }
  if (get) {
    loading.add(el);
    get().then(() => {
      if (!el.isConnected) return;
      if (!defs[name]) throw new Error(`weftwood: module did not register ${name}`);
      if (compatible(el)) mount(el, defs[name]);
    }).then(() => loading.delete(el), (error) => {
      loading.delete(el);
      if (el.isConnected) report(el, error);
    });
  } else if (setup) mount(el, setup);
}

/** Dispose an active island's effects and cleanups, leaving its DOM in place. */
export function deactivate(el) {
  stop(el);
  pending.delete(el);
  active.get(el)?.();
}

function capture(ev) {
  const el = ev.target.closest?.("[data-island]");
  if (!el || active.has(el) || !compatible(el)) return;
  const { island: name, module } = el.dataset;
  const later = module || (!defs[name] && loaders[name]);
  if (ev.type === "pointerdown" && !later) return;

  if (later && ev.isTrusted && /input|change/.test(ev.type)) {
    edits.set(ev.target, { ...edits.get(ev.target), [ev.type]: ev, last: ev });
  }

  // Focus and editing events keep their native behavior. Before a module is
  // available, only explicit type=button clicks can safely wait for replay.
  const replay = later
    ? ev.type === "click" && el.contains(ev.target.closest('button[type="button"]'))
    : defs[name] && (ev.type === "click" || ev.type === "submit");
  if (replay) {
    ev.stopImmediatePropagation();
    ev.preventDefault();
    if (!pending.has(el)) pending.set(el, []);
    pending.get(el).push(ev);
  }
  queueMicrotask(() => activate(el));
}

/** Schedule and activate islands within root without re-attaching listeners. */
export function activateTree(root = document) {
  dispatchEvent(new Event("weft:change")); // live.js looks at the page as the server sent it
  for (const el of root.querySelectorAll("[data-island]")) {
    if (active.has(el) || cancel.has(el) || !compatible(el)) continue;
    const on = el.dataset.on || "load";
    if (on === "load" || (on === "visible" && !globalThis.IntersectionObserver)) activate(el);
    else if (on === "idle") {
      const id = (globalThis.requestIdleCallback || setTimeout)(() => cancel.delete(el) && el.isConnected && activate(el));
      cancel.set(el, () => (globalThis.cancelIdleCallback || clearTimeout)(id));
    } else if (on === "visible") {
      const io = new IntersectionObserver((e) => {
        if (e.some((x) => x.isIntersecting)) {
          stop(el);
          if (el.isConnected) activate(el);
        }
      }, { rootMargin: "50%" }); // half a screen early, so that its code is there in time
      cancel.set(el, () => io.disconnect());
      io.observe(el);
    }
  }
}

/** Start load/idle/visible activation and listen for interaction triggers. */
export function start(root = document) {
  if (!listened.has(root)) {
    listened.add(root);
    for (const type of ["click", "input", "change", "submit", "keydown", "focusin", "pointerdown"]) {
      root.addEventListener(type, capture, true);
    }
  }
  activateTree(root);
}
