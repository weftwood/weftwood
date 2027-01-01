// CSS selectors, and which elements a person can see.

const compiled = new Map();

function compile(source) {
  source = String(source);
  let out = compiled.get(source);
  if (!out) {
    out = new SelectorParser(source).list(false);
    // By what an element must have for a selector to be worth trying.
    out.plan = { tags: new Map(), attrs: new Map(), rest: [] };
    for (const steps of out) {
      const { tag, attr } = steps[0];
      const [map, key] = tag ? [out.plan.tags, tag] : attr ? [out.plan.attrs, attr] : [];
      if (!map) out.plan.rest.push(steps);
      else if (map.has(key)) map.get(key).push(steps);
      else map.set(key, [steps]);
    }
    compiled.set(source, out);
  }
  return out;
}

const matchAny = (el, list, scope) => {
  for (let i = 0; i < list.length; i++) if (matchStep(el, list[i], 0, scope, null)) return true;
  return false;
};

function matchList(el, { plan }, scope) {
  if (plan.tags.size) {
    const list = plan.tags.get(el.localName);
    if (list && matchAny(el, list, scope)) return true;
  }
  if (plan.attrs.size && el._attrs.size) for (const [name, list] of plan.attrs) if (el._attrs.has(name) && matchAny(el, list, scope)) return true;
  return plan.rest.length > 0 && matchAny(el, plan.rest, scope);
}

const nth = (el, last, same) => {
  let i = 1;
  for (let n = last ? el.nextElementSibling : el.previousElementSibling; n; n = last ? n.nextElementSibling : n.previousElementSibling) if (!same || same(n)) i++;
  return i;
};
const sameType = (el) => (n) => n.localName === el.localName;
const formControl = (el) => /^(button|input|select|textarea|optgroup|option|fieldset)$/.test(el.localName);
const editable = (el) => (el.localName === "textarea" || (el.localName === "input" && !/^(checkbox|radio|range|color|file|hidden|submit|image|reset|button)$/.test(el.type))) && !el.readOnly && !el.disabled;
const pseudo = {
  root: (el) => el.parentNode?.nodeType === 9,
  scope: (el, scope) => (scope.nodeType === 1 ? el === scope : el.parentNode?.nodeType === 9),
  empty: (el) => { for (let n = el.firstChild; n; n = n.nextSibling) if (n.nodeType !== 8 && !(n.nodeType === 3 && !n.data)) return false; return true; },
  "first-child": (el) => !el.previousElementSibling,
  "last-child": (el) => !el.nextElementSibling,
  "only-child": (el) => !el.previousElementSibling && !el.nextElementSibling,
  "first-of-type": (el) => nth(el, false, sameType(el)) === 1,
  "last-of-type": (el) => nth(el, true, sameType(el)) === 1,
  "only-of-type": (el) => nth(el, false, sameType(el)) === 1 && nth(el, true, sameType(el)) === 1,
  checked: (el) => (el.localName === "option" ? el.selected : el.localName === "input" && !!el.checked && /^(checkbox|radio)$/.test(el.type)),
  indeterminate: (el) => !!el.indeterminate,
  disabled: (el) => formControl(el) && isDisabled(el),
  enabled: (el) => formControl(el) && !isDisabled(el),
  required: (el) => /^(input|select|textarea)$/.test(el.localName) && el.required,
  optional: (el) => /^(input|select|textarea)$/.test(el.localName) && !el.required,
  "read-write": (el) => editable(el) || el.isContentEditable === true,
  "read-only": (el) => !(editable(el) || el.isContentEditable === true),
  "placeholder-shown": (el) => !!el.placeholder && el.value === "",
  valid: (el) => !!el.checkValidity && !invalidControls(el).length,
  invalid: (el) => !!el.checkValidity && invalidControls(el).length > 0,
  focus: (el) => document._active === el,
  "focus-visible": (el) => document._active === el,
  "focus-within": (el) => !!document._active && el.contains(document._active),
  open: (el) => (el.localName === "details" || el.localName === "dialog") && el.hasAttribute("open"),
  modal: (el) => !!el._modal,
  "popover-open": (el) => !!el._popped,
  link: (el) => /^(a|area)$/.test(el.localName) && el.hasAttribute("href"),
  "any-link": (el) => /^(a|area)$/.test(el.localName) && el.hasAttribute("href"),
  defined: (el) => !el.localName.includes("-") || !!el._custom,
  target: (el) => location.hash.length > 1 && el.id === decodeURIComponent(location.hash.slice(1)),
};
for (const never of ["visited", "hover", "active", "fullscreen", "autofill", "host", "user-invalid", "user-valid"]) pseudo[never] = () => false;

class SelectorParser {
  constructor(source) { this.s = source; this.i = 0; }
  fail() { throw new DOMException(`'${this.s}' is not a valid selector.`, "SyntaxError"); }
  space() { const at = this.i; while (/\s/.test(this.s[this.i] ?? "")) this.i++; return this.i > at; }
  ident() {
    let out = "";
    for (;;) {
      const c = this.s[this.i];
      if (c === "\\") {
        const hex = /^\\([0-9a-fA-F]{1,6})\s?/.exec(this.s.slice(this.i, this.i + 8));
        if (hex) { out += String.fromCodePoint(parseInt(hex[1], 16)); this.i += hex[0].length; }
        else { out += this.s[this.i + 1] ?? this.fail(); this.i += 2; }
      } else if (c !== undefined && /[-\w\u0080-\uffff]/.test(c)) { out += c; this.i++; }
      else break;
    }
    return out || this.fail();
  }
  // list reads comma-separated selectors. Each is [compound, relation to the
  // one before it, compound, ...] reversed, so matching starts at the element.
  list(nested, relative) {
    const out = [];
    do {
      const steps = [];
      this.space();
      let rel = relative ? " " : null;
      if (relative && /[>+~]/.test(this.s[this.i])) { rel = this.s[this.i++]; this.space(); }
      for (;;) {
        steps.unshift(this.compound(rel));
        const gap = this.space(), c = this.s[this.i];
        if (c === undefined || c === "," || c === ")") break;
        if (/[>+~]/.test(c)) { rel = c; this.i++; this.space(); } else if (gap) rel = " "; else this.fail();
      }
      out.push(steps);
    } while (this.s[this.i] === "," && ++this.i);
    if (nested ? this.s[this.i++] !== ")" : this.i < this.s.length) this.fail();
    return out;
  }
  compound(rel) {
    const tests = [], from = this.i;
    let cls = null, tag = null, attr = null;
    for (;;) {
      const c = this.s[this.i];
      if (c === "*") this.i++;
      else if (c === "#") { this.i++; const id = this.ident(); attr ??= "id"; tests.push((el) => el._attrs.get("id") === id); }
      else if (c === ".") { this.i++; const name = (cls = this.ident()); attr ??= "class"; tests.push((el) => hasClass(el, name)); }
      else if (c === "[") { const [name, test] = this.attribute(); attr ??= name; tests.push(test); }
      else if (c === ":") tests.push(this.pseudo());
      else if (this.i === from && c !== undefined && /[-\w\\\u0080-\uffff]/.test(c)) { const name = this.ident(), l = (tag = lower(name)); tests.push((el) => el.localName === l || el.localName === name); }
      else break;
    }
    if (this.i === from) this.fail();
    return { rel, tests, cls, tag, attr };
  }
  attribute() {
    this.i++;
    this.space();
    const name = lower(this.ident());
    this.space();
    const op = /^[~|^$*]?=/.exec(this.s.slice(this.i))?.[0];
    if (!op) {
      if (this.s[this.i++] !== "]") this.fail();
      return [name, (el) => el._attrs.has(name)];
    }
    this.i += op.length;
    this.space();
    let want = "";
    const quote = this.s[this.i];
    if (quote === '"' || quote === "'") {
      this.i++;
      while (this.s[this.i] !== quote) {
        if (this.s[this.i] === undefined) this.fail();
        if (this.s[this.i] === "\\") this.i++;
        want += this.s[this.i++];
      }
      this.i++;
    } else want = this.ident();
    this.space();
    const flag = /^[iIsS]/.exec(this.s.slice(this.i));
    if (flag) { this.i++; this.space(); }
    if (this.s[this.i++] !== "]") this.fail();
    const fold = /i/i.test(flag?.[0] ?? "") || (name === "type" && !flag) ? lower : (s) => s;
    want = fold(want);
    const test = {
      "=": (v) => v === want,
      "~=": (v) => v.split(/\s+/).includes(want),
      "|=": (v) => v === want || v.startsWith(want + "-"),
      "^=": (v) => want !== "" && v.startsWith(want),
      "$=": (v) => want !== "" && v.endsWith(want),
      "*=": (v) => want !== "" && v.includes(want),
    }[op];
    return [name, (el) => { const v = el._attrs.get(name); return v !== undefined && test(fold(v)); }];
  }
  pseudo() {
    this.i++;
    if (this.s[this.i] === ":") { this.i++; this.ident(); if (this.s[this.i] === "(") { while (this.s[this.i++] !== ")") if (this.i > this.s.length) this.fail(); } return () => false; }
    const name = lower(this.ident());
    if (this.s[this.i] !== "(") return pseudo[name] ?? this.fail();
    this.i++;
    if (/^(is|where|matches|not)$/.test(name)) {
      const list = this.list(true);
      const any = (el, scope) => list.some((c) => matchComplex(el, c, scope));
      return name === "not" ? (el, scope) => !any(el, scope) : any;
    }
    if (name === "has") {
      const list = this.list(true, true);
      return (el) => list.some((c) => {
        const first = c[c.length - 1].rel;
        const hit = (n) => matchComplex(n, c, el, el);
        if (first === " " || first === ">") { let yes = false; walk(el, (n) => { if (yes) return false; if (n !== el && n.nodeType === 1 && hit(n)) yes = true; }); return yes; }
        for (let n = el.nextElementSibling; n; n = n.nextElementSibling) { let yes = false; walk(n, (m) => { if (!yes && m.nodeType === 1 && hit(m)) yes = true; }); if (yes) return true; }
        return false;
      });
    }
    const end = this.s.indexOf(")", this.i);
    if (end < 0) this.fail();
    const arg = lower(this.s.slice(this.i, end).trim());
    this.i = end + 1;
    if (name === "lang") return (el) => { const l = lower(el.closest("[lang]")?.getAttribute("lang") ?? ""); return l === arg || l.startsWith(arg + "-"); };
    if (name === "dir") return (el) => (lower(el.closest("[dir]")?.getAttribute("dir") ?? "ltr")) === arg;
    const m = /^nth-(last-)?(child|of-type)$/.exec(name);
    const f = m && (arg === "odd" ? [0, 2, 1] : arg === "even" ? [0, 2, 0] : /^([+-]?\d*)n\s*(?:([+-])\s*(\d+))?$/.exec(arg) ?? /^()()([+-]?\d+)$/.exec(arg));
    if (!f) this.fail();
    const a = typeof f[1] === "number" ? f[1] : arg.includes("n") ? (/^[+-]?$/.test(f[1]) ? Number(f[1] + "1") : Number(f[1])) : 0;
    const b = Number(f[2] || 0) && typeof f[2] === "number" ? f[2] : typeof f[2] === "number" ? f[2] : Number((f[2] || "") + (f[3] || 0));
    return (el) => {
      const i = nth(el, !!m[1], m[2] === "of-type" ? sameType(el) : null) - b;
      return a === 0 ? i === 0 : i % a === 0 && i / a >= 0;
    };
  }
}

const hasClass = (el, name) => {
  const v = el._attrs.get("class");
  if (v === undefined) return false;
  for (let i = v.indexOf(name); i >= 0; i = v.indexOf(name, i + 1)) {
    if ((i === 0 || /\s/.test(v[i - 1])) && (i + name.length === v.length || /\s/.test(v[i + name.length]))) return true;
  }
  return false;
};

// matchComplex tests el against one selector. For :has(), anchor is the
// element the leftmost step is relative to.
const matchComplex = (el, steps, scope, anchor = null) => matchStep(el, steps, 0, scope, anchor);

function matchStep(n, steps, i, scope, anchor) {
  const { tests, rel } = steps[i];
  for (let t = 0; t < tests.length; t++) if (!tests[t](n, scope)) return false;
  if (i === steps.length - 1) {
    if (!anchor) return true;
    if (rel === ">") return n.parentNode === anchor;
    if (rel === "+") return n.previousElementSibling === anchor;
    if (rel === "~") return n.parentNode === anchor.parentNode && n !== anchor;
    return n !== anchor && anchor.contains(n);
  }
  if (rel === ">") return n.parentNode?.nodeType === 1 && matchStep(n.parentNode, steps, i + 1, scope, anchor);
  if (rel === "+") return !!n.previousElementSibling && matchStep(n.previousElementSibling, steps, i + 1, scope, anchor);
  if (rel === "~") { for (let p = n.previousElementSibling; p; p = p.previousElementSibling) if (matchStep(p, steps, i + 1, scope, anchor)) return true; return false; }
  for (let p = n.parentNode; p?.nodeType === 1; p = p.parentNode) if (matchStep(p, steps, i + 1, scope, anchor)) return true;
  return false;
}

function select(root, source, first) {
  const list = compile(source), out = new NodeList();
  walk(root, (n) => {
    if (first && out.length) return false;
    if (n.nodeType === 1 && n !== root && matchList(n, list, root)) out.push(n);
  });
  return out;
}

// ---------- visibility ----------

// The host reads the page's stylesheets and sends the rules that set display
// or visibility, weakest first: [selector, property, value, important].
let rules = null;
const unseen = new Set(["script", "style", "template", "noscript", "head", "title", "meta", "link", "base", "datalist", "param", "source", "track"]);

function loadRules() {
  rules = { classes: new Map(), tags: new Map(), rest: [], display: false, visibility: false };
  const sheets = select(document, "link[rel~=stylesheet][href]:not([disabled]),style", false).filter((e) => host.media(e.getAttribute("media") ?? "")).map((e) => (e.localName === "style" ? ["", e.textContent] : [e.href, ""]));
  let order = 0;
  for (const [selector, property, value, important] of host.displayRules(sheets)) {
    let list;
    try { list = compile(selector); } catch { continue; /* A selector this file does not know. */ }
    for (const steps of list) {
      rules[property] = true;
      const rule = { steps, property, value, important, order: order++ }, { cls, tag } = steps[0];
      const [map, key] = cls ? [rules.classes, cls] : tag ? [rules.tags, tag] : [];
      if (!map) rules.rest.push(rule);
      else if (map.has(key)) map.get(key).push(rule);
      else map.set(key, [rule]);
    }
  }
}

// Looking for something on a page asks the same questions about the same
// elements many times. The answers hold while nothing on the page can change.
let known = null;
function lookup(fn) {
  if (known) return fn();
  known = { display: new Map(), visible: new Map(), ids: new Map(), labels: new Map(), radios: new Map() };
  try { return fn(); } finally { known = null; }
}

// once reads all of root for an answer about each element in it, one time in a
// lookup. Asking for each element by itself takes the square of the page.
function once(what, root, read) {
  let v = known[what].get(root);
  if (v === undefined) known[what].set(root, (v = read(root)));
  return v;
}

function displayOf(el) {
  let v = known?.display.get(el);
  if (v === undefined) {
    v = styleOf(el, "display");
    known?.display.set(el, v);
  }
  return v;
}

function styleOf(el, property) {
  if (!rules) loadRules();
  if (!rules[property] && !el._attrs.has("style")) return null;
  const style = el._attrs.get("style");
  const m = style ? new RegExp(`(?:^|;)\\s*${property}\\s*:\\s*([\\w-]+)`, "i").exec(style) : null;
  let best = null;
  const look = (list) => {
    if (list) for (const r of list) {
      if (r.property !== property || (m && !r.important)) continue;
      if (best && (best.important - r.important || best.order - r.order) > 0) continue;
      if (matchComplex(el, r.steps, document)) best = r;
    }
  };
  look(rules.rest);
  if (rules.tags.size) look(rules.tags.get(el.localName));
  if (rules.classes.size && el._attrs.has("class")) for (const c of el._attrs.get("class").split(/\s+/)) look(rules.classes.get(c));
  return best ? best.value : m ? lower(m[1]) : null;
}

const cssShows = (value) => value !== null && value !== "none" && !/^(revert|unset|initial|inherit)/.test(value);

function shownDisplay(el) {
  if (selfHidden(el)) return "none";
  const v = displayOf(el);
  return v && !/^(revert|unset|initial|inherit)/.test(v) ? v : blocks.has(el.localName) ? "block" : "inline";
}

// selfHidden reports whether the element itself is not shown, whatever its
// ancestors do.
function selfHidden(el) {
  const name = el.localName;
  if (unseen.has(name) || (name === "input" && el.type === "hidden")) return true;
  const open = el._popped || (name === "dialog" && el._attrs.has("open"));
  if (!open && (name === "dialog" || el._attrs.has("popover"))) return !cssShows(displayOf(el));
  const css = displayOf(el);
  if (css === "none") return true;
  return el._attrs.has("hidden") && !cssShows(css);
}

const closedPart = (el) => {
  const p = el.parentNode;
  return p?.localName === "details" && !p.hasAttribute("open") && summaryOf(p) !== el;
};
const summaryOf = (details) => { let n = details.firstChild; while (n && n.localName !== "summary") n = n.nextSibling; return n; };

// isShown reports whether el and its ancestors leave it visible, as far as the
// visibility property goes.
function isShown(el) {
  if (!rules) loadRules();
  if (!rules.visibility && !el.closest("[style*=visibility]")) return true;
  for (let n = el; n?.nodeType === 1; n = n.parentNode) {
    const v = styleOf(n, "visibility");
    if (v && !/^(inherit|unset|revert)/.test(v)) return v === "visible";
  }
  return true;
}

const isVisible = (el) => isRendered(el) && isShown(el);

function isRendered(el) {
  if (!el) return false;
  if (el.nodeType !== 1) return el.nodeType === 9;
  let v = known?.visible.get(el);
  if (v === undefined) {
    v = isRendered(el.parentNode) && !selfHidden(el) && !closedPart(el);
    known?.visible.set(el, v);
  }
  return v;
}

const blocks = new Set("address article aside blockquote body button caption center dd details dialog dir div dl dt fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hgroup hr html legend li main menu nav ol option output p pre search section select summary table tbody td textarea tfoot th thead tr ul".split(" "));

// visibleText is what a person can read in el, with a line break around each
// block.
const visibleText = (el) => lookup(() => readText(el));

function readText(el) {
  const out = [];
  const visit = (n, shown, item) => {
    if (n.nodeType === 3) { if (shown) out.push(/[\t\r\n\f\u00a0]|  /.test(n.data) ? n.data.replace(/[ \t\r\n\f\u00a0]+/g, " ") : n.data); return; }
    if (n.nodeType !== 1 && n.nodeType !== 9) return;
    let block = item, lays = false;
    if (n.nodeType === 1) {
      if (n.localName === "br") { out.push("\n"); return; }
      if (selfHidden(n) || closedPart(n)) return;
      const v = styleOf(n, "visibility");
      if (v) shown = v === "visible" || !/^(hidden|collapse)$/.test(v);
      // Each child of a flex box or grid stands apart from the others.
      const d = displayOf(n);
      lays = !!d && /flex|grid/.test(d);
      block ||= d ? /^(block|flex|grid|table|list-item|flow-root)/.test(d) || n.localName === "button" : blocks.has(n.localName);
    }
    if (n.localName === "textarea") return;
    if (n.localName === "select") { if (shown) out.push("\n", n.selectedOptions.map((o) => o.text).join(", "), "\n"); return; }
    if (block) out.push("\n");
    for (let c = n.firstChild; c; c = c.nextSibling) visit(c, shown, lays);
    if (block) out.push("\n");
  };
  visit(el, el.nodeType !== 1 || isVisible(el), false);
  return out.join("").replace(/ *\n[ \n]*/g, "\n").replace(/ {2,}/g, " ").trim();
}
