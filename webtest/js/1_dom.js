// The part of a browser's DOM that pages and islands use. Files in this
// directory are joined in name order inside one function (see js.go).
const HTML = "http://www.w3.org/1999/xhtml", SVG = "http://www.w3.org/2000/svg", MATHML = "http://www.w3.org/1998/Math/MathML";
const window = global;
let document = null, parsing = null;
const lower = (s) => String(s).toLowerCase();
const squash = (s) => s.replace(/[ \t\r\n\f\u00a0]+/g, " ").trim();

const missing = (name) => new Error(`webtest has no ${name}; test this part in Chrome`);

class DOMException extends Error {
  constructor(message = "", name = "Error") {
    super(message);
    Object.defineProperty(this, "name", { value: name, configurable: true });
    this.code = { SyntaxError: 12, AbortError: 20, InvalidStateError: 11, HierarchyRequestError: 3, NotFoundError: 8, DataCloneError: 25, TimeoutError: 23 }[name] || 0;
  }
}

// ---------- events ----------

class Event {
  constructor(type, init = {}) {
    if (arguments.length === 0) throw new TypeError("Event needs a type");
    init ??= {};
    this.type = String(type);
    this.bubbles = !!init.bubbles;
    this.cancelable = !!init.cancelable;
    this.composed = !!init.composed;
    this.defaultPrevented = false;
    this.target = this.currentTarget = null;
    this.eventPhase = 0;
    this.isTrusted = false;
    this.timeStamp = performance.now();
    this._path = [];
  }
  get srcElement() { return this.target; }
  get returnValue() { return !this.defaultPrevented; }
  set returnValue(v) { if (!v) this.preventDefault(); }
  get cancelBubble() { return !!this._stop; }
  set cancelBubble(v) { if (v) this._stop = true; }
  preventDefault() { if (this.cancelable && !this._passive) this.defaultPrevented = true; }
  stopPropagation() { this._stop = true; }
  stopImmediatePropagation() { this._stop = this._halt = true; }
  composedPath() { return this.eventPhase ? [...this._path] : []; }
  initEvent(type, bubbles, cancelable) { this.type = type; this.bubbles = !!bubbles; this.cancelable = !!cancelable; }
}
Object.assign(Event, { NONE: 0, CAPTURING_PHASE: 1, AT_TARGET: 2, BUBBLING_PHASE: 3 });

const eventClass = (name, Base, fields) => ({
  [name]: class extends Base {
    constructor(type, init) {
      super(type, init);
      for (const k in fields) this[k] = init?.[k] ?? fields[k];
    }
  },
})[name];
const CustomEvent = eventClass("CustomEvent", Event, { detail: null });
const UIEvent = eventClass("UIEvent", Event, { view: null, detail: 0 });
const keys = { ctrlKey: false, shiftKey: false, altKey: false, metaKey: false };
class ModifierEvent extends UIEvent {
  getModifierState(k) { return !!this[{ Control: "ctrlKey", Shift: "shiftKey", Alt: "altKey", Meta: "metaKey" }[k]]; }
}
const MouseEvent = eventClass("MouseEvent", ModifierEvent, { ...keys, button: 0, buttons: 0, clientX: 0, clientY: 0, screenX: 0, screenY: 0, pageX: 0, pageY: 0, offsetX: 0, offsetY: 0, movementX: 0, movementY: 0, relatedTarget: null });
const PointerEvent = eventClass("PointerEvent", MouseEvent, { pointerId: 0, pointerType: "", isPrimary: false, width: 1, height: 1, pressure: 0 });
const WheelEvent = eventClass("WheelEvent", MouseEvent, { deltaX: 0, deltaY: 0, deltaZ: 0, deltaMode: 0 });
const KeyboardEvent = eventClass("KeyboardEvent", ModifierEvent, { ...keys, key: "", code: "", location: 0, repeat: false, isComposing: false });
// Old code reads keyCode.
const keyCodes = { Backspace: 8, Tab: 9, Enter: 13, Escape: 27, " ": 32, PageUp: 33, PageDown: 34, End: 35, Home: 36, ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, Delete: 46 };
for (const k of ["keyCode", "which"]) Object.defineProperty(KeyboardEvent.prototype, k, { get() { return this.type === "keypress" && this.key.length === 1 ? this.key.charCodeAt(0) : keyCodes[this.key] ?? (/^[a-z0-9]$/i.test(this.key) ? this.key.toUpperCase().charCodeAt(0) : 0); }, configurable: true });
const FocusEvent = eventClass("FocusEvent", UIEvent, { relatedTarget: null });
const InputEvent = eventClass("InputEvent", UIEvent, { data: null, inputType: "", isComposing: false, dataTransfer: null });
const SubmitEvent = eventClass("SubmitEvent", Event, { submitter: null });
const ErrorEvent = eventClass("ErrorEvent", Event, { message: "", filename: "", lineno: 0, colno: 0, error: undefined });
const PromiseRejectionEvent = eventClass("PromiseRejectionEvent", Event, { promise: null, reason: undefined });
const MessageEvent = eventClass("MessageEvent", Event, { data: null, origin: "", lastEventId: "", source: null, ports: [] });
const ToggleEvent = eventClass("ToggleEvent", Event, { oldState: "", newState: "" });
const PopStateEvent = eventClass("PopStateEvent", Event, { state: null });
const HashChangeEvent = eventClass("HashChangeEvent", Event, { oldURL: "", newURL: "" });
const FormDataEvent = eventClass("FormDataEvent", Event, { formData: null });
const StorageEvent = eventClass("StorageEvent", Event, { key: null, oldValue: null, newValue: null, url: "", storageArea: null });

class EventTarget {
  addEventListener(type, cb, options) {
    if (cb == null) return;
    const target = this ?? window;
    const capture = typeof options === "boolean" ? options : !!options?.capture;
    const signal = typeof options === "object" ? options?.signal : null;
    if (signal?.aborted) return;
    const map = target._listeners ?? hide(target, "_listeners", new Map());
    let list = map.get(type);
    if (!list) map.set(type, (list = []));
    if (list.some((l) => l.cb === cb && l.capture === capture)) return;
    list.push({ cb, capture, once: !!options?.once, passive: !!options?.passive });
    signal?.addEventListener("abort", () => target.removeEventListener(type, cb, capture), { once: true });
  }
  removeEventListener(type, cb, options) {
    const target = this ?? window;
    const capture = typeof options === "boolean" ? options : !!options?.capture;
    const list = target._listeners?.get(type);
    const i = list ? list.findIndex((l) => l.cb === cb && l.capture === capture) : -1;
    if (i >= 0) list.splice(i, 1)[0].removed = true;
  }
  dispatchEvent(ev) {
    if (!(ev instanceof Event)) throw new TypeError("dispatchEvent needs an Event");
    if (ev.eventPhase) throw new DOMException("The event is already being dispatched.", "InvalidStateError");
    return dispatch(this ?? window, ev);
  }
}

function hide(target, name, value) {
  Object.defineProperty(target, name, { value, writable: true, configurable: true, enumerable: false });
  return value;
}

function invoke(target, ev, capture) {
  const list = target._listeners?.get(ev.type);
  ev.currentTarget = target;
  if (list) {
    for (const l of [...list]) {
      if (l.removed || l.capture !== capture) continue;
      if (l.once) target.removeEventListener(ev.type, l.cb, l.capture);
      ev._passive = l.passive;
      try {
        if (typeof l.cb === "function") l.cb.call(target, ev);
        else l.cb.handleEvent(ev);
      } catch (e) { reportException(e); }
      ev._passive = false;
      if (ev._halt) return;
    }
  }
  const on = capture ? null : target["on" + ev.type];
  if (typeof on === "function") {
    try {
      if (on.call(target, ev) === false) ev.preventDefault();
    } catch (e) { reportException(e); }
  }
}

function dispatch(target, ev) {
  const path = [];
  for (let n = target; n; n = n.parentNode) path.push(n);
  if (path[path.length - 1] === document && target !== window && ev.type !== "load") path.push(window);
  ev.target = target;
  ev._path = path;
  // The nearest element that does something when clicked.
  let act = null, undo = null;
  if (ev.type === "click" && ev instanceof MouseEvent) {
    act = path.find((n) => n._activate && n._activates());
    undo = act?._before?.();
  }
  for (let i = path.length - 1; i >= 0 && !ev._stop; i--) {
    ev.eventPhase = i ? 1 : 2;
    invoke(path[i], ev, true);
  }
  for (let i = 0; i < path.length && !ev._stop; i++) {
    if (i && !ev.bubbles) break;
    ev.eventPhase = i ? 3 : 2;
    invoke(path[i], ev, false);
  }
  ev.eventPhase = 0;
  ev.currentTarget = null;
  ev._stop = ev._halt = false;
  if (act) {
    if (ev.defaultPrevented) undo?.();
    else act._activate(ev);
  }
  return !ev.defaultPrevented;
}

const fire = (target, type, init, Class = Event) => {
  const ev = new Class(type, init);
  ev.isTrusted = true;
  return dispatch(target, ev);
};

function reportException(error) {
  const message = error instanceof Error ? `${error.name}: ${error.message}` : String(error);
  const ev = new ErrorEvent("error", { message, error, cancelable: true });
  if (dispatch(window, ev)) host.fail(error, "");
}

// ---------- nodes ----------

class NodeList extends Array {
  item(i) { return this[i] ?? null; }
  static get [Symbol.species]() { return Array; }
}
class HTMLCollection extends NodeList {
  namedItem(name) { return this.find((e) => e.getAttribute("id") === name || e.getAttribute("name") === name) ?? null; }
}

const observers = new Set();
function mutated(record) {
  for (const o of observers) o._see(record);
}

let customCount = 0;

class Node extends EventTarget {
  constructor() {
    super();
    this.parentNode = this.firstChild = this.lastChild = this.nextSibling = this.previousSibling = null;
    this._doc = parsing ?? document;
  }
  get ownerDocument() { return this._doc; }
  get parentElement() { return this.parentNode?.nodeType === 1 ? this.parentNode : null; }
  get childNodes() {
    const out = new NodeList();
    for (let n = this.firstChild; n; n = n.nextSibling) out.push(n);
    return out;
  }
  hasChildNodes() { return !!this.firstChild; }
  get isConnected() { return this.getRootNode().nodeType === 9; }
  getRootNode() {
    let n = this;
    while (n.parentNode) n = n.parentNode;
    return n;
  }
  contains(other) {
    for (let n = other; n; n = n.parentNode) if (n === this) return true;
    return false;
  }
  get nodeValue() { return null; }
  set nodeValue(_) {}
  get textContent() {
    let s = "";
    walk(this, (n) => { if (n.nodeType === 3) s += n.data; });
    return s;
  }
  set textContent(v) {
    this.replaceChildren();
    if (v != null && v !== "") this.appendChild(document.createTextNode(v));
  }
  insertBefore(node, ref) {
    if (!(node instanceof Node)) throw new TypeError("insertBefore needs a Node");
    if (node.contains(this)) throw new DOMException("The new child element contains the parent.", "HierarchyRequestError");
    if (ref && ref.parentNode !== this) throw new DOMException("The node before which the new node is to be inserted is not a child of this node.", "NotFoundError");
    if (node === ref) ref = node.nextSibling;
    const nodes = node.nodeType === 11 ? node.childNodes : [node];
    for (const n of nodes) {
      if (n.parentNode) detach(n);
      const doc = this._doc ?? this;
      if (n._doc !== doc) walk(n, (x) => { x._doc = doc; });
    }
    const previousSibling = ref ? ref.previousSibling : this.lastChild;
    for (const n of nodes) link(this, n, ref ?? null);
    if (observers.size && nodes.length) mutated({ type: "childList", target: this, addedNodes: nodes, removedNodes: [], previousSibling, nextSibling: ref ?? null });
    if (this.isConnected) for (const n of nodes) connected(n);
    return node;
  }
  appendChild(node) { return this.insertBefore(node, null); }
  removeChild(node) {
    if (node?.parentNode !== this) throw new DOMException("The node to be removed is not a child of this node.", "NotFoundError");
    detach(node);
    return node;
  }
  replaceChild(node, old) {
    const next = old.nextSibling;
    this.removeChild(old);
    this.insertBefore(node, next === node ? node.nextSibling : next);
    return old;
  }
  moveBefore(node, ref) {
    if (!node.isConnected || !this.isConnected) throw new DOMException("moveBefore needs connected nodes.", "HierarchyRequestError");
    if (node.contains(this)) throw new DOMException("The new child element contains the parent.", "HierarchyRequestError");
    if (ref && ref.parentNode !== this) throw new DOMException("The node before which the node is to be moved is not a child of this node.", "NotFoundError");
    if (node === ref) ref = node.nextSibling;
    const active = document._active;
    unlink(node);
    link(this, node, ref ?? null);
    document._active = active;
  }
  cloneNode(deep) {
    const copy = this._clone();
    if (deep) for (let n = this.firstChild; n; n = n.nextSibling) link(copy, n.cloneNode(true), null);
    return copy;
  }
  isSameNode(n) { return this === n; }
  isEqualNode(n) { return !!n && this.nodeType === n.nodeType && serialize(this) === serialize(n); }
  compareDocumentPosition(other) {
    if (this === other) return 0;
    if (this.contains(other)) return 20;
    if (other.contains(this)) return 10;
    if (this.getRootNode() !== other.getRootNode()) return 37;
    const up = (n) => { const p = []; for (; n; n = n.parentNode) p.unshift(n); return p; };
    const a = up(this), b = up(other);
    let i = 0;
    while (a[i] === b[i]) i++;
    for (let n = a[i]; n; n = n.nextSibling) if (n === b[i]) return 4;
    return 2;
  }
  normalize() {
    for (let n = this.firstChild; n; ) {
      const next = n.nextSibling;
      if (n.nodeType === 3) {
        if (!n.data) detach(n);
        else if (next?.nodeType === 3) { n.data += next.data; detach(next); continue; }
      } else n.normalize?.();
      n = next;
    }
  }
}
const kinds = { ELEMENT_NODE: 1, TEXT_NODE: 3, COMMENT_NODE: 8, DOCUMENT_NODE: 9, DOCUMENT_TYPE_NODE: 10, DOCUMENT_FRAGMENT_NODE: 11, DOCUMENT_POSITION_DISCONNECTED: 1, DOCUMENT_POSITION_PRECEDING: 2, DOCUMENT_POSITION_FOLLOWING: 4, DOCUMENT_POSITION_CONTAINS: 8, DOCUMENT_POSITION_CONTAINED_BY: 16 };
Object.assign(Node, kinds);
for (const k in kinds) Object.defineProperty(Node.prototype, k, { value: kinds[k] });

function link(parent, node, ref) {
  const prev = ref ? ref.previousSibling : parent.lastChild;
  node.parentNode = parent;
  node.previousSibling = prev;
  node.nextSibling = ref;
  if (prev) prev.nextSibling = node; else parent.firstChild = node;
  if (ref) ref.previousSibling = node; else parent.lastChild = node;
}

function unlink(node) {
  const { parentNode: p, previousSibling: a, nextSibling: b } = node;
  if (a) a.nextSibling = b; else p.firstChild = b;
  if (b) b.previousSibling = a; else p.lastChild = a;
  node.parentNode = node.previousSibling = node.nextSibling = null;
}

function detach(node) {
  const live = node.isConnected, active = document._active;
  if (live && active && node.contains(active)) {
    document._active = null;
    fire(active, "blur", { composed: true }, FocusEvent);
    fire(active, "focusout", { bubbles: true, composed: true }, FocusEvent);
  }
  const { parentNode: p, previousSibling, nextSibling } = node;
  if (!p) return;
  if (node._isSheet) rules = null;
  unlink(node);
  if (observers.size) mutated({ type: "childList", target: p, addedNodes: [], removedNodes: [node], previousSibling, nextSibling });
  if (live && customCount) walk(node, (n) => { if (n._custom) guard(() => n.disconnectedCallback?.()); });
}

const guard = (fn) => { try { fn(); } catch (e) { reportException(e); } };

function connected(node) {
  if (!node.firstChild && !node._isScript && !node._isSheet && !customCount) return;
  const found = [];
  walk(node, (n) => { if (n._isScript || n._isSheet || (customCount && n.nodeType === 1 && n.localName.includes("-"))) found.push(n); });
  for (const n of found) {
    if (!n.isConnected) continue;
    if (n._isScript) runScript(n);
    else if (n._isSheet) { rules = null; setTimeout(() => fire(n, "load"), 0); }
    else if (!n._custom) upgrade(n);
    else guard(() => n.connectedCallback?.());
  }
}

// walk visits node and everything in it, in document order. Returning false
// from fn skips a node's children.
function walk(node, fn) {
  let n = node;
  for (;;) {
    const into = fn(n) !== false;
    if (into && n.firstChild) { n = n.firstChild; continue; }
    while (n !== node && !n.nextSibling) n = n.parentNode;
    if (n === node) return;
    n = n.nextSibling;
  }
}

const toNodes = (items) => items.map((n) => (n instanceof Node ? n : document.createTextNode(String(n))));
const oneNode = (items) => {
  if (items.length === 1) return toNodes(items)[0];
  const all = new DocumentFragment();
  for (const n of toNodes(items)) all.appendChild(n);
  return all;
};
const childMethods = {
  before(...items) { const p = this.parentNode; if (p) for (const n of toNodes(items)) p.insertBefore(n, this); },
  after(...items) {
    const p = this.parentNode;
    if (!p) return;
    let ref = this.nextSibling;
    while (ref && items.includes(ref)) ref = ref.nextSibling;
    for (const n of toNodes(items)) p.insertBefore(n, ref);
  },
  replaceWith(...items) {
    const p = this.parentNode;
    if (!p) return;
    let ref = this.nextSibling;
    while (ref && items.includes(ref)) ref = ref.nextSibling;
    if (!items.includes(this)) detach(this);
    for (const n of toNodes(items)) p.insertBefore(n, ref);
  },
  remove() { if (this.parentNode) detach(this); },
};
const siblings = {
  get nextElementSibling() { let n = this.nextSibling; while (n && n.nodeType !== 1) n = n.nextSibling; return n; },
  get previousElementSibling() { let n = this.previousSibling; while (n && n.nodeType !== 1) n = n.previousSibling; return n; },
};
const parentMethods = {
  append(...items) { if (items.length) this.insertBefore(oneNode(items), null); },
  prepend(...items) { if (items.length) this.insertBefore(oneNode(items), this.firstChild); },
  replaceChildren(...items) {
    const nodes = toNodes(items);
    while (this.firstChild) detach(this.firstChild);
    if (nodes.length) this.insertBefore(oneNode(nodes), null);
  },
  get children() {
    const out = new HTMLCollection();
    for (let n = this.firstChild; n; n = n.nextSibling) if (n.nodeType === 1) out.push(n);
    return out;
  },
  get childElementCount() { return this.children.length; },
  get firstElementChild() { let n = this.firstChild; while (n && n.nodeType !== 1) n = n.nextSibling; return n; },
  get lastElementChild() { let n = this.lastChild; while (n && n.nodeType !== 1) n = n.previousSibling; return n; },
  querySelector(s) { return select(this, s, true)[0] ?? null; },
  querySelectorAll(s) { return select(this, s, false); },
  getElementsByTagName(name) {
    const out = new HTMLCollection(), n = lower(name);
    walk(this, (e) => { if (e !== this && e.nodeType === 1 && (name === "*" || lower(e.localName) === n)) out.push(e); });
    return out;
  },
  getElementsByClassName(names) {
    const want = squash(names).split(" "), out = new HTMLCollection();
    walk(this, (e) => { if (e !== this && e.nodeType === 1 && want.every((c) => e.classList.contains(c))) out.push(e); });
    return out;
  },
};
const mixin = (Class, ...parts) => {
  for (const part of parts) for (const k of Object.getOwnPropertyNames(part)) {
    Object.defineProperty(Class.prototype, k, { ...Object.getOwnPropertyDescriptor(part, k), enumerable: false });
  }
};

class CharacterData extends Node {
  constructor(data) { super(); this._data = data === undefined ? "" : String(data); }
  get data() { return this._data; }
  set data(v) {
    const oldValue = this._data;
    this._data = v == null ? "" : String(v);
    if (observers.size) mutated({ type: "characterData", target: this, addedNodes: [], removedNodes: [], oldValue });
  }
  get nodeValue() { return this._data; }
  set nodeValue(v) { this.data = v; }
  get textContent() { return this._data; }
  set textContent(v) { this.data = v; }
  get length() { return this._data.length; }
  appendData(s) { this.data += s; }
  _clone() { return new this.constructor(this._data); }
}
mixin(CharacterData, childMethods, siblings);
class Text extends CharacterData {
  get nodeType() { return 3; }
  get nodeName() { return "#text"; }
  get wholeText() { return this._data; }
  splitText(at) {
    const rest = new Text(this._data.slice(at));
    this.data = this._data.slice(0, at);
    this.parentNode?.insertBefore(rest, this.nextSibling);
    return rest;
  }
}
class Comment extends CharacterData {
  get nodeType() { return 8; }
  get nodeName() { return "#comment"; }
}
class DocumentType extends Node {
  constructor(name) { super(); this.name = name; }
  get nodeType() { return 10; }
  get nodeName() { return this.name; }
  _clone() { return new DocumentType(this.name); }
}
class DocumentFragment extends Node {
  get nodeType() { return 11; }
  get nodeName() { return "#document-fragment"; }
  getElementById(id) { return byId(this, id); }
  _clone() { return new DocumentFragment(); }
}
mixin(DocumentFragment, parentMethods);

// Range only parses markup, since nothing here has a place on a screen.
class Range {
  constructor() {
    this.startContainer = document;
    return new Proxy(this, { get(r, k) { if (k in r || typeof k === "symbol") return r[k]; throw missing(`Range.${k}`); } });
  }
  selectNode(n) {
    if (!n.parentNode) throw new DOMException("The given Node has no parent.", "InvalidNodeTypeError");
    this.startContainer = n.parentNode;
  }
  selectNodeContents(n) { this.startContainer = n; }
  createContextualFragment(html) {
    let at = this.startContainer;
    if (at.nodeType !== 1) at = at.parentElement;
    const f = new DocumentFragment();
    f.append(...parseFragment(html, !at || at.localName === "html" ? document.body : at));
    return f;
  }
}

const byId = (root, id) => {
  let found = null;
  id = String(id);
  if (known) return once("ids", root, idsIn).get(id) ?? null;
  walk(root, (n) => {
    if (found) return false;
    if (n.nodeType === 1 && n._attrs.get("id") === id) found = n;
  });
  return found;
};

// idsIn gives the first element of each id in root.
const idsIn = (root) => {
  const all = new Map();
  walk(root, (n) => {
    const id = n.nodeType === 1 ? n._attrs.get("id") : undefined;
    if (id !== undefined && !all.has(id)) all.set(id, n);
  });
  return all;
};

// ---------- elements ----------

class Attr {
  constructor(el, name) { this.ownerElement = el; this.name = this.nodeName = name; this._value = ""; }
  get localName() { return this.name.replace(/^.*:/, ""); }
  get prefix() { return this.name.includes(":") ? this.name.split(":")[0] : null; }
  get value() { return this.ownerElement ? this.ownerElement.getAttribute(this.name) ?? "" : this._value; }
  set value(v) { if (this.ownerElement) this.ownerElement.setAttribute(this.name, v); else this._value = String(v); }
  get nodeValue() { return this.value; }
  set nodeValue(v) { this.value = v; }
  get textContent() { return this.value; }
  cloneNode() { const a = new Attr(null, this.name); a.value = this.value; return a; }
}
class NamedNodeMap extends Array {
  item(i) { return this[i] ?? null; }
  getNamedItem(name) { return this.find((a) => a.name === lower(name)) ?? null; }
  static get [Symbol.species]() { return Array; }
}

class DOMTokenList {
  constructor(el, attr) { this._el = el; this._attr = attr; }
  get _list() { return [...new Set((this._el.getAttribute(this._attr) || "").split(/[ \t\r\n\f]+/).filter(Boolean))]; }
  _set(list) { if (list.length || this._el.hasAttribute(this._attr)) this._el.setAttribute(this._attr, list.join(" ")); }
  _check(t) {
    t = String(t);
    if (!t) throw new DOMException("The token provided must not be empty.", "SyntaxError");
    if (/\s/.test(t)) throw new DOMException(`The token provided ('${t}') contains HTML space characters, which are not valid in tokens.`, "InvalidCharacterError");
    return t;
  }
  get length() { return this._list.length; }
  get value() { return this._el.getAttribute(this._attr) || ""; }
  set value(v) { this._el.setAttribute(this._attr, v); }
  item(i) { return this._list[i] ?? null; }
  contains(t) { return this._list.includes(String(t)); }
  add(...ts) { ts.forEach(this._check); this._set([...new Set([...this._list, ...ts.map(String)])]); }
  remove(...ts) { ts.forEach(this._check); this._set(this._list.filter((t) => !ts.includes(t))); }
  toggle(t, force) {
    const on = force ?? !this.contains(this._check(t));
    if (on) this.add(t); else this.remove(t);
    return !!on;
  }
  replace(a, b) {
    if (!this.contains(a)) return false;
    this._set([...new Set(this._list.map((t) => (t === a ? b : t)))]);
    return true;
  }
  forEach(fn, self) { this._list.forEach(fn, self); }
  [Symbol.iterator]() { return this._list[Symbol.iterator](); }
  toString() { return this.value; }
}

const kebab = (s) => s.replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());
const camel = (s) => s.replace(/-([a-z])/g, (_, c) => c.toUpperCase());

class CSSStyleDeclaration {
  constructor(el, computed) {
    hide(this, "_el", el);
    hide(this, "_computed", computed);
    return new Proxy(this, {
      get: (t, k) => {
        if (typeof k !== "string" || k in t) return Reflect.get(t, k, t);
        return t.getPropertyValue(k === "cssFloat" ? "float" : kebab(k));
      },
      set: (t, k, v) => {
        if (k === "cssText") t.cssText = v;
        else if (typeof k === "string") t.setProperty(k === "cssFloat" ? "float" : kebab(k), v);
        return true;
      },
    });
  }
  _read() {
    const out = new Map();
    for (const part of (this._el.getAttribute("style") || "").match(/(?:[^;("']|\([^)]*\)|"[^"]*"|'[^']*')+/g) || []) {
      const i = part.indexOf(":");
      if (i < 0) continue;
      const name = part.slice(0, i).trim();
      const value = part.slice(i + 1).trim();
      if (name && value) out.set(name.startsWith("--") ? name : lower(name), value);
    }
    return out;
  }
  _write(map) {
    if (this._computed) throw new DOMException("These styles are computed, and therefore read-only.", "NoModificationAllowedError");
    this._el.setAttribute("style", [...map].map(([k, v]) => `${k}: ${v};`).join(" "));
  }
  get cssText() { return this._el.getAttribute("style") || ""; }
  set cssText(v) { this._el.setAttribute("style", v); }
  get length() { return this._read().size; }
  item(i) { return [...this._read().keys()][i] ?? ""; }
  getPropertyValue(name) {
    if (this._computed && name === "display") return shownDisplay(this._el);
    if (this._computed && name === "visibility") return isShown(this._el) ? "visible" : "hidden";
    return (this._read().get(name) || "").replace(/\s*!important$/, "");
  }
  getPropertyPriority(name) { return /!important$/.test(this._read().get(name) || "") ? "important" : ""; }
  setProperty(name, value, priority) {
    const map = this._read();
    value = value == null ? "" : String(value).trim();
    if (value) map.set(name, value + (priority ? " !important" : ""));
    else if (!map.delete(name)) return;
    this._write(map);
  }
  removeProperty(name) {
    const old = this.getPropertyValue(name);
    this.setProperty(name, "");
    return old;
  }
}

const dataAttr = (k) => "data-" + kebab(k);
const datasetHandler = {
  get: (el, k) => (typeof k === "string" ? el.getAttribute(dataAttr(k)) ?? undefined : undefined),
  set: (el, k, v) => (el.setAttribute(dataAttr(k), v), true),
  has: (el, k) => typeof k === "string" && el.hasAttribute(dataAttr(k)),
  deleteProperty: (el, k) => (el.removeAttribute(dataAttr(k)), true),
  ownKeys: (el) => el.getAttributeNames().filter((n) => n.startsWith("data-")).map((n) => camel(n.slice(5))),
  getOwnPropertyDescriptor: (el, k) => {
    const value = el.getAttribute(dataAttr(k));
    return value === null ? undefined : { value, writable: true, enumerable: true, configurable: true };
  },
};

class DOMRect {
  constructor(x = 0, y = 0, width = 0, height = 0) { Object.assign(this, { x, y, width, height, left: x, top: y, right: x + width, bottom: y + height }); }
  toJSON() { return { ...this }; }
}

class Element extends Node {
  constructor() {
    super();
    const made = making;
    if (!made) throw new TypeError("Illegal constructor");
    this.localName = made.name;
    this.namespaceURI = made.ns;
    this._attrs = new Map();
  }
  get nodeType() { return 1; }
  get tagName() { return this.namespaceURI === HTML ? this.localName.toUpperCase() : this.localName; }
  get nodeName() { return this.tagName; }
  get prefix() { return null; }

  _name(name) { return this.namespaceURI === HTML ? lower(name) : String(name); }
  getAttribute(name) { return this._attrs.get(this._name(name)) ?? null; }
  hasAttribute(name) { return this._attrs.has(this._name(name)); }
  setAttribute(name, value) {
    name = this._name(name);
    if (!name || /[\s"'>/=]/.test(name)) throw new DOMException(`'${name}' is not a valid attribute name.`, "InvalidCharacterError");
    const old = this._attrs.get(name) ?? null;
    value = String(value);
    this._attrs.set(name, value);
    this._changed(name, old, value);
  }
  removeAttribute(name) {
    name = this._name(name);
    const old = this._attrs.get(name);
    if (old === undefined) return;
    this._attrs.delete(name);
    this._changed(name, old, null);
  }
  toggleAttribute(name, force) {
    const has = this.hasAttribute(name);
    if (force ?? !has) { if (!has) this.setAttribute(name, ""); return true; }
    this.removeAttribute(name);
    return false;
  }
  _changed(name, old, value) {
    if (observers.size) mutated({ type: "attributes", target: this, attributeName: name, addedNodes: [], removedNodes: [], oldValue: old });
    if (this._custom?.observed.has(name)) guard(() => this.attributeChangedCallback(name, old, value, null));
    this._attrChanged?.(name, old, value);
  }
  getAttributeNames() { return [...this._attrs.keys()]; }
  hasAttributes() { return this._attrs.size > 0; }
  get attributes() { return NamedNodeMap.from(this._attrs.keys(), (name) => new Attr(this, name)); }
  getAttributeNode(name) { return this.hasAttribute(name) ? new Attr(this, this._name(name)) : null; }
  setAttributeNode(a) { this.setAttribute(a.name, a.value); }
  _nsName(ns, name) { return name; }
  getAttributeNS(ns, name) {
    if (this._attrs.has(name)) return this._attrs.get(name);
    for (const [k, v] of this._attrs) if (k.endsWith(":" + name)) return v;
    return null;
  }
  setAttributeNS(ns, name, value) { const old = this._attrs.get(name) ?? null; this._attrs.set(String(name), String(value)); this._changed(name, old, String(value)); }
  removeAttributeNS(ns, name) { for (const k of [...this._attrs.keys()]) if (k === name || k.endsWith(":" + name)) this.removeAttribute(k); }
  hasAttributeNS(ns, name) { return this.getAttributeNS(ns, name) !== null; }

  get classList() { return (this._classes ??= new DOMTokenList(this, "class")); }
  set classList(v) { this.setAttribute("class", v); }
  get part() { return new DOMTokenList(this, "part"); }
  get innerHTML() {
    const from = this.localName === "template" && this.content ? this.content : this;
    let s = "";
    for (let n = from.firstChild; n; n = n.nextSibling) s += serialize(n);
    return s;
  }
  set innerHTML(html) {
    const nodes = parseFragment(html, this);
    (this.localName === "template" && this.content ? this.content : this).replaceChildren(...nodes);
  }
  setHTMLUnsafe(html) { this.innerHTML = html; }
  get outerHTML() { return serialize(this); }
  set outerHTML(html) { this.replaceWith(...parseFragment(html, this.parentNode)); }
  insertAdjacentElement(where, node) {
    switch (lower(where)) {
      case "beforebegin": this.before(node); break;
      case "afterbegin": this.prepend(node); break;
      case "beforeend": this.append(node); break;
      case "afterend": this.after(node); break;
      default: throw new DOMException(`'${where}' is not a valid position.`, "SyntaxError");
    }
    return node;
  }
  insertAdjacentText(where, text) { this.insertAdjacentElement(where, document.createTextNode(text)); }
  insertAdjacentHTML(where, html) {
    const outside = /^(beforebegin|afterend)$/i.test(where);
    const fragment = document.createDocumentFragment();
    fragment.append(...parseFragment(html, outside ? this.parentNode : this));
    this.insertAdjacentElement(where, fragment);
  }

  matches(s) { return matchList(this, compile(s), this); }
  closest(s) {
    const list = compile(s);
    for (let n = this; n?.nodeType === 1; n = n.parentNode) if (matchList(n, list, this)) return n;
    return null;
  }
  get assignedSlot() { return null; }
  get shadowRoot() { return null; }
  attachShadow() { throw missing("shadow DOM"); }

  // There is no layout, so every box is empty.
  getBoundingClientRect() { return new DOMRect(); }
  getClientRects() { return []; }
  scrollIntoView() {}
  scroll() {}
  scrollTo() {}
  scrollBy() {}
  checkVisibility() { return isVisible(this); }
  setPointerCapture() {}
  releasePointerCapture() {}
  hasPointerCapture() { return false; }
  getAnimations() { return []; }
  animate() {
    const a = new EventTarget();
    Object.assign(a, { playState: "finished", currentTime: 0, cancel() {}, finish() {}, play() {}, pause() {}, reverse() {}, commitStyles() {} });
    a.finished = a.ready = Promise.resolve(a);
    setTimeout(() => { a.onfinish?.(new Event("finish")); a.dispatchEvent(new Event("finish")); }, 0);
    return a;
  }

  get tabIndex() {
    const n = parseInt(this.getAttribute("tabindex"), 10);
    return Number.isNaN(n) ? (nativelyFocusable(this) ? 0 : -1) : n;
  }
  set tabIndex(v) { this.setAttribute("tabindex", v); }
  focus() { if (focusable(this)) moveFocus(this); }
  blur() { if (document._active === this) moveFocus(null); }

  _clone() {
    const copy = create(this.localName, this.namespaceURI);
    for (const [k, v] of this._attrs) copy._attrs.set(k, v);
    this._copyState?.(copy);
    return copy;
  }
  get [Symbol.toStringTag]() { return this.constructor.name; }
}
mixin(Element, childMethods, siblings, parentMethods);
for (const k of ["clientWidth", "clientHeight", "clientTop", "clientLeft", "scrollWidth", "scrollHeight"]) Object.defineProperty(Element.prototype, k, { get: () => 0, configurable: true });
for (const k of ["scrollTop", "scrollLeft"]) Object.defineProperty(Element.prototype, k, { get() { return this["_" + k] || 0; }, set(v) { this["_" + k] = Number(v) || 0; }, configurable: true });

// Properties that mirror attributes.
const reflect = (Class, kind, names) => {
  for (const entry of names.split(" ")) {
    const [prop, name = prop.toLowerCase()] = entry.split(":");
    Object.defineProperty(Class.prototype, prop, { configurable: true, enumerable: true, ...kind(name) });
  }
};
const string = (name) => ({ get() { return this.getAttribute(name) ?? ""; }, set(v) { this.setAttribute(name, v); } });
const nullable = (name) => ({ get() { return this.getAttribute(name); }, set(v) { if (v == null) this.removeAttribute(name); else this.setAttribute(name, v); } });
const boolean = (name) => ({ get() { return this.hasAttribute(name); }, set(v) { this.toggleAttribute(name, !!v); } });
const number = (fallback) => (name) => ({
  get() { const n = parseInt(this.getAttribute(name), 10); return Number.isNaN(n) ? fallback : n; },
  set(v) { this.setAttribute(name, String(Math.trunc(Number(v)) || 0)); },
});
const address = (name) => ({
  get() { const v = this.getAttribute(name); return v === null ? "" : parseURL(v, document.baseURI)?.[0] ?? v; },
  set(v) { this.setAttribute(name, v); },
});
reflect(Element, string, "id className:class slot");
reflect(Element, nullable, "role " + ["ActiveDescendant", "AutoComplete", "Busy", "Checked", "Controls", "Current", "Description", "Disabled", "Expanded", "HasPopup", "Hidden", "Invalid", "KeyShortcuts", "Label", "Level", "Live", "Modal", "MultiSelectable", "Orientation", "Placeholder", "PosInSet", "Pressed", "ReadOnly", "Required", "RoleDescription", "Selected", "SetSize", "Sort", "ValueMax", "ValueMin", "ValueNow", "ValueText"].map((n) => `aria${n}:aria-${n.toLowerCase()}`).join(" "));

const styled = {
  get style() { return (this._style ??= new CSSStyleDeclaration(this, false)); },
  set style(v) { this.setAttribute("style", v); },
  get dataset() { return (this._dataset ??= new Proxy(this, datasetHandler)); },
};
class SVGElement extends Element {
  get className() { return { baseVal: this.getAttribute("class") ?? "", animVal: this.getAttribute("class") ?? "" }; }
  get ownerSVGElement() { return this.parentElement?.closest("svg") ?? null; }
  getBBox() { return new DOMRect(); }
}
mixin(SVGElement, styled);
class MathMLElement extends Element {}
mixin(MathMLElement, styled);

const popped = new Set();
class HTMLElement extends Element {
  constructor() {
    if (upgrading) {
      const el = upgrading;
      upgrading = null;
      Object.setPrototypeOf(el, new.target.prototype);
      return el;
    }
    // new MyElement() for a registered custom element.
    const own = making ? null : registry.names.get(new.target);
    const saved = making;
    if (own) making = { name: own, ns: HTML };
    try { super(); } finally { making = saved; }
    if (own) this._custom = registry.defs.get(own);
  }
  click() {
    if (this.disabled) return;
    const ev = new PointerEvent("click", { bubbles: true, cancelable: true, composed: true, view: window });
    dispatch(this, ev);
  }
  get innerText() { return visibleText(this); }
  set innerText(v) { this.textContent = v; }
  get outerText() { return this.innerText; }
  get isContentEditable() { return !!this.closest("[contenteditable]:not([contenteditable=false])"); }
  get offsetParent() { return isVisible(this) ? document.body : null; }
  get hidden() { return this.hasAttribute("hidden"); }
  set hidden(v) { if (v === "until-found") this.setAttribute("hidden", v); else this.toggleAttribute("hidden", !!v); }
  get popover() { return this.getAttribute("popover"); }
  set popover(v) { if (v == null) this.removeAttribute("popover"); else this.setAttribute("popover", v); }
  showPopover() { this._popover(true); }
  hidePopover() { this._popover(false); }
  togglePopover(force) { const on = typeof force === "object" ? force?.force : force; this._popover(on ?? !this._popped); return !!this._popped; }
  _popover(on) {
    if (!this.hasAttribute("popover")) throw new DOMException("Not supported on elements that do not have a valid value for the 'popover' attribute", "NotSupportedError");
    if (!!this._popped === on) return;
    const init = { oldState: on ? "closed" : "open", newState: on ? "open" : "closed" };
    if (!fire(this, "beforetoggle", { ...init, cancelable: on }, ToggleEvent)) return;
    // Opening an "auto" popover closes the others.
    if (on && this.getAttribute("popover") !== "manual") {
      for (const el of [...popped]) if (el !== this && el.getAttribute("popover") !== "manual" && !el.contains(this)) el._popover(false);
    }
    this._popped = on;
    if (on) popped.add(this); else popped.delete(this);
    if (on) this.querySelector("[autofocus]")?.focus();
    setTimeout(() => fire(this, "toggle", init, ToggleEvent), 0);
  }
}
mixin(HTMLElement, styled);
reflect(HTMLElement, string, "title lang dir accessKey nonce enterKeyHint inputMode contentEditable");
reflect(HTMLElement, boolean, "autofocus inert");
for (const k of ["offsetWidth", "offsetHeight", "offsetTop", "offsetLeft"]) Object.defineProperty(HTMLElement.prototype, k, { get: () => 0, configurable: true });
Object.defineProperty(HTMLElement.prototype, "draggable", { get() { return this.getAttribute("draggable") === "true"; }, set(v) { this.setAttribute("draggable", !!v); }, configurable: true });

let making = null, upgrading = null;
const classes = Object.create(null);

function create(name, ns = HTML) {
  const Class = ns === HTML ? classes[name] ?? (name.includes("-") ? HTMLElement : HTMLUnknownElement) : ns === SVG ? SVGElement : ns === MATHML ? MathMLElement : Element;
  const saved = making;
  making = { name, ns };
  try { return new Class(); } finally { making = saved; }
}

// ---------- custom elements ----------

const registry = { defs: new Map(), names: new Map(), waiting: new Map() };
const customElements = {
  define(name, Class) {
    if (!/^[a-z][a-z0-9._-]*-[a-z0-9._-]*$/.test(name)) throw new DOMException(`"${name}" is not a valid custom element name`, "SyntaxError");
    if (registry.defs.has(name)) throw new DOMException(`the name "${name}" has already been used with this registry`, "NotSupportedError");
    registry.defs.set(name, { Class, observed: new Set(Class.observedAttributes || []) });
    registry.names.set(Class, name);
    customCount++;
    for (const el of select(document, name, false)) upgrade(el);
    registry.waiting.get(name)?.resolve(Class);
  },
  get: (name) => registry.defs.get(name)?.Class,
  getName: (Class) => registry.names.get(Class) ?? null,
  upgrade(root) { walk(root, (n) => { if (n.nodeType === 1) upgrade(n); }); },
  whenDefined(name) {
    const def = registry.defs.get(name);
    if (def) return Promise.resolve(def.Class);
    if (!registry.waiting.has(name)) registry.waiting.set(name, Promise.withResolvers());
    return registry.waiting.get(name).promise;
  },
};

function upgrade(el) {
  const def = registry.defs.get(el.localName);
  if (!def || el._custom || el.namespaceURI !== HTML) return;
  el._custom = def;
  guard(() => {
    upgrading = el;
    try { new def.Class(); } finally { upgrading = null; }
    for (const [k, v] of el._attrs) if (def.observed.has(k)) el.attributeChangedCallback(k, null, v, null);
    if (el.isConnected) el.connectedCallback?.();
  });
}

// ---------- parsing and serializing ----------

// The host sends a tree as one flat list; see parse.go.
function build(list, into, scripts) {
  let parent = into, i = 0;
  const stack = [];
  while (i < list.length) {
    const op = list[i++];
    if (op === 1) {
      const el = create(list[i++], list[i++]);
      for (let n = list[i++]; n > 0; n--) el._attrs.set(list[i++], list[i++]);
      if (el._isScript && !scripts) el._started = true;
      link(parent, el, null);
      stack.push(parent);
      parent = el.localName === "template" && el.namespaceURI === HTML ? el.content : el;
    } else if (op === 0) parent = stack.pop();
    else if (op === 3) link(parent, new Text(list[i++]), null);
    else if (op === 8) link(parent, new Comment(list[i++]), null);
    else link(parent, new DocumentType(list[i++]), null);
  }
}

function parseFragment(html, context) {
  const holder = new DocumentFragment();
  const el = context?.nodeType === 1 ? context : null;
  build(host.parseFragment(String(html ?? ""), el ? el.localName : "body", el ? el.namespaceURI : HTML), holder, false);
  const nodes = holder.childNodes;
  for (const n of nodes) unlink(n);
  return nodes;
}

const voids = new Set(["area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr"]);
const raw = new Set(["style", "script", "xmp", "iframe", "noembed", "noframes", "plaintext", "noscript"]);
const escapeText = (s) => s.replace(/&/g, "&amp;").replace(/\u00a0/g, "&nbsp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
const escapeAttr = (s) => s.replace(/&/g, "&amp;").replace(/\u00a0/g, "&nbsp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

function serialize(node) {
  switch (node.nodeType) {
    case 3: return raw.has(node.parentNode?.localName) ? node.data : escapeText(node.data);
    case 8: return `<!--${node.data}-->`;
    case 10: return `<!DOCTYPE ${node.name}>`;
    case 1: {
      let s = "<" + node.localName;
      for (const [k, v] of node._attrs) s += ` ${k}="${escapeAttr(v)}"`;
      s += ">";
      return voids.has(node.localName) ? s : `${s}${node.innerHTML}</${node.localName}>`;
    }
  }
  let s = "";
  for (let n = node.firstChild; n; n = n.nextSibling) s += serialize(n);
  return s;
}

// ---------- document ----------

class Document extends Node {
  constructor() { super(); this._active = null; this._doc = null; this.readyState = "complete"; }
  get nodeType() { return 9; }
  get nodeName() { return "#document"; }
  get documentElement() { return this.firstElementChild; }
  _part(name) { const h = this.documentElement; for (let n = h?.firstChild; n; n = n.nextSibling) if (n.localName === name) return n; return null; }
  get head() { return this._part("head"); }
  get body() { return this._part("body"); }
  set body(el) { const old = this.body; if (old) old.replaceWith(el); else this.documentElement.append(el); }
  get doctype() { let n = this.firstChild; while (n && n.nodeType !== 10) n = n.nextSibling; return n; }
  get title() { return squash(select(this, "title", true).find((t) => t.namespaceURI === HTML)?.textContent ?? ""); }
  set title(v) {
    let t = this.querySelector("title");
    if (!t) this.head?.append((t = create("title")));
    if (t) t.textContent = v;
  }
  get activeElement() { return this._active ?? this.body; }
  hasFocus() { return true; }
  get URL() { return this === document ? location.href : "about:blank"; }
  get documentURI() { return this.URL; }
  get baseURI() { const b = select(document, "base[href]", true)[0]; return b ? parseURL(b.getAttribute("href"), location.href)?.[0] ?? location.href : location.href; }
  get location() { return this === document ? location : null; }
  set location(v) { location.href = v; }
  get defaultView() { return this === document ? window : null; }
  get compatMode() { return "CSS1Compat"; }
  get characterSet() { return "UTF-8"; }
  get contentType() { return "text/html"; }
  get referrer() { return host.referrer; }
  get domain() { return location.hostname; }
  get hidden() { return false; }
  get visibilityState() { return "visible"; }
  get cookie() { return host.cookies(); }
  set cookie(v) { host.setCookie(String(v)); }
  get currentScript() { return this._script ?? null; }
  get forms() { return HTMLCollection.from(this.querySelectorAll("form")); }
  get images() { return HTMLCollection.from(this.querySelectorAll("img")); }
  get links() { return HTMLCollection.from(this.querySelectorAll("a[href],area[href]")); }
  get scripts() { return HTMLCollection.from(this.querySelectorAll("script")); }
  get styleSheets() { return []; }
  get adoptedStyleSheets() { return (this._sheets ??= []); }
  set adoptedStyleSheets(v) { this._sheets = v; }
  get scrollingElement() { return this.documentElement; }
  get fullscreenElement() { return null; }
  get pointerLockElement() { return null; }
  get fonts() { return { ready: Promise.resolve(), load: () => Promise.resolve([]), check: () => true, addEventListener() {}, removeEventListener() {} }; }
  get implementation() { return { createHTMLDocument: (title = "") => { const d = parseDocument("<!doctype html><title></title>"); d.title = title; return d; }, hasFeature: () => true }; }
  createElement(name, options) {
    name = lower(name);
    if (!/^[a-z][^\s/>\0]*$/.test(name)) throw new DOMException(`The tag name provided ('${name}') is not a valid name.`, "InvalidCharacterError");
    const el = create(name);
    if (customCount && registry.defs.has(name)) upgrade(el);
    return el;
  }
  createElementNS(ns, name) { return create(String(name).replace(/^.*:/, ""), ns || ""); }
  createTextNode(s) { return new Text(s); }
  createComment(s) { return new Comment(s); }
  createDocumentFragment() { return new DocumentFragment(); }
  createAttribute(name) { return new Attr(null, lower(name)); }
  createEvent() { return new Event(""); }
  createTreeWalker(root, show = 0xffffffff, filter = null) { return new TreeWalker(root, show, filter); }
  createRange() { return new Range(); }
  getSelection() { return null; }
  elementFromPoint() { return null; }
  execCommand() { return false; }
  startViewTransition(arg) {
    const update = typeof arg === "function" ? arg : arg?.update;
    const done = Promise.resolve().then(() => update?.());
    return { updateCallbackDone: done, ready: done, finished: done, skipTransition() {} };
  }
  importNode(node, deep) { return node.cloneNode(deep); }
  adoptNode(node) { if (node.parentNode) detach(node); return node; }
  getElementById(id) { return byId(this, id); }
  getElementsByName(name) { const out = new NodeList(); walk(this, (n) => { if (n.nodeType === 1 && n.getAttribute("name") === name) out.push(n); }); return out; }
  open() { throw missing("document.write"); }
  write() { throw missing("document.write"); }
  _clone() { return new Document(); }
  static parseHTMLUnsafe(html) { return parseDocument(html); }
}
mixin(Document, parentMethods);
class HTMLDocument extends Document {}

function parseDocument(html) {
  const d = new HTMLDocument(), saved = parsing;
  parsing = d;
  try { build(host.parseDocument(String(html)), d, false); } finally { parsing = saved; }
  return d;
}
class DOMParser {
  parseFromString(text, type) {
    if (type !== "text/html") throw missing(`DOMParser for ${type}`);
    return parseDocument(text);
  }
}

class TreeWalker {
  constructor(root, show, filter) { this.root = this.currentNode = root; this.whatToShow = show >>> 0; this.filter = filter; }
  _accept(n) {
    if (!(this.whatToShow & (1 << (n.nodeType - 1)))) return 3;
    const f = this.filter;
    return f ? (typeof f === "function" ? f(n) : f.acceptNode(n)) : 1;
  }
  nextNode() {
    let n = this.currentNode, into = true;
    for (;;) {
      if (into && n.firstChild) n = n.firstChild;
      else {
        while (n !== this.root && !n.nextSibling) n = n.parentNode;
        if (n === this.root) return null;
        n = n.nextSibling;
      }
      const got = this._accept(n);
      if (got === 1) return (this.currentNode = n);
      into = got !== 2;
    }
  }
}
const NodeFilter = { FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3, SHOW_ALL: 0xffffffff, SHOW_ELEMENT: 1, SHOW_TEXT: 4, SHOW_COMMENT: 128 };

class MutationObserver {
  constructor(fn) { this._fn = fn; this._targets = []; this._records = []; }
  observe(target, options = {}) {
    if (options.childList === undefined && options.attributes === undefined && options.characterData === undefined && !options.attributeFilter && !options.attributeOldValue && !options.characterDataOldValue) {
      throw new TypeError("The options object must set at least one of 'attributes', 'characterData', or 'childList' to true.");
    }
    options = { ...options, attributes: options.attributes ?? !!(options.attributeFilter || options.attributeOldValue), characterData: options.characterData ?? !!options.characterDataOldValue };
    this._targets = this._targets.filter((t) => t.target !== target);
    this._targets.push({ target, options });
    observers.add(this);
  }
  disconnect() { this._targets = []; this._records = []; observers.delete(this); }
  takeRecords() { return this._records.splice(0); }
  _see(r) {
    for (const { target, options: o } of this._targets) {
      if (!o[r.type] || !(r.target === target || (o.subtree && target.contains(r.target)))) continue;
      if (o.attributeFilter && r.type === "attributes" && !o.attributeFilter.includes(r.attributeName)) continue;
      const old = r.type === "attributes" ? o.attributeOldValue : o.characterDataOldValue;
      this._records.push({ attributeName: null, attributeNamespace: null, previousSibling: null, nextSibling: null, ...r, oldValue: old ? r.oldValue ?? null : null });
      if (this._records.length === 1) queueMicrotask(() => { const list = this.takeRecords(); if (list.length) guard(() => this._fn(list, this)); });
      return;
    }
  }
}

document = new HTMLDocument();
