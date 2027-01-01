// HTML elements: links, forms and their fields, dialogs, media.

class HTMLUnknownElement extends HTMLElement {}
const define = (Class, ...names) => { for (const n of names) classes[n] = Class; return Class; };
const plain = {};
for (const [Class, names] of Object.entries({
  HTMLHtmlElement: "html", HTMLHeadElement: "head", HTMLBodyElement: "body", HTMLDivElement: "div", HTMLSpanElement: "span", HTMLParagraphElement: "p",
  HTMLHeadingElement: "h1 h2 h3 h4 h5 h6", HTMLUListElement: "ul", HTMLOListElement: "ol", HTMLLIElement: "li", HTMLPreElement: "pre", HTMLBRElement: "br",
  HTMLHRElement: "hr", HTMLQuoteElement: "blockquote q", HTMLTitleElement: "title", HTMLPictureElement: "picture", HTMLDListElement: "dl", HTMLTimeElement: "time",
  HTMLTableCaptionElement: "caption", HTMLTableColElement: "col colgroup", HTMLDataListElement: "datalist", HTMLModElement: "del ins", HTMLMapElement: "map",
  HTMLElement: "section article aside nav header footer main address figure figcaption b i strong em small s cite dfn abbr code var samp kbd sub sup u mark bdi bdo wbr dt dd hgroup search noscript",
})) {
  const C = Class === "HTMLElement" ? HTMLElement : { [Class]: class extends HTMLElement {} }[Class];
  if (C !== HTMLElement) plain[Class] = C;
  define(C, ...names.split(" "));
}
reflect(plain.HTMLTimeElement, string, "dateTime");
Object.defineProperty(plain.HTMLTitleElement.prototype, "text", { get() { return this.textContent; }, set(v) { this.textContent = v; } });
reflect(plain.HTMLOListElement, number(1), "start");
reflect(plain.HTMLLIElement, number(0), "value");
Object.defineProperty(plain.HTMLDataListElement.prototype, "options", { get() { return HTMLCollection.from(this.querySelectorAll("option")); } });

// ---------- tables ----------

const directRows = (el) => HTMLCollection.from(el.children.filter((c) => c.localName === "tr"));
class HTMLTableSectionElement extends HTMLElement {
  get rows() { return directRows(this); }
  insertRow(i = -1) { const tr = create("tr"); this.insertBefore(tr, i < 0 ? null : this.rows[i] ?? null); return tr; }
  deleteRow(i) { this.rows.at(i)?.remove(); }
}
define(HTMLTableSectionElement, "tbody", "thead", "tfoot");
class HTMLTableElement extends HTMLElement {
  get tHead() { return this.children.find((c) => c.localName === "thead") ?? null; }
  get tFoot() { return this.children.find((c) => c.localName === "tfoot") ?? null; }
  get tBodies() { return HTMLCollection.from(this.children.filter((c) => c.localName === "tbody")); }
  get caption() { return this.children.find((c) => c.localName === "caption") ?? null; }
  get rows() { return HTMLCollection.from([...(this.tHead?.rows ?? []), ...this.children.flatMap((c) => (c.localName === "tr" ? [c] : c.localName === "tbody" ? [...c.rows] : [])), ...(this.tFoot?.rows ?? [])]); }
}
define(HTMLTableElement, "table");
class HTMLTableRowElement extends HTMLElement {
  get cells() { return HTMLCollection.from(this.children.filter((c) => /^t[dh]$/.test(c.localName))); }
  get rowIndex() { return this.closest("table")?.rows.indexOf(this) ?? -1; }
  get sectionRowIndex() { return this.parentNode?.rows?.indexOf(this) ?? -1; }
  insertCell(i = -1) { const td = create("td"); this.insertBefore(td, i < 0 ? null : this.cells[i] ?? null); return td; }
}
define(HTMLTableRowElement, "tr");
class HTMLTableCellElement extends HTMLElement { get cellIndex() { return this.parentNode?.cells?.indexOf(this) ?? -1; } }
define(HTMLTableCellElement, "td", "th");
reflect(HTMLTableCellElement, number(1), "colSpan rowSpan");

// ---------- links, media and other plain elements ----------

const urlParts = {};
["protocol", "username", "password", "host", "hostname", "port", "pathname", "search", "hash", "origin"].forEach((k) => {
  Object.defineProperty(urlParts, k, {
    get() { const u = this.href && URL.parse(this.href); return u ? u[k] : k === "protocol" ? ":" : ""; },
    set(v) { const u = URL.parse(this.href); if (u) { u[k] = v; this.href = u.href; } },
  });
});
class HTMLAnchorElement extends HTMLElement {
  get text() { return this.textContent; }
  set text(v) { this.textContent = v; }
  get relList() { return new DOMTokenList(this, "rel"); }
  toString() { return this.href; }
  _activates() { return this.hasAttribute("href"); }
  _activate(ev) {
    const target = this.getAttribute("target");
    if (/^javascript:/i.test(this.href)) return;
    host.navigate({ url: this.href, method: "GET", download: this.hasAttribute("download"), target: target ?? "", newTab: ev.ctrlKey || ev.metaKey || ev.shiftKey, noReferrer: /\bnoreferrer\b/i.test(this.rel) });
  }
}
define(HTMLAnchorElement, "a", "area");
reflect(HTMLAnchorElement, address, "href");
reflect(HTMLAnchorElement, string, "target rel download hreflang type referrerPolicy ping");
mixin(HTMLAnchorElement, urlParts);

class HTMLImageElement extends HTMLElement {
  get complete() { return true; }
  get naturalWidth() { return 0; }
  get naturalHeight() { return 0; }
  get currentSrc() { return this.src; }
  decode() { return Promise.resolve(); }
}
define(HTMLImageElement, "img");
reflect(HTMLImageElement, address, "src");
reflect(HTMLImageElement, string, "alt srcset sizes loading decoding crossOrigin fetchPriority referrerPolicy");
reflect(HTMLImageElement, number(0), "width height");

class HTMLScriptElement extends HTMLElement {
  get _isScript() { return !this._started; }
  get text() { return this.textContent; }
  set text(v) { this.textContent = v; }
  static supports(type) { return type === "classic" || type === "module"; }
}
define(HTMLScriptElement, "script");
reflect(HTMLScriptElement, address, "src");
reflect(HTMLScriptElement, string, "type charset integrity crossOrigin referrerPolicy");
reflect(HTMLScriptElement, boolean, "async defer noModule");

class HTMLLinkElement extends HTMLElement {
  get relList() { return new DOMTokenList(this, "rel"); }
  get sheet() { return null; }
  get _isSheet() { return this.hasAttribute("href") && this.relList.contains("stylesheet"); }
}
define(HTMLLinkElement, "link");
reflect(HTMLLinkElement, address, "href");
reflect(HTMLLinkElement, string, "rel type media as crossOrigin integrity sizes hreflang");
reflect(HTMLLinkElement, boolean, "disabled");
class HTMLStyleElement extends HTMLElement { get sheet() { return null; } get _isSheet() { return true; } }
define(HTMLStyleElement, "style");
reflect(HTMLStyleElement, string, "media type");
class HTMLMetaElement extends HTMLElement {}
define(HTMLMetaElement, "meta");
reflect(HTMLMetaElement, string, "name content httpEquiv:http-equiv media");
class HTMLBaseElement extends HTMLElement {}
define(HTMLBaseElement, "base");
reflect(HTMLBaseElement, address, "href");
reflect(HTMLBaseElement, string, "target");
class HTMLTemplateElement extends HTMLElement {
  get content() { return (this._content ??= new DocumentFragment()); }
  _clone() { const c = super._clone(); for (const n of this.content.childNodes) link(c.content, n.cloneNode(true), null); return c; }
}
define(HTMLTemplateElement, "template");
class HTMLSlotElement extends HTMLElement { assignedNodes() { return []; } assignedElements() { return []; } }
define(HTMLSlotElement, "slot");
class HTMLIFrameElement extends HTMLElement { get contentWindow() { return null; } get contentDocument() { return null; } }
define(HTMLIFrameElement, "iframe", "embed", "object");
reflect(HTMLIFrameElement, address, "src");
reflect(HTMLIFrameElement, string, "name allow srcdoc");
class HTMLCanvasElement extends HTMLElement {
  getContext() { return null; }
  toDataURL() { return "data:,"; }
  toBlob(fn) { setTimeout(() => fn(null), 0); }
}
define(HTMLCanvasElement, "canvas");
reflect(HTMLCanvasElement, number(300), "width");
reflect(HTMLCanvasElement, number(150), "height");
class HTMLMediaElement extends HTMLElement {
  get paused() { return !this._playing; }
  get ended() { return false; }
  get duration() { return NaN; }
  get readyState() { return 0; }
  get currentTime() { return this._time ?? 0; }
  set currentTime(v) { this._time = Number(v); }
  get volume() { return this._volume ?? 1; }
  set volume(v) { this._volume = Number(v); }
  load() {}
  canPlayType() { return ""; }
  play() { if (!this._playing) { this._playing = true; fire(this, "play"); } return Promise.resolve(); }
  pause() { if (this._playing) { this._playing = false; fire(this, "pause"); } }
}
reflect(HTMLMediaElement, address, "src");
reflect(HTMLMediaElement, boolean, "autoplay loop controls muted");
class HTMLVideoElement extends HTMLMediaElement {}
define(HTMLVideoElement, "video");
class HTMLAudioElement extends HTMLMediaElement {}
define(HTMLAudioElement, "audio");
class HTMLSourceElement extends HTMLElement {}
define(HTMLSourceElement, "source", "track");
class HTMLMeterElement extends HTMLElement {}
define(HTMLMeterElement, "meter", "progress");
for (const [k, d] of [["value", 0], ["max", 1], ["min", 0]]) Object.defineProperty(HTMLMeterElement.prototype, k, { get() { return parseFloat(this.getAttribute(k)) || d; }, set(v) { this.setAttribute(k, v); } });

// ---------- details, dialogs, labels ----------

class HTMLDetailsElement extends HTMLElement {
  _attrChanged(name, old, value) {
    if (name !== "open" || (old === null) === (value === null)) return;
    const group = this.getAttribute("name");
    if (value !== null && group) for (const d of select(this.getRootNode(), "details[open]", false)) if (d !== this && d.getAttribute("name") === group) d.open = false;
    setTimeout(() => fire(this, "toggle", { oldState: value === null ? "open" : "closed", newState: value === null ? "closed" : "open" }, ToggleEvent), 0);
  }
}
define(HTMLDetailsElement, "details");
reflect(HTMLDetailsElement, boolean, "open");
reflect(HTMLDetailsElement, string, "name");
class HTMLSummaryElement extends HTMLElement {
  _activates() { return this.parentNode?.localName === "details" && this.parentNode.children.find((c) => c.localName === "summary") === this; }
  _activate() { this.parentNode.open = !this.parentNode.open; }
}
define(HTMLSummaryElement, "summary");

const modals = [];
class HTMLDialogElement extends HTMLElement {
  get returnValue() { return this._returned ?? ""; }
  set returnValue(v) { this._returned = String(v); }
  show() { this._show(false); }
  showModal() {
    if (!this.isConnected) throw new DOMException("Failed to execute 'showModal' on 'HTMLDialogElement': The element is not in a Document.", "InvalidStateError");
    if (this.open && !this._modal) throw new DOMException("Failed to execute 'showModal' on 'HTMLDialogElement': The element already has an 'open' attribute, and therefore cannot be opened modally.", "InvalidStateError");
    this._show(true);
  }
  _show(modal) {
    if (this.open) return;
    this._toggled("closed", "open");
    this.setAttribute("open", "");
    if (modal) { this._modal = true; modals.push(this); }
    this._opener = document._active;
    const first = this.querySelector("[autofocus]") ?? select(this, "*", false).find((e) => focusable(e));
    moveFocus(first ?? this);
  }
  close(value) {
    if (!this.open) return;
    if (value !== undefined) this.returnValue = value;
    this._toggled("open", "closed");
    this.removeAttribute("open");
    this._unmodal();
    if (this._opener?.isConnected) moveFocus(this._opener);
    setTimeout(() => fire(this, "close"), 0);
  }
  _toggled(oldState, newState) {
    fire(this, "beforetoggle", { oldState, newState, cancelable: newState === "open" }, ToggleEvent);
    setTimeout(() => fire(this, "toggle", { oldState, newState }, ToggleEvent), 1);
  }
  _unmodal() { this._modal = false; const i = modals.indexOf(this); if (i >= 0) modals.splice(i, 1); }
  requestClose(value) { if (this.open && fire(this, "cancel", { cancelable: true })) this.close(value); }
}
define(HTMLDialogElement, "dialog");
reflect(HTMLDialogElement, boolean, "open");

const labelable = (el) => /^(button|input|meter|output|progress|select|textarea)$/.test(el.localName) && el.type !== "hidden";
const interactive = (el) => /^(a|button|input|select|textarea|summary|label|iframe)$/.test(el.localName) && !(el.localName === "a" && !el.hasAttribute("href"));
class HTMLLabelElement extends HTMLElement {
  get control() {
    const id = this.getAttribute("for");
    if (id !== null) { const el = byId(this.getRootNode(), id); return el && labelable(el) ? el : null; }
    return select(this, "button,input,meter,output,progress,select,textarea", false).find(labelable) ?? null;
  }
  get form() { return this.control?.form ?? null; }
  _activates() { return true; }
  _activate(ev) {
    const c = this.control;
    if (!c || c.contains(ev.target)) return;
    for (let n = ev.target; n !== this; n = n.parentNode) if (n.nodeType === 1 && interactive(n)) return;
    if (focusable(c)) moveFocus(c);
    c.click?.();
  }
}
define(HTMLLabelElement, "label");
reflect(HTMLLabelElement, string, "htmlFor:for");

// ---------- focus ----------

const nativelyFocusable = (el) => {
  switch (el.localName) {
    case "a": case "area": return el.hasAttribute("href");
    case "input": return el.type !== "hidden";
    case "button": case "select": case "textarea": case "iframe": return true;
    case "summary": return !!el._activates?.();
  }
  return el.isContentEditable === true && el.hasAttribute("contenteditable");
};
const focusable = (el) => (nativelyFocusable(el) || !Number.isNaN(parseInt(el.getAttribute("tabindex"), 10))) && !isDisabled(el) && isVisible(el) && !el.closest("[inert]");

function moveFocus(el) {
  const old = document._active;
  if (old === el) return;
  if (old) {
    old._commit?.();
    document._active = null;
    fire(old, "blur", { relatedTarget: el, composed: true }, FocusEvent);
    fire(old, "focusout", { relatedTarget: el, bubbles: true, composed: true }, FocusEvent);
    if (document._active) return;
  }
  if (!el?.isConnected) return;
  document._active = el;
  el._focusValue = el.value;
  fire(el, "focus", { relatedTarget: old, composed: true }, FocusEvent);
  if (document._active === el) fire(el, "focusin", { relatedTarget: old, bubbles: true, composed: true }, FocusEvent);
}

// ---------- form fields ----------

function isDisabled(el) {
  if (el.localName === "option" || el.localName === "optgroup") return el.hasAttribute("disabled") || (el.parentNode?.localName === "optgroup" && el.parentNode.hasAttribute("disabled"));
  if (!/^(button|input|select|textarea|fieldset)$/.test(el.localName)) return false;
  if (el.hasAttribute("disabled")) return true;
  for (let f = el.parentNode, from = el; f; from = f, f = f.parentNode) {
    if (f.localName === "fieldset" && f.hasAttribute("disabled") && !(from.localName === "legend" && f.children.find((c) => c.localName === "legend") === from)) return true;
  }
  return false;
}

class ValidityState {
  constructor(flags) { this.valid = !Object.keys(flags).length; for (const k of ["valueMissing", "typeMismatch", "patternMismatch", "tooLong", "tooShort", "rangeUnderflow", "rangeOverflow", "stepMismatch", "badInput", "customError"]) this[k] = !!flags[k]; }
}

// labelsIn gives the labels of each field in root.
const labelsIn = (root) => {
  const all = new Map();
  for (const l of select(root, "label", false)) {
    const c = l.control;
    if (all.has(c)) all.get(c).push(l); else if (c) all.set(c, [l]);
  }
  return all;
};

const field = {
  get form() {
    const id = this.getAttribute("form");
    if (id !== null) { const f = byId(this.getRootNode(), id); return f?.localName === "form" ? f : null; }
    return this.closest("form");
  },
  get labels() { return lookup(() => NodeList.from(once("labels", this.getRootNode(), labelsIn).get(this) ?? [])); },
  get willValidate() { return !isDisabled(this) && !this.readOnly && !/^(hidden|button|reset|submit|image)$/.test(this.type) && !this.closest("datalist"); },
  get validity() { return new ValidityState(this.willValidate ? problems(this) : {}); },
  get validationMessage() { return this.willValidate ? Object.values(problems(this))[0] ?? "" : ""; },
  setCustomValidity(m) { this._customError = String(m); },
  checkValidity() { return checkFields([this]); },
  reportValidity() { return checkFields([this], true); },
};

function invalidControls(el) {
  const list = el.localName === "form" || el.localName === "fieldset" ? el.elements : [el];
  return lookup(() => list.filter((e) => e.willValidate && !e.validity.valid));
}
function checkFields(list, focus) {
  const bad = lookup(() => list.filter((e) => e.willValidate && !e.validity.valid));
  for (const e of bad) fire(e, "invalid", { cancelable: true });
  if (focus) bad[0]?.focus();
  return !bad.length;
}

// problems follows a browser's checks and Chrome's messages.
function problems(el) {
  const out = {}, type = el.type, value = el.value;
  if (el._customError) out.customError = el._customError;
  if (el.localName === "button" || type === "fieldset" || type === "output") return out;
  if (el.required) {
    if (type === "checkbox" && !el.checked) out.valueMissing = "Please check this box if you want to proceed.";
    else if (type === "radio" && !radioGroup(el).some((r) => r.checked)) out.valueMissing = "Please select one of these options.";
    else if (type === "file" && !el.files.length) out.valueMissing = "Please select a file.";
    else if (el.localName === "select" && !value) out.valueMissing = "Please select an item in the list.";
    else if (!/^(checkbox|radio|file)$/.test(type) && el.localName !== "select" && !value) out.valueMissing = "Please fill out this field.";
  }
  if (el.localName === "input" && value) {
    const emails = type === "email" ? (el.multiple ? value.split(",") : [value]) : [];
    for (const e of emails) if (!/^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/.test(e.trim())) out.typeMismatch = "Please enter an email address.";
    if (type === "url" && !/^[a-z][a-z0-9+.-]*:/i.test(value)) out.typeMismatch = "Please enter a URL.";
    const pattern = el.getAttribute("pattern");
    if (pattern && /^(text|search|url|tel|email|password)$/.test(type)) {
      try { if (!new RegExp(`^(?:${pattern})$`, "u").test(value)) out.patternMismatch = "Please match the requested format."; } catch { /* Browsers ignore a bad pattern. */ }
    }
    if (/^(number|range|date|month|week|time|datetime-local)$/.test(type)) {
      const n = /^(number|range)$/.test(type), read = (s) => (n ? parseFloat(s) : s), v = read(value);
      const min = el.getAttribute("min"), max = el.getAttribute("max"), step = el.getAttribute("step");
      if (min && v < read(min)) out.rangeUnderflow = `Value must be ${n ? "greater than or equal to " : ""}${min}${n ? "" : " or later"}.`;
      if (max && v > read(max)) out.rangeOverflow = `Value must be ${n ? "less than or equal to " : ""}${max}${n ? "" : " or earlier"}.`;
      if (n && lower(step ?? "") !== "any") {
        const s = parseFloat(step) > 0 ? parseFloat(step) : 1, k = (v - (parseFloat(min) || 0)) / s;
        if (Math.abs(k - Math.round(k)) > 1e-7) out.stepMismatch = "Please enter a valid value.";
      }
    }
  }
  if (el._edited && value && /^(text|search|url|tel|email|password|textarea)$/.test(type)) {
    const min = parseInt(el.getAttribute("minlength"), 10), max = parseInt(el.getAttribute("maxlength"), 10);
    if (value.length < min) out.tooShort = `Please lengthen this text to ${min} characters or more (you are currently using ${value.length} character${value.length === 1 ? "" : "s"}).`;
    if (value.length > max) out.tooLong = `Please shorten this text to ${max} characters or less (you are currently using ${value.length} characters).`;
  }
  return out;
}

const textField = {
  get selectionStart() { return this._start ?? this.value.length; },
  set selectionStart(v) { this._start = v; },
  get selectionEnd() { return this._end ?? this.value.length; },
  set selectionEnd(v) { this._end = v; },
  get textLength() { return this.value.length; },
  setSelectionRange(a, b) { this._start = a; this._end = b; },
  setRangeText(s, a = this.selectionStart, b = this.selectionEnd) { this.value = this.value.slice(0, a) + s + this.value.slice(b); },
  select() { this._start = 0; this._end = this.value.length; },
  // A changed field sends "change" when the person leaves it.
  _commit() { if (this._typed && this.value !== this._focusValue) { this._typed = false; fire(this, "change", { bubbles: true }); } },
};

const radioGroup = (el) => {
  const name = el.name;
  if (!name) return [el];
  return lookup(() => once("radios", el.getRootNode(), radiosIn).get(el.form)?.get(name) ?? []);
};
// radiosIn gives the radio buttons in root by their form and their name.
const radiosIn = (root) => {
  const all = new Map();
  for (const r of select(root, "input", false)) {
    if (r.type !== "radio") continue;
    const { form, name } = r;
    if (!all.has(form)) all.set(form, new Map());
    const names = all.get(form);
    if (names.has(name)) names.get(name).push(r); else names.set(name, [r]);
  }
  return all;
};
const inputTypes = new Set("hidden text search tel url email password date month week time datetime-local number range color checkbox radio file submit image reset button".split(" "));
const clean = {
  number: (v) => (/^-?(\d+(\.\d+)?|\.\d+)([eE][-+]?\d+)?$/.test(v) ? v : ""),
  date: (v) => (/^\d{4,}-\d\d-\d\d$/.test(v) && new Date(Date.UTC(...v.split("-").map((n, i) => n - (i === 1)))).toISOString().startsWith(v) ? v : ""),
  month: (v) => (/^\d{4,}-(0[1-9]|1[0-2])$/.test(v) ? v : ""),
  week: (v) => (/^\d{4,}-W\d\d$/.test(v) ? v : ""),
  time: (v) => (/^([01]\d|2[0-3]):[0-5]\d(:[0-5]\d(\.\d{1,3})?)?$/.test(v) ? v : ""),
  "datetime-local": (v) => (/^\d{4,}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d(\.\d{1,3})?)?$/.test(v) ? v.replace(" ", "T") : ""),
  color: (v) => (/^#[0-9a-f]{6}$/i.test(v) ? lower(v) : "#000000"),
  email: (v) => v.replace(/[\r\n]/g, "").trim(),
  url: (v) => v.replace(/[\r\n]/g, "").trim(),
  range(v, el) {
    const min = parseFloat(el.getAttribute("min") ?? 0) || 0, max = parseFloat(el.getAttribute("max") ?? 100);
    const n = v === "" || Number.isNaN(Number(v)) ? min + (max - min) / 2 : Number(v);
    return String(Math.min(Math.max(n, min), Math.max(min, max)));
  },
};

class HTMLInputElement extends HTMLElement {
  get type() { const t = lower(this.getAttribute("type") ?? "text"); return inputTypes.has(t) ? t : "text"; }
  set type(v) { this.setAttribute("type", v); }
  get value() {
    const t = this.type;
    if (t === "file") return this._files?.length ? "C:\\fakepath\\" + this._files[0].name : "";
    if (t === "checkbox" || t === "radio") return this.getAttribute("value") ?? "on";
    if (/^(hidden|submit|image|reset|button)$/.test(t)) return this.getAttribute("value") ?? "";
    const v = this._value ?? this.getAttribute("value") ?? "";
    return clean[t] ? clean[t](v, this) : v.replace(/[\r\n]/g, "");
  }
  set value(v) {
    v = v == null ? "" : String(v);
    const t = this.type;
    if (t === "file") { if (v) throw new DOMException("This input element accepts a filename, which may only be programmatically set to the empty string.", "InvalidStateError"); this._files = []; }
    else if (/^(checkbox|radio|hidden|submit|image|reset|button)$/.test(t)) this.setAttribute("value", v);
    else { this._value = v; this._start = this._end = undefined; this._edited = false; }
  }
  get valueAsNumber() { return this.value === "" ? NaN : /^(number|range)$/.test(this.type) ? Number(this.value) : Date.parse(this.value); }
  set valueAsNumber(v) { this.value = Number.isNaN(v) ? "" : String(v); }
  get valueAsDate() { const n = Date.parse(this.value); return Number.isNaN(n) ? null : new Date(n); }
  set valueAsDate(d) { this.value = d ? d.toISOString().slice(0, 10) : ""; }
  get checked() { return this._checked ?? this.hasAttribute("checked"); }
  set checked(v) {
    this._checked = !!v;
    if (v && this.type === "radio") for (const r of radioGroup(this)) if (r !== this) r._checked = false;
  }
  get files() { return this.type === "file" ? new FileList(this._files ?? []) : null; }
  set files(list) { this._files = [...list]; }
  get list() { const id = this.getAttribute("list"); return id ? byId(this.getRootNode(), id) : null; }
  stepUp(n = 1) { this.value = String((Number(this.value) || 0) + n * (parseFloat(this.getAttribute("step")) || 1)); }
  stepDown(n = 1) { this.stepUp(-n); }
  showPicker() {}
  _copyState(c) { c._value = this._value; c._checked = this._checked; }
  _attrChanged(name, old, value) { if (name === "checked" && value !== null && this._checked === undefined && this.type === "radio") for (const r of radioGroup(this)) if (r !== this && r.checked) r._checked = false; }
  _reset() { this._value = this._checked = this._files = undefined; this._edited = this._typed = false; }
  _activates() { return /^(checkbox|radio|submit|image|reset)$/.test(this.type) || !!buttonAction(this); }
  _before() {
    const { type } = this;
    if (type === "checkbox") {
      const was = this.checked, mixed = this.indeterminate;
      this.checked = !was;
      this.indeterminate = false;
      return () => { this.checked = was; this.indeterminate = mixed; };
    }
    if (type === "radio") {
      if (this.checked) { this._same = true; return () => { this._same = false; }; }
      const old = radioGroup(this).find((r) => r.checked);
      this.checked = true;
      return () => { this.checked = false; if (old) old.checked = true; };
    }
    return null;
  }
  _activate() {
    if (this.type === "checkbox" || this.type === "radio") {
      if (this._same) { this._same = false; return; }
      if (!this.isConnected) return;
      fire(this, "input", { bubbles: true, composed: true });
      fire(this, "change", { bubbles: true });
    } else if (!isDisabled(this)) pressButton(this);
  }
}
define(HTMLInputElement, "input");
mixin(HTMLInputElement, field, textField);
reflect(HTMLInputElement, string, "name placeholder defaultValue:value min max step pattern autocomplete accept formMethod formEnctype formTarget alt");
reflect(HTMLInputElement, address, "formAction src");
reflect(HTMLInputElement, boolean, "disabled required readOnly multiple defaultChecked:checked formNoValidate");
reflect(HTMLInputElement, number(-1), "maxLength minLength");
reflect(HTMLInputElement, number(20), "size");
Object.defineProperty(HTMLInputElement.prototype, "indeterminate", { get() { return !!this._mixed; }, set(v) { this._mixed = !!v; } });

class HTMLTextAreaElement extends HTMLElement {
  get type() { return "textarea"; }
  get value() { return (this._value ?? this.textContent).replace(/\r\n?/g, "\n"); }
  set value(v) { this._value = v == null ? "" : String(v); this._start = this._end = undefined; this._edited = false; }
  get defaultValue() { return this.textContent; }
  set defaultValue(v) { this.textContent = v; }
  _copyState(c) { c._value = this._value; }
  _reset() { this._value = undefined; this._edited = this._typed = false; }
}
define(HTMLTextAreaElement, "textarea");
mixin(HTMLTextAreaElement, field, textField);
reflect(HTMLTextAreaElement, string, "name placeholder autocomplete wrap");
reflect(HTMLTextAreaElement, boolean, "disabled required readOnly");
reflect(HTMLTextAreaElement, number(-1), "maxLength minLength");
reflect(HTMLTextAreaElement, number(2), "rows");
reflect(HTMLTextAreaElement, number(20), "cols");

class HTMLOptionElement extends HTMLElement {
  get text() { return squash(this.textContent); }
  set text(v) { this.textContent = v; }
  get value() { return this.getAttribute("value") ?? this.text; }
  set value(v) { this.setAttribute("value", v); }
  get label() { return this.getAttribute("label") || this.text; }
  get index() { return Math.max(0, this.closest("select")?.options.indexOf(this) ?? 0); }
  get form() { return this.closest("select")?.form ?? null; }
  get selected() { const s = this.closest("select"); return s && !s.multiple ? s._chosen() === this : this._selected ?? this.hasAttribute("selected"); }
  set selected(v) {
    const s = this.closest("select");
    if (v && s && !s.multiple) s._pick(this);
    this._selected = !!v;
  }
  _copyState(c) { c._selected = this._selected; }
}
define(HTMLOptionElement, "option");
reflect(HTMLOptionElement, boolean, "disabled defaultSelected:selected");
class HTMLOptGroupElement extends HTMLElement {}
define(HTMLOptGroupElement, "optgroup");
reflect(HTMLOptGroupElement, boolean, "disabled");
reflect(HTMLOptGroupElement, string, "label");

class HTMLSelectElement extends HTMLElement {
  get type() { return this.multiple ? "select-multiple" : "select-one"; }
  get options() { return HTMLCollection.from(this.querySelectorAll("option")); }
  get length() { return this.options.length; }
  _chosen() {
    const all = this.options;
    // Set to a value that no option has, until the options change.
    if (this._none?.length === all.length && all.every((o, i) => o === this._none[i])) return null;
    return all.findLast((o) => o._selected ?? o.hasAttribute("selected")) ?? (this.size > 1 ? null : all.find((o) => !isDisabled(o)) ?? null);
  }
  get selectedOptions() {
    if (!this.multiple) { const o = this._chosen(); return HTMLCollection.from(o ? [o] : []); }
    return HTMLCollection.from(this.options.filter((o) => o.selected));
  }
  get selectedIndex() { return this.options.indexOf(this.selectedOptions[0]); }
  set selectedIndex(i) { this._pick(this.options[i]); }
  get value() { return this.selectedOptions[0]?.value ?? ""; }
  set value(v) { this._pick(this.options.find((o) => o.value === String(v))); }
  _pick(option) { this._none = option ? null : this.options; for (const o of this.options) o._selected = o === option; }
  item(i) { return this.options[i] ?? null; }
  add(option, before) { this.insertBefore(option, typeof before === "number" ? this.options[before] ?? null : before ?? null); }
  remove(i) { if (i === undefined) super.remove(); else this.options[i]?.remove(); }
  _reset() { this._none = null; for (const o of this.options) o._selected = undefined; }
  showPicker() {}
}
define(HTMLSelectElement, "select");
mixin(HTMLSelectElement, field);
reflect(HTMLSelectElement, string, "name autocomplete");
reflect(HTMLSelectElement, boolean, "disabled required multiple");
reflect(HTMLSelectElement, number(0), "size");

class HTMLButtonElement extends HTMLElement {
  get type() { const t = lower(this.getAttribute("type") ?? "submit"); return /^(button|reset)$/.test(t) ? t : "submit"; }
  set type(v) { this.setAttribute("type", v); }
  _activates() { return true; }
  _activate() { if (!isDisabled(this)) pressButton(this); }
}
define(HTMLButtonElement, "button");
mixin(HTMLButtonElement, field);
reflect(HTMLButtonElement, string, "name value formMethod formEnctype formTarget command");
reflect(HTMLButtonElement, address, "formAction");
reflect(HTMLButtonElement, boolean, "disabled formNoValidate");
Object.defineProperty(HTMLButtonElement.prototype, "commandForElement", { get() { const id = this.getAttribute("commandfor"); return id ? byId(this.getRootNode(), id) : null; } });

const CommandEvent = eventClass("CommandEvent", Event, { source: null, command: "" });
const buttonAction = (b) => {
  const root = b.getRootNode(), target = b.getAttribute("commandfor"), pop = b.getAttribute("popovertarget");
  const el = target !== null ? byId(root, target) : pop !== null ? byId(root, pop) : null;
  return el ? { el, command: target !== null ? b.getAttribute("command") ?? "" : { show: "show-popover", hide: "hide-popover" }[b.getAttribute("popovertargetaction")] ?? "toggle-popover", native: target === null } : null;
};

function pressButton(b) {
  const form = b.form, action = buttonAction(b);
  if (form && /^(submit|image)$/.test(b.type)) return submitForm(form, b);
  if (form && b.type === "reset") return form.reset();
  if (!action) return;
  const { el, command } = action;
  if (!action.native && !fire(el, "command", { source: b, command, cancelable: true }, CommandEvent)) return;
  if (command === "show-modal") { if (!el.open) el.showModal(); }
  else if (command === "close") el.close?.(b.getAttribute("value") ?? undefined);
  else if (command === "request-close") el.requestClose?.(b.getAttribute("value") ?? undefined);
  else if (command === "show-popover") el.showPopover();
  else if (command === "hide-popover") el.hidePopover();
  else if (command === "toggle-popover") el.togglePopover();
}

class HTMLFieldSetElement extends HTMLElement {
  get type() { return "fieldset"; }
  get elements() { return HTMLCollection.from(select(this, "button,fieldset,input,output,select,textarea", false)); }
}
define(HTMLFieldSetElement, "fieldset");
mixin(HTMLFieldSetElement, field);
reflect(HTMLFieldSetElement, boolean, "disabled");
reflect(HTMLFieldSetElement, string, "name");
class HTMLLegendElement extends HTMLElement { get form() { return this.closest("form"); } }
define(HTMLLegendElement, "legend");
class HTMLOutputElement extends HTMLElement {
  get type() { return "output"; }
  get value() { return this.textContent; }
  set value(v) { this.textContent = v; }
}
define(HTMLOutputElement, "output");
mixin(HTMLOutputElement, field);
reflect(HTMLOutputElement, string, "name");

class HTMLFormElement extends HTMLElement {
  constructor() {
    super();
    // form.title is the field named "title" when there is one.
    return new Proxy(this, {
      get(t, k, self) {
        const v = Reflect.get(t, k, self);
        if (typeof k === "string" && !/^(_|on)/.test(k) && (v === undefined || hiding.has(k))) return self.elements.namedItem(k) ?? v;
        return v;
      },
    });
  }
  get elements() {
    const out = new HTMLFormControlsCollection();
    lookup(() => { for (const el of select(this.getRootNode(), "button,fieldset,input,object,output,select,textarea", false)) if (el.form === this && el.type !== "image") out.push(el); });
    return named(out);
  }
  get length() { return this.elements.length; }
  get action() { return parseURL(this.getAttribute("action") || location.href, document.baseURI)?.[0] ?? ""; }
  set action(v) { this.setAttribute("action", v); }
  get method() { const m = lower(this.getAttribute("method") ?? ""); return m === "post" || m === "dialog" ? m : "get"; }
  set method(v) { this.setAttribute("method", v); }
  get enctype() { const e = lower(this.getAttribute("enctype") ?? ""); return e === "multipart/form-data" || e === "text/plain" ? e : "application/x-www-form-urlencoded"; }
  set enctype(v) { this.setAttribute("enctype", v); }
  submit() { sendForm(this, null); }
  requestSubmit(submitter) {
    if (submitter && submitter.form !== this) throw new DOMException("The specified element is not owned by this form element.", "NotFoundError");
    submitForm(this, submitter ?? null);
  }
  reset() { if (fire(this, "reset", { bubbles: true, cancelable: true })) for (const e of this.elements) e._reset?.(); }
  checkValidity() { return checkFields(this.elements); }
  reportValidity() { return checkFields(this.elements, true); }
  [Symbol.iterator]() { return this.elements[Symbol.iterator](); }
}
define(HTMLFormElement, "form");
reflect(HTMLFormElement, string, "name target autocomplete acceptCharset:accept-charset encoding:enctype rel");
reflect(HTMLFormElement, boolean, "noValidate");
// Members of a form that a field of the same name hides. In a browser it hides
// every member, even submit(), which is a common bug in apps.
const hiding = new Set(["title", "name", "id", "lang", "dir", "role", "slot", "part"]);

class RadioNodeList extends NodeList {
  get value() { return this.find((r) => r.checked)?.value ?? ""; }
  set value(v) { const r = this.find((x) => x.value === v); if (r) r.checked = true; }
}
class HTMLFormControlsCollection extends HTMLCollection {
  namedItem(name) {
    const all = this.filter((e) => e.getAttribute("id") === name || e.getAttribute("name") === name);
    return all.length > 1 ? RadioNodeList.from(all) : all[0] ?? null;
  }
}
const named = (list) => new Proxy(list, { get: (t, k) => (typeof k === "string" && !(k in t) ? t.namedItem(k) ?? undefined : Reflect.get(t, k, t)) });

// While a person clicks or types, a form that the browser does not send is
// reported. Scripts may send forms to try them.
let person = false;

function submitForm(form, submitter) {
  if (!form.isConnected) return;
  if (!form.noValidate && !submitter?.hasAttribute("formnovalidate") && !host.skipChecks()) {
    const bad = invalidControls(form)[0];
    if (!checkFields(form.elements, true)) {
      if (person) host.blocked(fieldName(bad), bad.validationMessage);
      return;
    }
  }
  if (fire(form, "submit", { bubbles: true, cancelable: true, submitter }, SubmitEvent)) sendForm(form, submitter);
}

function sendForm(form, submitter) {
  if (!form.isConnected) return;
  const at = (k) => submitter?.getAttribute("form" + k) ?? form.getAttribute(k);
  const method = lower(at("method") ?? "get");
  if (method === "dialog") {
    const d = form.closest("dialog");
    d?.close(submitter?.getAttribute("value") ?? undefined);
    return;
  }
  const url = new URL(at("action") || location.href, document.baseURI);
  const data = new FormData(form, submitter);
  const target = at("target") ?? "";
  if (method !== "post") {
    url.search = new URLSearchParams([...data].map(([k, v]) => [k, typeof v === "string" ? v.replace(/\r?\n|\r/g, "\r\n") : v.name])).toString();
    host.navigate({ url: url.href, method: "GET", target, form: true });
    return;
  }
  const [body, type] = encodeForm(data, lower(at("enctype") ?? ""));
  host.navigate({ url: url.href, method: "POST", body, type, target, form: true });
}
