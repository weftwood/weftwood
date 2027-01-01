// What a person does: find things by the words on them, click, type and read.

const words = (el) => squash(visibleText(el));

// nameOf is what a screen reader calls el.
function nameOf(el) {
  const by = el.getAttribute("aria-labelledby");
  if (by) return squash(by.split(/\s+/).map((id) => byId(document, id)?.textContent ?? "").join(" "));
  const label = squash(el.getAttribute("aria-label") ?? "");
  if (label) return label;
  if (el.localName === "input" && /^(submit|button|reset|image)$/.test(el.type)) return squash(el.getAttribute("value") ?? el.getAttribute("alt") ?? { submit: "Submit", reset: "Reset", image: "Submit" }[el.type] ?? "");
  let s = "";
  const visit = (n) => {
    if (n.nodeType === 3) s += n.data;
    if (n.nodeType !== 1 || (n !== el && (selfHidden(n) || n.getAttribute("aria-hidden") === "true"))) return;
    if (n.localName === "img") { s += ` ${n.alt} `; return; }
    if (n !== el && n.getAttribute("aria-label")) { s += ` ${n.getAttribute("aria-label")} `; return; }
    if (n.namespaceURI === SVG && n.localName === "title") s += n.textContent;
    const block = blocks.has(n.localName);
    if (block) s += " ";
    for (let c = n.firstChild; c; c = c.nextSibling) visit(c);
    if (block) s += " ";
  };
  visit(el);
  return squash(s) || squash(el.getAttribute("title") ?? "");
}

const describe = (el) => {
  const role = el.getAttribute("role");
  if (role && el.localName !== "a") return role;
  switch (el.localName) {
    case "a": return "link";
    case "summary": return "disclosure";
    case "input": return { checkbox: "checkbox", radio: "radio button", submit: "button", button: "button", reset: "button", image: "button" }[el.type] ?? "field";
    case "textarea": return "field";
    case "select": return "list";
  }
  return el.localName;
};

// has reports whether text contains want as whole words: "4" is not in "14",
// "Ada" is not in "Adams".
const wordChar = /[\p{L}\p{N}_]/u, digit = /\p{N}/u;
function has(text, want) {
  for (let i = text.indexOf(want); i >= 0; i = text.indexOf(want, i + 1)) {
    const end = i + want.length;
    const first = want[0], last = want[want.length - 1], before = text[i - 1] ?? "", after = text[end] ?? "";
    if (wordChar.test(first) && wordChar.test(before)) continue;
    if (wordChar.test(last) && wordChar.test(after)) continue;
    // Part of a longer number: 4 in 1,204 or 4.5 or -4.
    if (digit.test(first) && ((/[.,]/.test(before) && digit.test(text[i - 2] ?? "")) || (/[-\u2212]/.test(before) && !wordChar.test(text[i - 2] ?? "")))) continue;
    if (digit.test(last) && /[.,]/.test(after) && digit.test(text[end + 1] ?? "")) continue;
    return true;
  }
  return false;
}

// A scope is a list of [selector, text] steps; each must match one element.
const scoped = (scope) => lookup(() => inScope(scope));

function inScope(scope) {
  let root = document;
  for (const [selector, text] of scope) {
    let found;
    try { found = select(root, selector, false); } catch (e) { throw new Failure(e.message); }
    const all = found.length;
    found = found.filter((el) => isVisible(el) && (!text || has(words(el), text)));
    // With text, prefer the innermost match: li in li.
    if (text) {
      const outer = new Set();
      for (const el of found) for (let n = el.parentNode; n && !outer.has(n); n = n.parentNode) outer.add(n);
      found = found.filter((el) => !outer.has(el));
    }
    const what = `${selector}${text ? ` with "${text}"` : ""}`;
    if (!found.length) throw new Failure(all && !text ? `${what} is not visible` : `nothing on the page matches ${what}`, true);
    if (found.length > 1) throw new Failure(`${found.length} elements match ${what}; choose one with a more specific selector or text`);
    root = found[0];
  }
  return root;
}

class Failure extends Error {
  constructor(message, wait = false) { super(message); this.wait = wait; }
}

const CLICKABLE = "a[href],area[href],button,summary,input,label,[role=button],[role=link],[role=tab],[role=menuitem],[role=menuitemcheckbox],[role=menuitemradio],[role=option],[role=switch],[role=checkbox],[role=radio],[role=treeitem]";
const FIELDS = "input,select,textarea,[contenteditable]:not([contenteditable=false]),[role=textbox],[role=combobox],[role=checkbox],[role=switch],[role=radio]";

const plural = (kind) => ({ "button or link": "buttons and links", checkbox: "checkboxes" }[kind] ?? kind + "s");

// pick chooses the one element called name, or explains why it cannot.
const pick = (...args) => lookup(() => choosing(...args));

function choosing(kind, list, names, name, scopeRoot) {
  name = squash(name);
  const shown = list.filter(isVisible);
  const named = shown.map((el) => [el, names(el).filter(Boolean)]);
  let hits = named.filter(([, n]) => n.includes(name));
  if (!hits.length) hits = named.filter(([, n]) => n.some((x) => has(x, name)));
  let found = hits.map(([el]) => el);
  // The same link twice, such as in the header and the footer, is one link.
  if (found.length > 1 && found.every((el) => el.localName === "a" && el.href === found[0].href)) found = [found[0]];
  if (found.length > 1) {
    const enabled = found.filter((el) => !isDisabled(el));
    if (enabled.length === 1) found = enabled;
  }
  if (found.length === 1) {
    const el = found[0], modal = modals[modals.length - 1];
    if (modal && !modal.contains(el)) throw new Failure(`${describe(el)} "${name}" is behind the open dialog`, true);
    if (el.closest("[inert]")) throw new Failure(`${describe(el)} "${name}" is inside an inert element`, true);
    if (isDisabled(el)) throw new Failure(`${describe(el)} "${name}" is disabled`, true);
    return el;
  }
  if (found.length > 1) throw new Failure(`${found.length} ${plural(kind)} are called "${name}": ${found.slice(0, 4).map((el) => serialize(el.cloneNode(false)).slice(0, 120)).join(" ")}; use Within to choose one`);
  const hidden = list.find((el) => !isVisible(el) && names(el).some((n) => n === name));
  if (hidden) throw new Failure(`${describe(hidden)} "${name}" is on the page but not visible`, true);
  const known = [...new Set(named.map(([el, n]) => n[0] && el.localName !== "label" && `${describe(el)} "${n[0].slice(0, 60)}"`).filter(Boolean))];
  throw new Failure(`no ${kind} is called "${name}"${scopeRoot === document ? "" : " there"}; there ${known.length === 1 ? "is" : "are"} ${known.length ? known.slice(0, 20).join(", ") : `no ${plural(kind)}`}`, true);
}

const fieldNames = (el) => {
  const labels = el.labels ? [...el.labels].map((l) => {
    // The words of a label, without those of the field inside it.
    const copy = [];
    walk(l, (n) => { if (n === el || (n !== l && n.nodeType === 1 && selfHidden(n))) return false; if (n.nodeType === 3) copy.push(n.data); else if (n.nodeType === 1 && blocks.has(n.localName)) copy.push(" "); });
    return squash(copy.join(""));
  }) : [];
  const aria = el.hasAttribute("aria-label") || el.hasAttribute("aria-labelledby") ? [nameOf(el)] : [];
  const own = el.localName === "input" || el.localName === "select" || el.localName === "textarea" ? [] : [nameOf(el)];
  return [...aria, ...labels, ...own, squash(el.getAttribute("placeholder") ?? ""), squash(el.getAttribute("title") ?? ""), el.getAttribute("name") ?? "", el.getAttribute("id") ?? ""];
};
const fieldName = (el) => fieldNames(el).find(Boolean) ?? el.localName;
const clickNames = (el) => {
  if (el.localName === "label") return el.control && /^(checkbox|radio|file)$/.test(el.control.type) ? [] : [words(el)];
  if (el.localName === "input" && !/^(submit|button|reset|image)$/.test(el.type)) return /^(checkbox|radio)$/.test(el.type) ? fieldNames(el) : [];
  return [nameOf(el)];
};

const findField = (scope, name, test, kind) => {
  const root = scoped(scope);
  return pick(kind, select(root, FIELDS, false).filter((el) => el.type !== "hidden" && !/^(submit|button|reset|image)$/.test(el.type ?? "") && test(el)), fieldNames, name, root);
};

function press(el) {
  const at = { bubbles: true, cancelable: true, composed: true, view: window, detail: 1, pointerId: 1, pointerType: "mouse", isPrimary: true };
  const over = el.parentNode;
  if (!over) return;
  fire(el, "pointerover", at, PointerEvent);
  fire(el, "pointerenter", { ...at, bubbles: false }, PointerEvent);
  fire(el, "mouseover", at, MouseEvent);
  fire(el, "mouseenter", { ...at, bubbles: false }, MouseEvent);
  fire(el, "pointerdown", { ...at, buttons: 1 }, PointerEvent);
  if (fire(el, "mousedown", { ...at, buttons: 1 }, MouseEvent)) {
    let to = el;
    while (to && !(to.nodeType === 1 && focusable(to))) to = to.parentNode;
    if (!(el.localName === "label" && !to)) moveFocus(to);
  }
  fire(el, "pointerup", at, PointerEvent);
  fire(el, "mouseup", at, MouseEvent);
  if (!el.isConnected) return;
  // An open popover closes when the person clicks outside it.
  for (const p of [...popped]) {
    if (p.isConnected && p.getAttribute("popover") !== "manual" && !p.contains(el) && buttonAction(el.closest("button") ?? el)?.el !== p) p._popover(false);
  }
  fire(el, "click", at, PointerEvent);
}

// typed makes value the text of el, as typing data does.
const typed = (el, value, inputType, data = null) => {
  if (!fire(el, "beforeinput", { bubbles: true, cancelable: true, composed: true, data, inputType }, InputEvent)) return;
  if ("value" in el) {
    el.value = value;
    el._edited = el._typed = true;
  } else el.textContent = value;
  fire(el, "input", { bubbles: true, composed: true, data, inputType }, InputEvent);
};

let held = null;
const pressable = (el) => el.localName === "button" || el.localName === "summary" || (el.localName === "input" && /^(submit|button|reset|image)$/.test(el.type));

const act = {
  click(scope, name) {
    const root = scoped(scope);
    const own = root.nodeType === 1 && root.matches(CLICKABLE) ? [root] : [];
    press(pick("button or link", [...own, ...select(root, CLICKABLE, false)], clickNames, name, root));
  },

  fill(scope, name, value) {
    const el = findField(scope, name, (e) => !/^(checkbox|radio|file)$/.test(e.type ?? "") && !/^(checkbox|switch|radio)$/.test(e.getAttribute("role") ?? ""), "field");
    if (el.localName === "select") throw new Failure(`"${name}" is a list; use Choose`);
    if (el.readOnly) throw new Failure(`field "${name}" is read-only`);
    if (el.localName === "input") {
      const kept = clean[el.type] ? clean[el.type](value, el) : value.replace(/[\r\n]/g, "");
      if (kept !== value && !/^(email|url|color)$/.test(el.type)) throw new Failure(`a browser does not accept ${JSON.stringify(value)} in "${name}" (type=${el.type})`);
    }
    const max = parseInt(el.getAttribute("maxlength"), 10);
    if (value.length > max && !host.skipChecks()) throw new Failure(`"${name}" takes at most ${max} characters, and a browser stops there; got ${value.length}. To send more to the server, call SkipBrowserChecks first`);
    moveFocus(el);
    typed(el, value, "insertText", value);
  },

  choose(scope, name, option) {
    const root = scoped(scope);
    const lists = select(root, "select,input", false).filter((el) => el.localName === "select" || el.type === "radio");
    // A group of radio buttons is named by its fieldset, or by its name.
    const groupNames = (el) => (el.localName === "select" ? fieldNames(el) : [
      ...[el.closest("fieldset")?.children.find((c) => c.localName === "legend")].filter(Boolean).map(words),
      ...[el.closest("[role=radiogroup]")].filter(Boolean).map(nameOf), el.name]);
    const radios = lists.filter((el) => el.type === "radio" && groupNames(el).some((n) => n === squash(name)));
    if (radios.length) {
      const radio = pick("option", radios, (el) => [...fieldNames(el), el.value], option, root);
      if (!radio.checked) press(radio);
      return;
    }
    const el = pick("list", lists.filter((e) => e.localName === "select"), fieldNames, name, root);
    const want = squash(option), all = el.options;
    const o = all.find((x) => squash(x.label) === want) ?? all.find((x) => x.value === option);
    if (!o) throw new Failure(`"${name}" has no option "${option}"; it has ${all.map((x) => `"${squash(x.label)}"`).join(", ")}`, true);
    if (isDisabled(o)) throw new Failure(`option "${option}" of "${name}" is disabled`, true);
    moveFocus(el);
    if (o.selected && !el.multiple) return;
    o.selected = true;
    fire(el, "input", { bubbles: true, composed: true });
    fire(el, "change", { bubbles: true });
  },

  check(scope, name, want) {
    const isBox = (e) => /^(checkbox|radio)$/.test(e.type ?? "") || /^(checkbox|switch|radio)$/.test(e.getAttribute("role") ?? "");
    const el = findField(scope, name, isBox, "checkbox");
    const on = () => (el.localName === "input" ? el.checked : el.getAttribute("aria-checked") === "true");
    if (on() === want) return;
    if (el.type === "radio" && !want) throw new Failure(`"${name}" is a radio button; choose another one instead`);
    press(el);
  },

  attach(scope, name, file, type, bytes) {
    const el = findField(scope, name, (e) => e.type === "file", "file field");
    const f = new File([bytes], file, { type });
    el._files = el.multiple ? [...(el._files ?? []), f] : [f];
    fire(el, "input", { bubbles: true, composed: true });
    fire(el, "change", { bubbles: true });
  },

  press(combo) {
    const parts = combo === "+" ? ["+"] : combo.split("+"), key = { Space: " " }[parts.at(-1)] ?? parts.at(-1);
    const mods = parts.slice(0, -1);
    const bad = mods.find((m) => !/^(Control|Ctrl|Shift|Alt|Meta|Cmd)$/.test(m));
    if (bad !== undefined) throw new Failure(`unknown key "${bad}" in "${combo}"; use names such as Enter, Escape, ArrowDown or Control+k`);
    const init = {
      key, bubbles: true, cancelable: true, composed: true, view: window,
      code: { " ": "Space" }[key] ?? (/^[a-z]$/i.test(key) ? "Key" + key.toUpperCase() : /^\d$/.test(key) ? "Digit" + key : key),
      ctrlKey: mods.some((m) => /^C(on)?tro?l$/.test(m)), shiftKey: mods.includes("Shift"), altKey: mods.includes("Alt"), metaKey: mods.some((m) => /^(Meta|Cmd)$/.test(m)),
    };
    const el = document.activeElement ?? document.documentElement, plainKey = !init.ctrlKey && !init.altKey && !init.metaKey;
    const char = plainKey && ([...key].length === 1 || key === "Enter");
    if (fire(el, "keydown", init, KeyboardEvent) && !(char && !fire(el, "keypress", init, KeyboardEvent))) pressKey(el, key, plainKey, init);
    held = { init, el };
  },
  // The key comes up again.
  release() {
    if (!held) return;
    const { init, el } = held, now = document.activeElement ?? document.documentElement;
    held = null;
    if (fire(now, "keyup", init, KeyboardEvent) && init.key === " " && now === el && !init.ctrlKey && !init.altKey && !init.metaKey && (pressable(el) || /^(checkbox|radio)$/.test(el.type ?? ""))) el.click();
  },

  text(scope) { return visibleText(scoped(scope)); },
  value(scope, name) {
    const el = findField(scope, name, () => true, "field");
    if (el.localName === "select") return el.selectedOptions.map((o) => squash(o.label)).join(", ");
    if (/^(checkbox|radio)$/.test(el.type ?? "")) return String(el.checked);
    return "value" in el ? el.value : words(el);
  },
  sees(scope, want) {
    const text = words(scoped(scope));
    want = squash(want);
    if (has(text, want)) return "";
    const i = text.indexOf(want);
    if (i >= 0) return `it is only part of a longer word or number: "${text.slice(Math.max(0, i - 12), i + want.length + 12)}"`;
    const j = lower(text).indexOf(lower(want));
    if (j >= 0) return `it is there with other capital letters: "${text.slice(j, j + want.length)}"`;
    const hidden = squash(document.body?.textContent ?? "").includes(want);
    return hidden ? "it is on the page but not visible" : "it is not on the page";
  },
  html(scope) { const el = scoped(scope); return el === document ? serialize(document) : el.outerHTML; },
  title: () => document.title,
};

// Tab reaches one radio button of a group: the chosen one, if there is one.
const skipsTab = (el) => { const group = radioGroup(el); return !el.checked && group.some((r) => r.checked); };

function pressKey(el, key, plainKey, init) {
  const name = el.localName, type = el.type ?? "";
  if (key === "Tab") {
    const list = lookup(() => select(modals.at(-1) ?? document, "*", false).filter((e) => focusable(e) && e.tabIndex >= 0 && !(e.type === "radio" && skipsTab(e))));
    const order = [...list.filter((e) => e.tabIndex > 0).sort((a, b) => a.tabIndex - b.tabIndex), ...list.filter((e) => e.tabIndex === 0)];
    if (order.length) moveFocus(order[(order.indexOf(document._active) + (init.shiftKey ? -1 : 1) + order.length * 2) % order.length] ?? order[0]);
    return;
  }
  if (key === "Escape") {
    const open = [...popped].filter((p) => p.isConnected && p.getAttribute("popover") !== "manual").at(-1);
    if (open) open._popover(false);
    else modals.at(-1)?.requestClose();
    return;
  }
  if (!plainKey) return;
  if (key === "Enter" && (pressable(el) || (name === "a" && el.hasAttribute("href")))) return el.click();
  if (key === "Enter" && name === "input") {
    if (editable(el) && !fire(el, "beforeinput", { bubbles: true, cancelable: true, composed: true, inputType: "insertLineBreak" }, InputEvent)) return;
    el._commit();
    if (!el.form) return;
    const submit = el.form.elements.find((e) => /^(submit|image)$/.test(e.type));
    if (submit) { if (!isDisabled(submit)) submit.click(); } else submitForm(el.form, null);
    return;
  }
  if (type === "radio" && /^Arrow/.test(key)) {
    const group = radioGroup(el).filter((r) => !isDisabled(r)), step = /^Arrow(Down|Right)$/.test(key) ? 1 : -1;
    const next = group[(group.indexOf(el) + step + group.length) % group.length];
    moveFocus(next);
    return next.click();
  }
  if (name === "select" && /^Arrow(Up|Down)$/.test(key)) {
    const to = el.options[el.selectedIndex + (key === "ArrowDown" ? 1 : -1)];
    if (to) { to.selected = true; fire(el, "input", { bubbles: true, composed: true }); fire(el, "change", { bubbles: true }); }
    return;
  }
  const text = editable(el) || el.isContentEditable === true, now = () => ("value" in el ? el.value : el.textContent);
  if (!text) return;
  if (key === "Backspace") typed(el, now().slice(0, -1), "deleteContentBackward");
  else if (key === "Enter" && name === "textarea") typed(el, now() + "\n", "insertLineBreak");
  else if ([...key].length === 1) typed(el, now() + key, "insertText", key);
}

for (const name of ["click", "press", "release", "check"]) {
  const fn = act[name];
  act[name] = (...args) => { person = true; try { return fn(...args); } finally { person = false; } };
}

// moved tells the page that its address changed without a load.
function moved(type, state, oldURL, newURL) {
  if (type === "popstate") return fire(window, type, { state: copyOf(state) }, PopStateEvent);
  const to = byId(document, decodeURIComponent(location.hash.slice(1)));
  if (to) moveFocus(focusable(to) ? to : null);
  fire(window, type, { oldURL, newURL }, HashChangeEvent);
}

return { load, act, fire: moved, report: reportException, rejected: (reason, promise) => { if (dispatch(window, new PromiseRejectionEvent("unhandledrejection", { reason, promise, cancelable: true }))) host.fail(reason, "Unhandled promise rejection: "); } };
