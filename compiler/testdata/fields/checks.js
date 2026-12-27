// Runs in a page of fields_test.go, in Chrome and in webtest's browser.
import { activate, deactivate, flush } from "@weftwood/runtime";
import "./fields_weft.client.ts";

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

async function render(props) {
  const holder = document.createElement("div");
  holder.innerHTML = await (await fetch("/fresh?props=" + encodeURIComponent(JSON.stringify(props)))).text();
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

// For fields_test.go to type in.
globalThis.open = async () => activate(await render(base));

checkAll().catch((error) => failures.push(String(error.stack))).then(() => {
  const answer = document.createElement("pre");
  answer.id = "answers";
  answer.textContent = failures.length ? failures.join("\n") : "all passed";
  document.body.append(answer);
});
