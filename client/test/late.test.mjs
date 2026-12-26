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
    '<main><!--w:a:abc-1--><div data-island="PendingIsland">loading</div><!--/w:a:abc-1--></main>' +
    '<template data-weft-late="abc-1"><div data-island="LateIsland">done</div></template>' +
    '<weft-late for="abc-1"></weft-late>';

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
  assert.equal(document.querySelector("template[data-weft-late]"), null, "template removed");
  assert.equal(document.querySelector("weft-late"), null, "marker removed");
  assert.equal(document.documentElement.hasAttribute("data-weft-late"), false);
});

test("weft-late handles table rows and missing placeholders cleanly", async () => {
  late.startLate();
  document.body.innerHTML =
    "<table><tbody><!--w:a:t-1--><tr><td>Loading</td></tr><!--/w:a:t-1--></tbody></table>";

  const tpl = document.createElement("template");
  tpl.setAttribute("data-weft-late", "t-1");
  tpl.innerHTML = "<tr><td>Row A</td></tr><tr><td>Row B</td></tr>";
  const marker = document.createElement("weft-late");
  marker.setAttribute("for", "t-1");
  document.body.append(tpl, marker);

  const cells = [...document.querySelectorAll("tbody td")].map((td) => td.textContent);
  assert.deepEqual(cells, ["Row A", "Row B"]);

  // Missing placeholder (e.g. navigated away) removes both template and marker.
  const strayTpl = document.createElement("template");
  strayTpl.setAttribute("data-weft-late", "gone-9");
  strayTpl.innerHTML = "<p>stray</p>";
  const strayMarker = document.createElement("weft-late");
  strayMarker.setAttribute("for", "gone-9");
  document.body.append(strayTpl, strayMarker);

  assert.equal(document.querySelector("template[data-weft-late]"), null);
  assert.equal(document.querySelector("weft-late"), null);
  assert.equal(document.body.textContent.includes("stray"), false);
});

test("weft-late empty template removes pending markup cleanly", () => {
  late.startLate();
  document.body.innerHTML = "<div><!--w:a:empty-1--><p>Waiting</p><!--/w:a:empty-1--></div>";
  const tpl = document.createElement("template");
  tpl.setAttribute("data-weft-late", "empty-1");
  const marker = document.createElement("weft-late");
  marker.setAttribute("for", "empty-1");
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
        '<div id="a"><!--w:a:p1-1--><p>pending-a</p><!--/w:a:p1-1--></div>' +
        '<div id="b"><!--w:a:p1-2--><p>pending-b</p><!--/w:a:p1-2--></div>' +
        '<weft-late shell></weft-late><weft-late><svg width="0" height="0"><text>\u200b</text></svg></weft-late>',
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
      '<template data-weft-late="p1-2">' +
        '<span data-island="NavLate">ready-b</span>' +
        '<em id="nested"><!--w:a:p1-3-->nested-pending<!--/w:a:p1-3--></em>' +
        '</template><weft-late for="p1-2"></weft-late>',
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
      '<template data-weft-late="p1-1"><p>ready-a</p></template><weft-late for="p1-1"></weft-late>' +
        '<template data-weft-late="p1-3">nested-ready</template><weft-late for="p1-3"></weft-late>' +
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
    ctrl.enqueue(enc.encode("<html><head></head><body><!--w:a:f-1--><p>still-loading</p><!--/w:a:f-1--><weft-late shell></weft-late>"));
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
    ctrl.enqueue(enc.encode("<html><head></head><body><!--w:a:f-2--><p>truncated</p><!--/w:a:f-2--><weft-late shell></weft-late>"));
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
    ctrl.enqueue(enc.encode("<html><head></head><body><!--w:a:f-3--><p>pending</p><!--/w:a:f-3--><weft-late shell></weft-late>"));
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
  document.body.innerHTML = "<div><!--w:a:def-1--><p>loading</p><!--/w:a:def-1--></div>";
  const tpl = document.createElement("template");
  tpl.setAttribute("data-weft-late", "def-1");
  tpl.innerHTML = '<section data-island="DelayedDef">late</section>';
  const marker = document.createElement("weft-late");
  marker.setAttribute("for", "def-1");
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
