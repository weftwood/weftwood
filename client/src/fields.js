// Weftwood fields across page changes ("weft-fields"). nav.js loads this on pages with
// fields. It keeps what people typed for Back and Forward, and the files of a form that
// comes back with errors. All of it stays in the memory of the page.

const qa = (s) => [...document.querySelectorAll(s)];
const ga = (e, k) => e?.getAttribute(k);

// What people changed, for the last 20 history entries.
const typed = new Map();
// What the page that is shown still waits for, and the fields that it had before.
let rest = [], seen = new Map(), chosen = [];
// A form that came back with errors, or with a row more or less, is the same form for
// people. So it has the mark of the one that was sent, and its fields are compared with
// the values that they had before people typed anything.
const marks = new WeakMap();
let first = new Map(), last;
const mark = (form) => form && (marks.get(form) || (marks.set(form, {}), mark(form)));

// The fields to keep, and the options of lists, in groups that only their place tells
// apart. The rows of a form are such a group: once one is removed, its number belongs to
// another row. Hidden fields in a row, such as an ID, say which one it is wherever it is.
// A password has another type while it is visible.
const row = (name) => /^.*\.\d+\./.exec(name)?.[0];
const fields = () => {
  const all = new Map(), ids = {};
  for (const { name, value } of qa("[type=hidden]")) if (row(name)) ids[row(name)] = [ids[row(name)], value];
  for (const e of qa("input,textarea,select")) {
    const { name, type, form } = e;
    if (
      !name || e.closest("[data-island]") ||
      /\boff\b|password|hidden|file/i.test(`${type} ${ga(e, "autocomplete")} ${ga(form, "autocomplete")}`)
    ) continue;
    const k = [ga(form, "id") || ga(form, "method") + ga(form, "action"), name.replace(/\.\d+/g, "."), ids[row(name)], type, ticks(e) && e.value].join("\n");
    all.get(k)?.push(e) || all.set(k, [e]);
  }
  return all;
};
const ticks = (e) => /^(checkbox|radio)$/.test(e.type);
// The value of a field now, and the one from the server. Of a list, the chosen options.
const read = (e) => {
  if (!e.options) return ticks(e) ? [e.checked, e.defaultChecked] : [e.value, e.defaultValue];
  const old = [...e.querySelectorAll("[selected]")];
  // Without one, the browser chooses the first that it can.
  if (!old[0] && !e.multiple) old.push(...[...e.options].filter((o) => !o.disabled).slice(0, 1));
  return [[...e.selectedOptions], old].map((l) => l.map((o) => o.value));
};
const differ = (a, b) => a !== b && a + "" !== b + "";

const before = (e, k, i) => first.get(k + "\n" + i) ?? read(e)[1];

/** Keep what people changed under key. Forget the form that was sent, also in older entries. */
export function keep(key, sent) {
  seen = fields();
  // A section that did not arrive yet can still have its fields.
  const list = sent ? [] : rest.filter(({ k }) => !seen.has(k));
  for (const [k, g] of seen) g.forEach((e, i) => {
    const [value] = read(e), old = before(e, k, i);
    // Of radio buttons, the chosen one is enough.
    if (differ(value, old) && (value || e.type !== "radio")) list.push({ k, i, n: g.length, value, old, f: mark(e.form) });
  });
  typed.delete(key);
  typed.set(key, list);
  if (sent) for (const [k, l] of typed) typed.set(k, l.filter(({ f }) => f !== mark(sent)));
  if (typed.size > 20) typed.delete(typed.keys().next().value);
}

/** The page changes now: to the entry key, if it was left before, or to one with form again. */
export function turn(key, form, ok) {
  rest = typed.get(key) || [];
  // An answer without errors can have other rows, and a file would land in the wrong one.
  chosen = form && !ok ? files(form) : [];
  const was = new Map();
  if (form) for (const [k, g] of seen) g.forEach((e, i) => e.form === form && was.set(k + "\n" + i, before(e, k, i)));
  first = was;
  last = mark(form);
}

const files = (form) => qa("[type=file]").filter((e) => e.form === form);

/** Fill the new page, before its scripts and islands look at it. form is the copy of the one in turn(). */
export function fill(form) {
  restore();
  if (form && last) marks.set(form, last);
  for (const e of form ? files(form) : []) {
    const i = chosen.findIndex((x) => x.name === e.name);
    if (i < 0) continue;
    const [old] = chosen.splice(i, 1); // the next field with this name gets the next one
    // A file stays chosen, unless it is the mistake.
    if (ga(e, "aria-invalid") !== "true") e.files = old.files;
  }
  chosen = [];
}

// Puts the values back into fields that are new, also in a section that arrives late.
// Where the place may be another one than before, they are rather lost.
const restore = () => {
  if (!rest.length) return;
  const all = fields();
  rest = rest.filter(({ k, i, n, value, old }) => {
    const g = all.get(k) || [], e = g[i];
    if (g.length !== n || seen.get(k)?.includes(e) || e.readOnly || e.matches(":disabled") || (n > 1 && differ(read(e)[1], old))) return true;
    if (e.options) {
      const now = [...e.querySelectorAll("option:enabled")].filter((o) => value.includes(o.value));
      if (now.length >= value.length) for (const o of e.options) o.selected = now.includes(o);
    } else if (typeof value === "string") e.value = value;
    else e.checked = value;
  });
  seen = all;
};
// A late section arrived. Scripts such as calc.js may have looked at it before this.
addEventListener("weft:change", () => {
  const n = rest.length;
  restore();
  if (rest.length < n) dispatchEvent(new Event("weft:change"));
});
