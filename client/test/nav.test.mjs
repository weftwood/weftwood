import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

const HASH = "0123456789abcdef";

function pageHTML(title, navAttrs, mainHTML) {
  const mark = (k) => (navAttrs[k] ? ` aria-current="${navAttrs[k]}"` : "");
  return `<!doctype html><html><head><title>${title}</title><meta name="weft-build" content="b1"></head><body>` +
    `<header><nav>` +
    `<a data-weft-current="section" href="/docs"${mark("docs")}>Docs</a>` +
    `<a data-weft-current="" href="/benchmarks"${mark("bench")}>Benchmarks</a>` +
    `<a data-weft-current="" href="https://other.example/docs">Ext</a>` +
    `</nav></header>` +
    `<main><!--w:l:root:${HASH}-->${mainHTML}<!--/w:l:root--></main>` +
    `</body></html>`;
}

let listeners = [], responses = new Map(), currentIndex = 0, entries = [];

before(async () => {
  GlobalRegistrator.register({ url: "http://localhost/docs" });
  globalThis.reportError = (e) => { throw e; };
  globalThis.scrollTo = () => {};
  globalThis.CSSStyleSheet = class { replaceSync() {} };
  Object.defineProperty(document, "adoptedStyleSheets", { value: [], writable: true });
  // Happy DOM does not expose Document.parseHTMLUnsafe yet.
  Document.parseHTMLUnsafe = (html) => new DOMParser().parseFromString(html, "text/html");
  globalThis.NavigateEvent = class { get sourceElement() { return null; } };
  entries = [
    { index: 0, url: "http://localhost/docs", getState: () => ({}) },
    { index: 1, url: "http://localhost/docs/routing", getState: () => ({}) },
    { index: 2, url: "http://localhost/benchmarks", getState: () => ({}) },
    { index: 3, url: "http://localhost/missing", getState: () => ({}) },
  ];
  globalThis.navigation = {
    get currentEntry() { return entries[currentIndex]; },
    updateCurrentEntry() {},
    addEventListener(type, fn) { if (type === "navigate") listeners.push(fn); },
  };
  globalThis.fetch = async (url) => {
    const key = new URL(url, location.href).pathname;
    const item = responses.get(key);
    assert.ok(item, `unexpected fetch for ${key}`);
    return {
      ok: item.status >= 200 && item.status < 300,
      status: item.status,
      url: "http://localhost" + key,
      redirected: false,
      headers: new Headers({ "content-type": "text/html; charset=utf-8" }),
      text: async () => item.html,
    };
  };

  document.head.innerHTML = `<title>Docs</title><meta name="weft-build" content="b1">`;
  document.body.innerHTML =
    `<header><nav>` +
    `<a data-weft-current="section" href="/docs" aria-current="page">Docs</a>` +
    `<a data-weft-current="" href="/benchmarks">Benchmarks</a>` +
    `<a data-weft-current="" href="https://other.example/docs">Ext</a>` +
    `</nav></header>` +
    `<main><!--w:l:root:${HASH}--><h1>Docs</h1><!--/w:l:root--></main>`;

  const nav = await import("../src/nav.js");
  nav.startNav();
});

after(() => GlobalRegistrator.unregister());

async function navigateTo(index, navigationType = "push") {
  const dst = entries[index];
  const ac = new AbortController();
  let run;
  const ev = {
    destination: dst,
    signal: ac.signal,
    navigationType,
    canIntercept: true,
    hashChange: false,
    downloadRequest: null,
    sourceElement: null,
    formData: null,
    intercept({ handler }) { run = handler; },
  };
  for (const fn of listeners) fn(ev);
  assert.ok(run, "navigation was not intercepted");
  currentIndex = index;
  await run();
}

test("keeps layout DOM node while moving aria-current across pages, Back, Forward, and 404", async () => {
  responses.set("/docs", { status: 200, html: pageHTML("Docs", { docs: "page" }, "<h1>Docs</h1>") });
  responses.set("/docs/routing", { status: 200, html: pageHTML("Routing", { docs: "true" }, "<h1>Routing</h1>") });
  responses.set("/benchmarks", { status: 200, html: pageHTML("Benchmarks", { bench: "page" }, "<h1>Benchmarks</h1>") });
  responses.set("/missing", { status: 404, html: pageHTML("Not Found", {}, "<h1>404</h1>") });

  const header = document.querySelector("header");
  const docs = document.querySelector('a[href="/docs"]');
  const bench = document.querySelector('a[href="/benchmarks"]');

  // Start on /docs
  assert.equal(docs.getAttribute("aria-current"), "page");
  assert.equal(bench.getAttribute("aria-current"), null);

  // Navigate to /docs/routing -> section becomes "true", layout kept
  await navigateTo(1, "push");
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), "true");
  assert.equal(bench.getAttribute("aria-current"), null);

  // Navigate to /benchmarks -> /docs cleared, /benchmarks becomes "page", layout kept
  await navigateTo(2, "push");
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), null);
  assert.equal(bench.getAttribute("aria-current"), "page");

  // Back to /docs/routing -> /docs becomes "true" again, layout kept
  await navigateTo(1, "traverse");
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), "true");
  assert.equal(bench.getAttribute("aria-current"), null);

  // Forward to /benchmarks -> /benchmarks becomes "page" again, layout kept
  await navigateTo(2, "traverse");
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), null);
  assert.equal(bench.getAttribute("aria-current"), "page");

  // Navigate to 404 -> all aria-current attributes cleared, layout kept
  await navigateTo(3, "push");
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), null);
  assert.equal(bench.getAttribute("aria-current"), null);

  // Back to /docs -> /docs becomes "page" again
  await navigateTo(0, "traverse");
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), "page");
  assert.equal(bench.getAttribute("aria-current"), null);

  // 422 form re-render on /docs keeps aria-current="page" and keeps the layout
  responses.set("/docs", { status: 422, html: pageHTML("Docs", { docs: "page" }, `<form><input aria-invalid="true"></form>`) });
  const fd = new FormData();
  fd.set("x", "1");
  const ac = new AbortController();
  let run422;
  const ev422 = {
    destination: entries[0],
    signal: ac.signal,
    navigationType: "push",
    canIntercept: true,
    hashChange: false,
    downloadRequest: null,
    sourceElement: null,
    formData: fd,
    intercept({ handler }) { run422 = handler; },
  };
  for (const fn of listeners) fn(ev422);
  assert.ok(run422, "422 form navigation was not intercepted");
  await run422();
  assert.equal(document.querySelector("header"), header);
  assert.equal(docs.getAttribute("aria-current"), "page");
  assert.equal(bench.getAttribute("aria-current"), null);

  // A form with a row more or less (200) focuses [autofocus]
  responses.set("/docs", { status: 200, html: pageHTML("Docs", { docs: "page" }, `<form><input name="lines.0.name"><input name="lines.1.name" autofocus></form>`) });
  let runRow;
  const evRow = {
    destination: entries[0],
    signal: new AbortController().signal,
    navigationType: "push",
    canIntercept: true,
    hashChange: false,
    downloadRequest: null,
    sourceElement: null,
    formData: fd,
    intercept({ handler }) { runRow = handler; },
  };
  for (const fn of listeners) fn(evRow);
  assert.ok(runRow, "row navigation was not intercepted");
  await runRow();
  assert.equal(document.activeElement?.getAttribute("name"), "lines.1.name");
});

// Sends form as onSubmit's caller would, and answers with status and mainHTML.
async function send(form, status, mainHTML) {
  responses.set("/docs", { status, html: pageHTML("Docs", { docs: "page" }, mainHTML) });
  let run;
  for (const fn of listeners) fn({
    destination: entries[0], signal: new AbortController().signal, navigationType: "push", canIntercept: true,
    hashChange: false, downloadRequest: null, sourceElement: form.querySelector("button"), formData: new FormData(),
    intercept({ handler }) { run = handler; },
  });
  await run();
  return document.activeElement.id;
}

test("after a form is shown again, the focus is in the form that was sent", async () => {
  const main = document.querySelector("main");
  const other = `<p role="alert">Other</p><form method="post" action="/docs?action=pay"><input id="other" autofocus></form>`;
  const toast = `<dialog open><form method="dialog"><button id="toast" autofocus></button></form></dialog>`;
  const form = (id, inner, attrs = 'action="/docs"') => `<form method="post" ${attrs}><input type="hidden" name="id"><input id="${id}" ${inner}><button></button></form>`;
  const bad = 'aria-invalid="true"';
  const show = (html) => {
    const range = document.createRange();
    main.querySelectorAll(":scope > *").forEach((e) => e.remove());
    main.lastChild.before(range.createContextualFragment(html));
  };
  for (const [name, status, before, after, want] of [
    ["errors", 422, other + form("a", ""), toast + other + form("a", bad), "a"],
    ["a new row", 200, other + form("a", ""), toast + other + form("a", "autofocus"), "a"],
    ["the second of two forms with the same address", 422, form("a", "") + form("b", ""), form("a", "autofocus") + form("b", bad), "b"],
    ["a form without an address", 422, form("a", "", ""), toast + form("a", bad, ""), "a"],
    ["a form with an id in a new place", 422, form("a", "", 'action="/docs" id="f"'), form("b", bad) + form("a", bad, 'action="/docs" id="f"'), "a"],
    ["a form that has another address now", 422, form("a", ""), form("a", bad, 'action="/docs?x=1"'), "a"],
  ]) {
    show(before);
    const forms = main.querySelectorAll("form");
    assert.equal(await send(forms[forms.length - 1], status, after), want, name);
  }

  // Another page, such as an error page, gets the focus at its heading, as after a link.
  for (const status of [403, 404, 500]) {
    show(other + form("a", ""));
    assert.equal(await send(main.querySelector("form"), status, `<p role="alert">Sorry</p><h1 id="title">Error</h1>`), "title", String(status));
  }
});
