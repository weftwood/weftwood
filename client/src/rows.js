// Weftwood rows of a form ("weft-rows"): weft:add and weft:remove without a request.
// Whatever is not as expected here is left to the server.

// The template of a blank row has the numbers from BLANK to BLANK + 9 for its index
// plus 0 to 9.
const BLANK = 2000000010;
const fill = (s, i) => s.replace(/200000001(\d)/g, (_, n) => i + +n);
const holds = (s) => /200000001\d/.test(s);
const query = (e, s) => [...e.querySelectorAll(s)];

// Reports whether a node or attribute n, which t is the template of, is not as in the
// row with the number was. With i, it gets the number i.
const differs = (n, t, was, i) => {
  const v = t.nodeValue, old = n?.nodeValue;
  if (holds(v)) {
    if (i >= 0) n.nodeValue = fill(v, i);
    return old !== fill(v, was);
  }
  return n.nodeName !== t.nodeName ||
    [...t.attributes || []].some((a) => a.name !== "data-weft-args" && holds(a.value) && differs(n.getAttributeNode(a.name), a, was, i)) ||
    // What people typed in a textarea is not in its nodes, and calc.js writes results.
    !t.matches?.("textarea,[data-weft-calc]") && (n.childNodes.length !== t.childNodes.length ||
      [...t.childNodes].some((c, k) => differs(n.childNodes[k], c, was, i)));
};

const onClick = (e) => {
  const b = e.target.closest?.("button:enabled"), form = b?.form;
  if (form) for (const t of query(form, "[data-weft-rows]")) {
    const { weftRows: list, min, max } = t.dataset, blank = t.content.firstElementChild, rows = [];
    const adds = (c) => c.name + c.value === "_weft_rowadd:" + list;
    const removes = (c) => (c.name + c.value).startsWith(`_weft_rowremove:${list}:`);
    // Not form.elements, which can be a field with that name.
    const controls = () => query(document, "[name]").filter((c) => c.form === form);
    const number = (c) => { const [l, i] = `${c.name}`.split("."); return l === list && i; };
    for (let r = t; (r = r.previousElementSibling) && query(r, "[name]").some(number); ) rows.unshift(r);

    // The rows that get a number: the new one, or those after the one that goes.
    const add = adds(b), i = add ? rows.length : rows.findIndex((r) => r.contains(b)), n = rows.length + (add ? 1 : -1);
    const change = add ? [blank.cloneNode(true)] : rows.slice(i + 1), was = add ? BLANK : i + 1;
    if (
      e.defaultPrevented || !add && !removes(b) || i < 0 || n > max || n < min ||
      // Only the server takes errors away.
      query(form, "[aria-invalid],[role=alert]:not(:empty)")[0] ||
      // Copies of an island, or of the marks of a late or live part, would not work.
      /data-island|<script|("|--)w:/.test(t.innerHTML) ||
      // All rows are here, once and in order.
      controls().some((c) => number(c) && !rows[number(c)]?.contains(c)) ||
      change.some((r, k) => differs(r, blank, was + k))
    ) continue;

    e.preventDefault();
    // The second click of a double click is on the row that took the place of the first.
    if (!add && e.detail > 1) return;
    add || rows[i].remove(); // first, so that two rows never have the same names
    change.forEach((r, k) => differs(r, blank, was + k, i + k));
    add && t.before(change[0]);

    const all = controls();
    for (const c of all) c.disabled = adds(c) ? n >= max : removes(c) ? n <= min : c.disabled;
    // The server puts the focus there, too.
    const first = fill(query(t.content, "[autofocus]")[0]?.name || "", Math.min(i, n - 1));
    all.find((c) => n ? c.name === first : adds(c))?.focus();
    form.dispatchEvent(new Event("weft:rows", { bubbles: true })); // for calc.js
  }
};

/** Let the buttons with weft:add and weft:remove work without a request. */
export function startRows() {
  document.addEventListener("click", onClick); // once, however often this runs
}
