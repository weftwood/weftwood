import { test, before, after, beforeEach } from "node:test";
import assert from "node:assert/strict";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

let rt, late;
const tick = () => new Promise((r) => setTimeout(r, 0));

before(async () => {
  GlobalRegistrator.register({ url: "http://localhost/" });
  if (!Document.parseHTMLUnsafe) {
    Document.parseHTMLUnsafe = (html) => new DOMParser().parseFromString(html, "text/html");
  }
  rt = await import("../src/index.js");
  late = await import("../src/late.js");
});

after(() => GlobalRegistrator.unregister());

beforeEach(() => {
  document.documentElement.removeAttribute("data-weft-late");
  document.head.innerHTML = "";
  document.body.innerHTML = "";
});

test("weft-late swaps placeholders, deactivates pending islands, activates late islands", async () => {
  let cleaned = 0;
  let lateMounted = 0;
  rt.island("PendingIsland", () => {
    rt.onCleanup(() => cleaned++);
  });
  rt.island("LateIsland", (root) => {
    lateMounted++;
    root.dataset.mounted = "1";
  });

  document.body.innerHTML =
    '<main><!--?start name="w:abc-1-"--><div data-island="PendingIsland">loading</div><!--?end name="w:abc-1-"--></main>' +
    '<weft-late for="w:abc-1-"></weft-late><template for="w:abc-1-"><div data-island="LateIsland">done</div></template>' +
    '<weft-late for="w:abc-1-"></weft-late>';

  rt.start(document);
  // PendingIsland is active before late defines/upgrades.
  const pendingEl = document.querySelector('[data-island="PendingIsland"]');
  assert.equal(rt.isActive(pendingEl), true);

  late.startLate();
  await tick();

  assert.equal(cleaned, 1, "pending island deactivated");
  assert.equal(lateMounted, 1, "late island activated");
  assert.equal(document.querySelector('[data-island="PendingIsland"]'), null);
  assert.equal(document.querySelector('[data-island="LateIsland"]').dataset.mounted, "1");
  assert.equal(document.querySelector("template[for]"), null, "template removed");
  assert.equal(document.querySelector("weft-late"), null, "marker removed");
  assert.equal(document.documentElement.hasAttribute("data-weft-late"), false);
});

test("weft-late handles table rows and missing placeholders cleanly", async () => {
  late.startLate();
  document.body.innerHTML =
    '<table><tbody><!--?start name="w:t-1-"--><tr><td>Loading</td></tr><!--?end name="w:t-1-"--></tbody></table>';

  const tpl = document.createElement("template");
  tpl.setAttribute("for", "w:t-1-");
  tpl.innerHTML = "<tr><td>Row A</td></tr><tr><td>Row B</td></tr>";
  const marker = document.createElement("weft-late");
  marker.setAttribute("for", "w:t-1-");
  document.body.append(tpl, marker);

  const cells = [...document.querySelectorAll("tbody td")].map((td) => td.textContent);
  assert.deepEqual(cells, ["Row A", "Row B"]);

  // Missing placeholder (e.g. navigated away) removes both template and marker.
  const strayTpl = document.createElement("template");
  strayTpl.setAttribute("for", "w:gone-9-");
  strayTpl.innerHTML = "<p>stray</p>";
  const strayMarker = document.createElement("weft-late");
  strayMarker.setAttribute("for", "w:gone-9-");
  document.body.append(strayTpl, strayMarker);

  assert.equal(document.querySelector("template[for]"), null);
  assert.equal(document.querySelector("weft-late"), null);
  assert.equal(document.body.textContent.includes("stray"), false);
});

test("weft-late empty template removes pending markup cleanly", () => {
  late.startLate();
  document.body.innerHTML = '<div><!--?start name="w:empty-1-"--><p>Waiting</p><!--?end name="w:empty-1-"--></div>';
  const tpl = document.createElement("template");
  tpl.setAttribute("for", "w:empty-1-");
  const marker = document.createElement("weft-late");
  marker.setAttribute("for", "w:empty-1-");
  document.body.append(tpl, marker);
  assert.equal(document.querySelector("div").innerHTML, "");
});

test("readShell resolves at shell marker, streams chunks out of order, and handles nested await", async () => {
  let lateCount = 0;
  rt.island("NavLate", () => {
    lateCount++;
  });

  const enc = new TextEncoder();
  let controller;
  const stream = new ReadableStream({
    start(c) {
      controller = c;
    },
  });
  const res = new Response(stream, { headers: { "Content-Type": "text/html", "Weft-Late": "1" } });

  controller.enqueue(
    enc.encode(
      '<!doctype html><html><head><title>Stream</title></head><body>' +
        '<h1>Shell</h1>' +
        '<div id="a"><!--?start name="w:p1-1-"--><p>pending-a</p><!--?end name="w:p1-1-"--></div>' +
        '<div id="b"><!--?start name="w:p1-2-"--><p>pending-b</p><!--?end name="w:p1-2-"--></div>' +
        '<weft-late shell><svg width="0" height="0"><text>\u200b</text></svg></weft-late>',
    ),
  );

  // readShell must resolve immediately once shell arrives, while stream is still open!
  const [doc, pump] = await late.readShell(res);
  assert.equal(doc.title, "Stream");
  assert.equal(typeof pump, "function");

  // Paint shell into live document as nav.js does.
  document.body.replaceChildren(...[...doc.body.childNodes].map((n) => document.adoptNode(n)));
  const ac = new AbortController();
  const done = pump(ac.signal);

  assert.equal(document.querySelector("#a").textContent, "pending-a");
  assert.equal(document.querySelector("#b").textContent, "pending-b");

  // Second section arrives first, with an island and a nested await placeholder.
  controller.enqueue(
    enc.encode(
      '<weft-late for="w:p1-2-"></weft-late><template for="w:p1-2-">' +
        '<span data-island="NavLate">ready-b</span>' +
        '<em id="nested"><!--?start name="w:p1-3-"-->nested-pending<!--?end name="w:p1-3-"--></em>' +
        '</template><weft-late for="w:p1-2-"></weft-late>',
    ),
  );
  await tick();
  await tick();
  assert.equal(document.querySelector("#b span").textContent, "ready-b");
  assert.equal(lateCount, 1);
  assert.equal(document.querySelector("#nested").textContent, "nested-pending");

  // First section and nested section arrive.
  controller.enqueue(
    enc.encode(
      '<weft-late for="w:p1-1-"></weft-late><template for="w:p1-1-"><p>ready-a</p></template><weft-late for="w:p1-1-"></weft-late>' +
        '<weft-late for="w:p1-3-"></weft-late><template for="w:p1-3-">nested-ready</template><weft-late for="w:p1-3-"></weft-late>' +
        "</body></html>",
    ),
  );
  controller.close();
  await done;

  assert.equal(document.querySelector("#a").textContent, "ready-a");
  assert.equal(document.querySelector("#nested").textContent, "nested-ready");
  assert.equal(document.documentElement.hasAttribute("data-weft-late"), false);
});

test("readShell marks html data-weft-late=failed on mid-stream break and does not on abort", async () => {
  const enc = new TextEncoder();

  // Case 1: stream errors midway -> data-weft-late="failed", pending markup kept.
  {
    let ctrl;
    const res = new Response(new ReadableStream({ start(c) { ctrl = c; } }));
    ctrl.enqueue(enc.encode('<html><head></head><body><!--?start name="w:f-1-"--><p>still-loading</p><!--?end name="w:f-1-"--><weft-late shell></weft-late>'));
    const [doc, pump] = await late.readShell(res);
    document.body.replaceChildren(...[...doc.body.childNodes].map((n) => document.adoptNode(n)));
    const ac = new AbortController();
    const done = pump(ac.signal);
    ctrl.error(new Error("connection reset"));
    await done;
    assert.equal(document.documentElement.getAttribute("data-weft-late"), "failed");
    assert.equal(document.body.textContent.trim(), "still-loading");
  }

  // Case 2: stream closes prematurely leaving a placeholder -> data-weft-late="failed".
  document.documentElement.removeAttribute("data-weft-late");
  {
    let ctrl;
    const res = new Response(new ReadableStream({ start(c) { ctrl = c; } }));
    ctrl.enqueue(enc.encode('<html><head></head><body><!--?start name="w:f-2-"--><p>truncated</p><!--?end name="w:f-2-"--><weft-late shell></weft-late>'));
    const [doc, pump] = await late.readShell(res);
    document.body.replaceChildren(...[...doc.body.childNodes].map((n) => document.adoptNode(n)));
    const ac = new AbortController();
    const done = pump(ac.signal);
    ctrl.close();
    await done;
    assert.equal(document.documentElement.getAttribute("data-weft-late"), "failed");
    assert.equal(document.body.textContent.trim(), "truncated");
  }

  // Case 3: aborted navigation -> cancels reader and does NOT set data-weft-late="failed".
  document.documentElement.removeAttribute("data-weft-late");
  {
    let ctrl;
    let canceled = false;
    const res = new Response(
      new ReadableStream({
        start(c) { ctrl = c; },
        cancel() { canceled = true; },
      }),
    );
    ctrl.enqueue(enc.encode('<html><head></head><body><!--?start name="w:f-3-"--><p>pending</p><!--?end name="w:f-3-"--><weft-late shell></weft-late>'));
    const [doc, pump] = await late.readShell(res);
    document.body.replaceChildren(...[...doc.body.childNodes].map((n) => document.adoptNode(n)));
    const ac = new AbortController();
    const done = pump(ac.signal);
    ac.abort();
    await done;
    await tick();
    assert.equal(canceled, true, "stream reader canceled on abort");
    assert.equal(document.documentElement.hasAttribute("data-weft-late"), false);
  }
});

test("late island activates when its definition registers after placement", async () => {
  late.startLate();
  document.body.innerHTML = '<div><!--?start name="w:def-1-"--><p>loading</p><!--?end name="w:def-1-"--></div>';
  const tpl = document.createElement("template");
  tpl.setAttribute("for", "w:def-1-");
  tpl.innerHTML = '<section data-island="DelayedDef">late</section>';
  const marker = document.createElement("weft-late");
  marker.setAttribute("for", "w:def-1-");
  document.body.append(tpl, marker);

  const el = document.querySelector('[data-island="DelayedDef"]');
  assert.ok(el);
  assert.equal(rt.isActive(el), false, "not active before module registers definition");

  // Simulate late-arriving module registering the island and shell boot finishing.
  let mounted = 0;
  rt.island("DelayedDef", () => { mounted++; });
  const shell = document.createElement("weft-late");
  shell.setAttribute("shell", "");
  document.body.append(shell);
  await tick();

  assert.equal(mounted, 1, "island activated once definition became available");
  assert.equal(rt.isActive(el), true);
});

const leaving = (id) => `<noscript for="${id}" title="/login?a=1&amp;b=%22"><meta http-equiv="refresh" content="0;url=/login?a=1&amp;b=%22"></noscript><weft-late for="${id}"></weft-late>`;
const went = async (run) => {
  const to = [], { replace } = location;
  location.replace = (url) => { to.push(url); };
  try { await run(to); } finally { location.replace = replace; }
  return to;
};

test("late work that redirects: the browser leaves once, before the response ends, and nothing failed", async () => {
  const to = await went(async (to) => {
    let ctrl;
    const res = new Response(new ReadableStream({ start(c) { ctrl = c; } }));
    const send = (s) => ctrl.enqueue(new TextEncoder().encode(s));
    send('<html><head></head><body><div><!--?start name="w:r-1-"-->pending<!--?end name="w:r-1-"--></div><weft-late shell></weft-late>');
    const [doc, pump] = await late.readShell(res);
    document.body.replaceChildren(...doc.body.childNodes);
    const done = pump(new AbortController().signal);
    const chunk = leaving("w:r-1-");
    send(chunk.slice(0, 60));
    await tick();
    assert.deepEqual(to, []);
    send(chunk.slice(60));
    await done; // the response is still open
  });
  assert.deepEqual(to, ["/login?a=1&b=%22"]);
  assert.equal(document.querySelector("div").textContent, "pending");
  assert.equal(document.documentElement.hasAttribute("data-weft-late"), false);
});

test("a redirect of a page that was left, or whose navigation was stopped, is not followed", async () => {
  const to = await went(async () => {
    late.startLate();
    document.body.innerHTML = '<p>another page <!--?start name="w:other-1-"-->pending<!--?end name="w:other-1-"--></p>';
    // Node by node, as from the parser: the noscript stands before the marker.
    const n = document.createElement("noscript");
    n.setAttribute("for", "w:r-1-");
    n.title = "/login";
    document.body.append(n);
    mark("w:r-1-");

    let ctrl;
    const res = new Response(new ReadableStream({ start(c) { ctrl = c; } }));
    ctrl.enqueue(new TextEncoder().encode("<html><body>" + "<weft-late shell></weft-late>"));
    const [, pump] = await late.readShell(res);
    const ac = new AbortController(), done = pump(ac.signal);
    ctrl.enqueue(new TextEncoder().encode(leaving("w:other-1-")));
    ac.abort();
    await done;
  });
  assert.deepEqual(to, []);
});

const mark = (id) => {
  const el = document.createElement("weft-late");
  el.setAttribute("for", id);
  document.body.append(el);
};
const section = (id, html) => {
  const t = document.createElement("template");
  t.setAttribute("for", id);
  t.innerHTML = html;
  document.body.append(t);
  return t;
};

test("a browser that places sections itself: islands stop before and start after", async () => {
  late.startLate();
  const log = [];
  rt.island("Old", () => { log.push("old"); rt.onCleanup(() => log.push("old stopped")); });
  rt.island("New", (el) => { log.push(el.textContent); });
  document.body.innerHTML = '<main><p data-island="Old">pending</p></main>';
  const main = document.querySelector("main");
  main.prepend(document.createProcessingInstruction("start", 'name="w:pi-1-"'));
  main.append(document.createProcessingInstruction("end", 'name="w:pi-1-"'));
  rt.start(document);
  assert.deepEqual(log, ["old"]);

  mark("w:pi-1-");
  assert.deepEqual(log, ["old", "old stopped"]);

  // Half of the section is here when the island's module starts.
  main.querySelector("p").remove();
  main.lastChild.before(Object.assign(document.createElement("div"), { textContent: "half" }));
  main.querySelector("div").dataset.island = "New";
  rt.start(document);
  main.querySelector("div").click();
  await tick();
  assert.deepEqual(log, ["old", "old stopped"], "an incomplete island must not start");

  main.querySelector("div").textContent = "whole";
  main.firstChild.remove();
  main.lastChild.remove();
  mark("w:pi-1-");
  assert.deepEqual(log, ["old", "old stopped", "whole"]);
  assert.equal(document.documentElement.attributes.length, 0);
});

test("the first marker does not use a template that is still arriving", () => {
  document.body.innerHTML = '<div><!--?start name="w:half-1-"-->pending<!--?end name="w:half-1-"--></div>' +
    '<template for="w:half-1-"><p>half</p></template>';
  late.startLate();
  // The module starts when both are here, so the template comes first.
  const first = document.createElement("weft-late");
  first.setAttribute("for", "w:half-1-");
  document.querySelector("template").before(first);
  assert.equal(document.querySelector("div").textContent, "pending");
  assert.equal(document.documentElement.hasAttribute("data-weft-hold"), false, "nothing to wait for here");
  document.querySelector("template").innerHTML += "<p>whole</p>";
  mark("w:half-1-");
  assert.equal(document.querySelector("div").innerHTML, "<p>half</p><p>whole</p>");
});

test("only the islands of the replaced section stop, and ids are compared whole", () => {
  late.startLate();
  const stopped = [];
  for (const name of ["Around", "Ten", "One", "After"]) rt.island(name, () => { rt.onCleanup(() => stopped.push(name)); });
  document.body.innerHTML = '<div data-island="Around"><!--?start name="w:n-10-"--><b data-island="Ten"></b><!--?end name="w:n-10-"-->' +
    '<!--?start name="w:n-1-"--><i data-island="One"></i><!--?end name="w:n-1-"--><u data-island="After"></u></div>';
  rt.start(document);
  section("w:n-1-", "one");
  mark("w:n-1-");
  assert.deepEqual(stopped, ["One"]);
  assert.equal(document.querySelector("b") !== null && document.querySelector("i") === null, true);
});
