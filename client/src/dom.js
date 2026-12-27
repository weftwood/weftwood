// DOM bindings and shared expressions used by compiler-generated islands.
import { effect, list, move, onCleanup, reorder } from "./index.js";

export function safeURL(value) {
  if (/[\x00-\x1f\x7f]/.test(value)) return "#ZgotmplZ";
  value = value.replace(/^ +| +$/g, "");
  const prefix = value.match(/^([^:/?#]*):/);
  if (!prefix) return value;
  // Go lowercases U+0130 to ASCII i. Preserve its scheme policy.
  const scheme = prefix[1].replace(/\u0130/g, "i").toLowerCase();
  return ["http", "https", "mailto", "tel"].includes(scheme) ? value : "#ZgotmplZ";
}


export function wireString(value) {
  if (typeof value !== "string" || /[\uD800-\uDFFF]/u.test(value)) {
    throw new TypeError("weftwood: expected a Unicode wire string");
  }
  return value;
}

export function wireBool(value) {
  if (typeof value !== "boolean") throw new TypeError("weftwood: expected a wire boolean");
  return value;
}

export function safeInteger(value) {
  if (!Number.isSafeInteger(value)) throw new RangeError("weftwood: integer exceeds ±(2^53-1)");
  return value;
}

export function integerOp(op, a, b) {
  // A result beyond the safe integers rounds to a number beyond them, so the check
  // finds it. A quotient of safe integers never rounds up to an integer: it is at
  // least 1/b away, which is more than half the distance between numbers of its size.
  // No result is -0.
  return safeInteger((op === "+" ? a + b : op === "-" ? a - b : op === "*" ? a * b : op === "/" ? Math.trunc(a / b) : a % b) + 0);
}

export function wireFloat(value) {
  if (!Number.isFinite(value)) throw new RangeError("weftwood: float must be finite");
  return value;
}

export function floatOp(op, a, b) {
  return wireFloat(op === "+" ? a + b : op === "-" ? a - b : op === "*" ? a * b : a / b);
}

const encoder = new TextEncoder();
export const byteLength = (s) => encoder.encode(s).length;

export function compareString(a, b) {
  const x = encoder.encode(a);
  const y = encoder.encode(b);
  for (let i = 0; i < x.length && i < y.length; i++) {
    if (x[i] !== y[i]) return x[i] - y[i];
  }
  return x.length - y.length;
}

// What Go functions marked //weft:shared need, with the results of Go.
export function at(items, index) {
  if (index < 0 || index >= items.length) throw new RangeError("weftwood: index out of range");
  return items[index];
}

export function slice(items, low, high = items.length) {
  if (low < 0 || low > high || high > items.length) throw new RangeError("weftwood: slice out of range");
  return items.slice(low, high);
}

export function round(x) {
  const whole = Math.trunc(x);
  return Math.abs(x - whole) >= 0.5 ? whole + Math.sign(x) : whole;
}

// Go maps each character by itself, and to a single one.
export const toLower = (s) => s.replace(/[A-Z\x80-\u{10FFFF}]/gu, (c) => c === "\u0130" ? "i" : c.toLowerCase());

const space = "[\\t-\\r \\x85\\xA0\\u1680\\u2000-\\u200A\\u2028\\u2029\\u202F\\u205F\\u3000]+";
export const trimSpace = (s) => s.replace(new RegExp(`^${space}|${space}$`, "g"), "");

export function sortBy(items, enabled, key, order) {
  if (!enabled) return items;
  const rank = (item) => {
    const index = order.indexOf(key(item));
    return index < 0 ? order.length : index;
  };
  return items.slice().sort((a, b) => rank(a) - rank(b));
}

export const domString = (value) => String(value).replace(/\0/g, "\uFFFD");

export function template(html) {
  const documents = new WeakMap();
  return (doc) => {
    let t = documents.get(doc);
    if (!t) {
      t = doc.createElement("template");
      t.innerHTML = html;
      documents.set(doc, t);
    }
    return t.content.cloneNode(true);
  };
}

function mismatch(message) {
  throw new Error(`weftwood: compiler marker mismatch (${message})`);
}

// Markers are local to one materialized fragment. A branch, an opaque
// server range, and a keyed row each hide their descendants from this scan.
// A group is a keyed row with nodes after its element.
export function sites(root, end = null, group = false) {
  const elements = new Map();
  const ranges = new Map();

  function scan(node, stop) {
    for (; node && node !== stop; node = node.nextSibling) {
      if (node.nodeType === 1) {
        if (node.hasAttribute("data-k")) return; // nothing but rows can follow
        register(node);
        scan(node.firstChild, null);
      } else if (node.nodeType === 8) {
        const marker = /^w:([bto]\d+)(?::[01])?$/.exec(node.data);
        if (!marker) continue;
        const [, id] = marker;
        let last = node.nextSibling;
        // IDs are distinct within the island. Anything inside this range
        // belongs to its own scope and is skipped until that scope mounts.
        while (last && last !== stop && !(last.nodeType === 8 && last.data === "/w:" + id)) {
          last = last.nextSibling;
        }
        if (!last || last === stop || ranges.has(id)) mismatch(id);
        ranges.set(id, [node, last]);
        node = last;
      }
    }
  }

  function register(el) {
    const id = el.getAttribute("data-w-b");
    if (id === null) return;
    if (elements.has(id)) mismatch(id);
    elements.set(id, el);
  }

  if (end) scan(root.nextSibling, end);
  else {
    if (root.nodeType === 1) register(root);
    scan(root.firstChild, null);
    if (group) scan(root.nextSibling, null);
  }
  return {
    element: (id) => elements.get(String(id)) ?? mismatch(id),
    range: (id) => ranges.get(id) ?? mismatch(id),
  };
}

function clearRange(first, last) {
  while (first.nextSibling !== last) first.nextSibling.remove();
}

export function text([first, last], read) {
  effect(() => {
    const value = domString(read());
    const current = first.nextSibling;
    if (value && current?.nodeType === 3 && current.nextSibling === last) {
      if (current.data !== value) current.data = value;
      return;
    }
    clearRange(first, last);
    if (value) last.before(last.ownerDocument.createTextNode(value));
  });
}

export function attribute(el, name, read, mode) {
  let previous;
  let initial = true;
  effect(() => {
    const raw = read();
    const presence = mode === "boolean" || mode === "checked";
    let value;
    if (presence) value = raw ? "" : null;
    else if (mode === "url") value = safeURL(raw);
    else {
      value = domString(raw);
      if (mode === "input-text") value = value.replace(/[\r\n]/g, "");
    }
    const current = el.getAttribute(name);
    if (current !== value) {
      if (value === null) el.removeAttribute(name);
      else el.setAttribute(name, value);
    }
    // Preserve native edits before setup, and preserve drafts on unrelated
    // updates to a retained row. A change to the bound model wins.
    if (initial ? current !== value : previous !== value) {
      if (mode === "checked") el.checked = raw;
      if ((mode === "value" || mode === "input-text") && el.value !== value) el.value = value;
    }
    previous = value;
    initial = false;
  });
}

/** The value of a number field or a slider. */
export function number(el, read) {
  let previous;
  let initial = true;
  effect(() => {
    const value = domString(read());
    const current = el.getAttribute("value");
    if (current !== value) el.setAttribute("value", value);
    // As in attribute(), and someone who types 1.50 for 1.5 is not done yet.
    if ((initial ? current !== value : previous !== value) && !(value && el.value && +el.value === +value)) {
      el.value = value;
      // A slider cuts it to a max that this flush may be about to raise.
      if (el.type === "range") queueMicrotask(() => { el.value = previous; });
    }
    previous = value;
    initial = false;
  });
}

export function textarea(el, read) {
  let previous;
  let initial = true;
  effect(() => {
    const value = domString(read()).replace(/\r\n?/g, "\n");
    const current = el.defaultValue;
    if (current !== value) el.defaultValue = value;
    // As in attribute().
    if ((initial ? current !== value : previous !== value) && el.value !== value) el.value = value;
    previous = value;
    initial = false;
  });
}

export function select(el, read) {
  let value, chosen;
  // An option other than chosen that the person picked.
  let picked;
  // Mark the options as a server render would. Reports whether that changed any.
  const mark = () => {
    let changed = false;
    chosen = undefined;
    for (const option of el.options) {
      const on = option.value === value;
      if (on) chosen = option;
      if (option.defaultSelected !== on) {
        option.defaultSelected = on;
        changed = true;
      }
    }
    return changed;
  };
  const choose = () => {
    picked = undefined;
    chosen ??= el.size > 1 ? undefined : [...el.options].find((option) => !option.matches(":disabled"));
    if (chosen) chosen.selected = true;
    else el.selectedIndex = -1;
  };
  let initial = true;
  effect(() => {
    const previous = value;
    value = domString(read());
    const changed = mark();
    if (initial ? changed : previous !== value) choose();
    else if (initial && chosen && !chosen.selected) picked = el.selectedOptions[0];
    initial = false;
  });
  listen(el, "change", () => { picked = el.value === value ? undefined : el.selectedOptions[0]; });
  // Options can come and go after the value was set.
  const observer = new MutationObserver(() => {
    mark();
    if (picked?.isConnected) picked.selected = true;
    else choose();
  });
  observer.observe(el, { childList: true, subtree: true, attributeFilter: ["value"] });
  onCleanup(() => observer.disconnect());
}

export function listen(el, name, handler) {
  if (typeof handler !== "function") throw new TypeError(`weftwood: on:${name} requires an event handler`);
  el.addEventListener(name, handler);
  onCleanup(() => el.removeEventListener(name, handler));
}

export function adoptBranch([first, last], attach) {
  const chosen = /:([01])$/.exec(first.data);
  if (!chosen) mismatch(first.data);
  attach[Number(chosen[1])](sites(first, last));
}

export function branch([first, last], read, alternatives) {
  effect(() => {
    const chosen = read() ? 1 : 0;
    const [clone, attach] = alternatives[chosen];
    if (!first.data.endsWith(":" + chosen)) {
      clearRange(first, last);
      last.before(clone(last.ownerDocument));
      first.data = first.data.replace(/:[01]$/, "") + ":" + chosen;
    }
    attach(sites(first, last));
  });
}

export function rows(parent, read, key, clone, attach) {
  return list(parent, () => {
    const items = read();
    // Validate keys before reconciliation changes any row.
    const seen = new Set();
    for (const item of items) {
      const id = domString(key(item));
      if (seen.has(id)) throw new Error(`weftwood: duplicate list key "${id}"`);
      seen.add(id);
    }
    return items;
  }, (item) => domString(key(item)), (item, existing) => {
    const el = existing ?? clone(parent.ownerDocument).firstElementChild;
    attach(sites(el), item);
    return el;
  });
}

/** rows() whose rows have more nodes after their element, up to the next row. */
export function groups(parent, read, key, clone, attach) {
  const id = (item) => domString(key(item));
  const isRow = (node) => node.nodeType === 1 && node.hasAttribute("data-k");
  const rest = new Map();
  const find = (el) => {
    const nodes = [];
    for (let node = el.nextSibling; node && !isRow(node); node = node.nextSibling) nodes.push(node);
    rest.set(el, nodes);
  };
  return list(parent, () => {
    const items = read();
    // As in rows().
    const seen = new Set();
    for (const item of items) {
      if (seen.has(id(item))) throw new Error(`weftwood: duplicate list key "${id(item)}"`);
      seen.add(id(item));
    }
    // Branches change these nodes, so look before every update.
    rest.clear();
    for (const el of parent.children) if (isRow(el)) find(el);
    return items;
  }, id, (item, existing) => {
    const el = existing ?? clone(parent.ownerDocument).firstElementChild;
    attach(sites(el, null, true), item);
    find(el);
    return el;
  }, (_, els) => {
    const kept = new Set(els);
    for (const [el, nodes] of rest) if (!kept.has(el)) for (const node of nodes) node.remove();
    reorder(parent, els);
    for (const el of els) {
      const nodes = rest.get(el), next = el.nextSibling;
      if (nodes[0] !== next) for (const node of nodes) move(parent, node, next);
    }
  });
}
