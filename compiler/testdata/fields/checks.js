// Runs in a page of fields_test.go, in Chrome and in webtest's browser.
import { activate, deactivate, flush } from "@weftwood/runtime";
import "./fields_weft.client.ts";
import { toLower, trimSpace } from "@weftwood/runtime/dom";
import "./parts_weft.client.ts";
import "./shared_weft.client.ts";
import "./lists_weft.client.ts";

const options = (...ids) => ids.map((id) => ({ id, label: "Option " + id }));
const base = {
  choice: "b", level: 2, options: options("a", "b", "c"), more: true, plan: "c", note: "\nfirst <b>\r\nsecond\rthird",
  amount: 1.5, volume: 150, max: 200, quantity: "0", day: "2026-12-27", mail: "a@example.com", rows: [{ id: "1", label: "b" }, { id: "2", label: "a" }],
};
const failures = [];
const same = (name, got, want) => {
  got = JSON.stringify(got), want = JSON.stringify(want);
  if (got !== want) failures.push(`${name}: got ${got}, want ${want}`);
};

async function render(props, island = "fields") {
  const holder = document.createElement("div");
  holder.innerHTML = await (await fetch(`/fresh/${island}?props=` + encodeURIComponent(JSON.stringify(props)))).text();
  document.body.append(holder);
  return holder.firstElementChild;
}

// What the person sees in the fields, and what a reset would bring back.
const fields = (form) => [...form.querySelectorAll("select,textarea,input")].map((el) => [
  el.id || el.closest("[data-k]").dataset.k + el.localName, el.value, el.selectedIndex,
  el.localName === "select" ? [...el.options].map((o) => o.value + (o.defaultSelected ? "*" : "")) : el.defaultValue,
]);

async function check(name, run, props = {}) {
  const from = { ...base, ...props };
  const form = await render(from);
  const get = (id) => form.querySelector("#" + id);
  const set = async (to) => {
    Object.assign(from, to);
    form.dispatchEvent(new CustomEvent("weft-update", { detail: to }));
    flush();
    await 0; // mutation observers
  };
  const pick = (el, value) => {
    el.value = value;
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  };
  // A page that the server renders now looks the same.
  const fresh = async (step) => {
    const other = await render(from);
    same(`${name}, ${step}`, fields(form), fields(other));
    other.parentNode.remove();
  };
  try {
    await run({ form, get, set, pick, fresh, start: () => activate(form) });
  } catch (error) {
    failures.push(`${name}: ${error.stack ?? error}`);
  }
  deactivate(form);
  form.parentNode.remove();
}

async function checkAll() {
  await check("server", async ({ get }) => {
    same("select", ["simple", "bound", "level", "listed", "grouped", "tall", "plan", "server"].map((id) => get(id).value), ["b", "b", "2", "b", "b", "b", "c", "2"]);
    same("textarea", get("note").value, "\nfirst <b>\nsecond\nthird");
    same("inputs", ["amount", "volume", "day", "mail"].map((id) => get(id).value), ["1.5", "150", "2026-12-27", "a@example.com"]);
  });

  await check("activation", async ({ form, get, start, fresh }) => {
    const changes = [];
    const observer = new MutationObserver((records) => changes.push(...records));
    observer.observe(form, { subtree: true, childList: true, attributes: true, characterData: true });
    start();
    await 0;
    same("activation writes nothing", changes.concat(observer.takeRecords()).map((r) => r.type + r.target.id), []);
    await fresh("unchanged");
    form.reset();
    await fresh("reset");
  });

  await check("updates", async ({ set, start, fresh }) => {
    start();
    await set({ choice: "a", level: 3, note: "\n\nx\r", amount: -2, day: "", mail: "b@example.com" });
    await fresh("other values");
    await set({ choice: "missing", level: 9 });
    await fresh("values without an option");
    await set({ options: options("missing", "a") });
    await fresh("an option that comes later");
    await set({ options: [], more: false });
    await fresh("no options");
    await set({ options: options("a", "missing", "c") });
    await fresh("all options come later");
    await set({ options: options("c", "missing", "a"), choice: "c" });
    await fresh("other order and value");
    await set({ options: options("c", "a"), choice: "a", more: true });
    await fresh("fewer options and another value");
    await set({ choice: "" });
    await fresh("a disabled option");
    await set({ volume: 300, max: 400 });
    await fresh("a value beyond the old maximum");
    await set({ rows: [{ id: "3", label: "b" }, { id: "2", label: "b" }, { id: "1", label: "\na" }] });
    await fresh("rows");
  });

  await check("early edits", async ({ get, set, start }) => {
    get("simple").value = "a";
    get("listed").value = "c";
    get("note").value = "draft";
    get("amount").value = "7";
    get("quantity").value = "0.0";
    start();
    await 0;
    const now = () => ["simple", "listed", "note", "amount"].map((id) => get(id).value);
    same("kept at activation", now(), ["a", "c", "draft", "7"]);
    await set({ level: 1 });
    same("kept after another update", now(), ["a", "c", "draft", "7"]);
    await set({ options: options("a", "b", "c", "d") });
    same("kept with more options", get("listed").value, "c");
    await set({ options: options("d", "c", "b", "a") });
    same("kept in another order", get("listed").value, "c");
    await set({ options: options("a", "b") });
    same("back to the state without the option", get("listed").value, "b");
    same("another way to write the number", get("quantity").value, "0.0");
    await set({ quantity: "" });
    same("an emptied number", get("quantity").value, "");
    await set({ choice: "a", note: "new", amount: 8 });
    same("a new state wins", now(), ["a", "a", "new", "8"]);
  });

  await check("edits", async ({ get, set, start, pick }) => {
    start();
    pick(get("bound"), "a");
    flush();
    same("the handler sets the state", ["simple", "bound", "listed", "grouped"].map((id) => get(id).value), ["a", "a", "a", "-"]);
    pick(get("simple"), "b");
    await set({ options: options("a", "b", "x") });
    same("a pick without a handler stays", get("simple").value, "b");
    pick(get("listed"), "x");
    await set({ options: options("a", "x") });
    same("a pick stays with other options", get("listed").value, "x");
    pick(get("words"), "typed\nhere");
    flush();
    same("textareas follow", [get("note").value, get("note").defaultValue, get("words").value], ["typed\nhere", "typed\nhere", "typed\nhere"]);
  });

  await check("numbers", async ({ get, set, start }) => {
    start();
    const amount = get("amount");
    const writes = [];
    const native = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value");
    Object.defineProperty(amount, "value", { configurable: true, get() { return native.get.call(this); }, set(v) { writes.push(v); native.set.call(this, v); } });
    const type = (text) => {
      native.set.call(amount, text);
      amount.dispatchEvent(new Event("input", { bubbles: true }));
      flush();
    };
    type("2.50");
    type("");
    type("0.0");
    type("0.05");
    same("typing is left alone", [writes, amount.value, amount.getAttribute("value")], [[], "0.05", "0.05"]);
    await set({ amount: 3 });
    same("a new state wins", [writes, amount.value], [["3"], "3"]);
    delete amount.value;
  });
}

// Rows with several nodes: the live island must have the nodes of a fresh render.
async function checkGroups() {
  const item = (id, tags = 0) => ({ id, name: "Item " + id, tags: options(..."xyz".slice(0, tags)) });
  const html = (el) => el.innerHTML.replace(/ data-state="[^"]*"/, "");
  for (const open of [false, true]) {
    const root = await render({ items: [item("a", 2), item("b"), item("c", 1)], open }, "groups");
    const changes = [];
    const observer = new MutationObserver((records) => changes.push(...records));
    observer.observe(root, { subtree: true, childList: true, attributes: true, characterData: true });
    activate(root);
    same("activation writes nothing", changes.concat(observer.takeRecords()).length, 0);
    observer.disconnect();
    const button = (id) => root.querySelector(`tr[data-k="${id}"] button`);
    const body = root.querySelector("tbody"), b = button("b");
    let step = 0;
    const set = async (items, open) => {
      root.dispatchEvent(new CustomEvent("weft-update", { detail: { items, open } }));
      flush();
      const other = await render({ items, open }, "groups");
      same(`rows, open ${open}, step ${++step}`, html(root), html(other));
      other.parentNode.remove();
    };
    await set([item("c", 1), item("a", 2), item("b")], open);
    await set([item("b"), item("c", 3), item("a", 2)], open);
    await set([item("a"), item("d", 1), item("b", 1)], !open);
    await set([item("e"), item("b", 1), item("d"), item("a")], open);
    await set([item("a"), item("b", 1), item("c"), item("d"), item("e")], !open);
    await set([item("e"), item("d"), item("c"), item("b", 1), item("a")], !open);
    same("rows keep their element", button("b") === b, true);
    await set([], open);
    await set([item("b"), item("a", 1)], open);

    // A row's own state moves with it, and what the person typed.
    await set([item("a"), item("b", 1), item("c")], false);
    button("a").click();
    flush();
    const detail = body.querySelector(".detail"), field = detail.querySelector("input");
    same("the detail row opens below its row", detail.previousElementSibling.dataset.k, "a");
    field.value = "typed";
    root.dispatchEvent(new CustomEvent("weft-update", { detail: { items: [item("c"), item("b"), item("a")], open: false } }));
    flush();
    same("the detail row moves along", [...body.children].map((tr) => tr.dataset.k ?? tr.querySelector("input").value), ["c", "b", "a", "typed"]);
    same("the same detail row", body.lastElementChild === detail, true);
    let error = "";
    try {
      root.dispatchEvent(new CustomEvent("weft-update", { detail: { items: [item("a"), item("x"), item("x")], open: false } }));
      flush();
    } catch (e) {
      error = e.message;
    }
    same("a repeated key", [error, body.children.length], ['weftwood: duplicate list key "x"', 4]);
    deactivate(root);
    same("deactivation leaves the rows", body.children.length, 4);
    root.parentNode.remove();
  }
}

// Components inside an island: it must have the nodes of a fresh render.
async function checkParts() {
  const line = (id, amount) => ({ id, price: { amount, currency: "EUR" } });
  // The order of attributes means nothing.
  const html = (el) => [...el.childNodes].map((n) => n.localName
    ? `<${[n.localName, ...[...n.attributes].map((a) => `${a.name}="${a.value}"`).sort()].join(" ")}>${html(n)}</>`
    : n.nodeType === 8 ? `<!--${n.data}-->` : n.data).join("");
  const props = { title: "<Title>", count: 0, lines: [line("a", 1), line("b", 25)], total: { amount: 35, currency: "USD" }, open: false };
  for (const open of [false, true]) {
    const from = { ...props, open }, root = await render(from, "parts");
    const changes = [];
    const observer = new MutationObserver((records) => changes.push(...records));
    observer.observe(root, { subtree: true, childList: true, attributes: true, characterData: true });
    activate(root);
    same("activation writes nothing in components", changes.concat(observer.takeRecords()).length, 0);
    observer.disconnect();
    let step = 0;
    const fresh = async () => {
      const other = await render(from, "parts");
      same(`components, open ${open}, step ${++step}`, html(root), html(other));
      other.parentNode.remove();
    };
    const set = async (to) => {
      root.dispatchEvent(new CustomEvent("weft-update", { detail: Object.assign(from, to) }));
      flush();
      await fresh();
    };
    await fresh();
    await set({ count: 2, open: !open });
    await set({ count: 3, lines: [line("c", -1), line("b", 2), line("a", 1)] });
    await set({ open, lines: [] });
    await set({ open: true, lines: [line("a", 4), line("d", 5)] });

    // Both copies of the content work.
    for (const button of root.querySelectorAll(".frame > button, .frame small > button")) button.click();
    flush();
    from.count += 2;
    await fresh();
    const row = root.querySelector("[data-k=d]");
    row.querySelector("button").click();
    flush();
    same("a row's state reaches its component", [row.querySelector("strong")?.textContent, row.nextElementSibling?.textContent], ["EUR 10", "d is picked"]);
    deactivate(root);
    root.parentNode.remove();
  }
}

// Go functions in the browser: the same nodes as a fresh render, which runs Go.
async function checkShared() {
  const line = (id, amount) => ({ id, price: { amount, currency: "EUR" } });
  const from = { query: "", lines: [line("Zoë", 105), line("İpek", 33), line(" none ", -7), line("ZOË 2", 1999)], rate: 0.1, limit: 3 };
  const root = await render(from, "shared");
  activate(root);
  for (const to of [{}, { query: " zoË" }, { rate: 1.1 }, { query: "i" }, { query: "\u0085N" }, { rate: -0.07, query: "" }, { lines: [] }, { lines: [line("a", 5), line("A", 15)], query: "a", rate: 0.005 }]) {
    root.dispatchEvent(new CustomEvent("weft-update", { detail: Object.assign(from, to) }));
    flush();
    const other = await render(from, "shared");
    same("shared functions with " + JSON.stringify(to), root.innerHTML, other.innerHTML);
    other.parentNode.remove();
  }
  deactivate(root);
  root.parentNode.remove();

  // Every character of the planes that have letters, many at a time.
  const { lower, space } = await (await fetch("/unicode")).json();
  const wrong = [];
  for (let start = 0; start < 0x20000; start += 256) {
    const chars = [];
    for (let c = start; c < start + 256; c++) if (c < 0xd800 || c >= 0xe000) chars.push(String.fromCodePoint(c));
    if (toLower(chars.join("")) === chars.map((s) => lower[s] ?? s).join("")) continue;
    wrong.push(...chars.filter((s) => toLower(s) !== (lower[s] ?? s)));
  }
  // Browsers can know letters that are newer than Go's tables.
  const known = await (await fetch("/unicode?known=" + encodeURIComponent(wrong.join("")))).text();
  same("letters that Go lowers in another way", known, "");
  const other = ["\ufeff", "\u200b", "\u180e", "\x1c", "\0", "x"];
  same("space", [space, other].map((list) => list.filter((s) => trimSpace(`${s}a${s}b${s}${s}`) === `a${s}b`).length), [space.length, 0]);
  same("only space", trimSpace(space.join("")), "");
}

// States that start as an empty list.
async function checkLists() {
  const root = await render({ groups: ["a", "b"] }, "lists");
  const seen = () => [root.querySelector("p").textContent, !!root.querySelector('em[data-empty=""]'), [...root.querySelectorAll('ul > li[data-added=""]')].map((el) => el.textContent)];
  const send = (name, detail) => {
    root.dispatchEvent(new CustomEvent(name, { detail }));
    flush();
  };
  same("empty list from the server", seen(), ["0", true, []]);
  activate(root);
  same("empty list", seen(), ["0", true, []]);
  send("weft-add", { id: "1", label: "one" });
  send("weft-add", { id: "2", label: "two" });
  same("two rows", seen(), ["2", false, ["one", "two"]]);
  send("weft-clear");
  same("empty again", seen(), ["0", true, []]);
  const buttons = [...root.querySelectorAll("button")];
  buttons[1].click();
  buttons[1].click();
  flush();
  same("lists of rows", buttons.map((el) => el.textContent), ["a: 0", "b: 2"]);
  deactivate(root);
  root.parentNode.remove();
}

// For fields_test.go to type in.
globalThis.open = async () => activate(await render(base));

checkAll().then(checkGroups).then(checkParts).then(checkShared).then(checkLists).catch((error) => failures.push(String(error.stack))).then(() => {
  const answer = document.createElement("pre");
  answer.id = "answers";
  answer.textContent = failures.length ? failures.join("\n") : "all passed";
  document.body.append(answer);
});
