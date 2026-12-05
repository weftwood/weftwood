import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

let rt;
const tick = () => new Promise((r) => setTimeout(r, 0));

before(async () => {
  GlobalRegistrator.register({ url: "http://localhost/" });
  rt = await import("../src/index.js");
});
after(() => GlobalRegistrator.unregister());

test("signals: effects rerun on change, computed is lazy and cached", async () => {
  const { signal, computed, effect } = rt;
  const a = signal(1);
  let runs = 0;
  const double = computed(() => (runs++, a() * 2));
  let seen;
  effect(() => (seen = double()));
  assert.equal(seen, 2);
  a.set(5);
  await tick();
  assert.equal(seen, 10);
  assert.equal(runs, 2);
  a.set(5); // same value: no rerun
  await tick();
  assert.equal(runs, 2);
});

test("islands: activate over Go-rendered DOM without replacing nodes", async () => {
  const { island, start, signal, effect } = rt;
  document.body.innerHTML =
    '<div data-island="C1" data-state=\'{"start":3}\'><button>+</button><output>3</output></div>' +
    '<div data-island="C1" data-on="interaction" data-state=\'{"start":10}\'><button>+</button><output>10</output></div>';
  island("C1", (root, s) => {
    const n = signal(s.start);
    const out = root.querySelector("output");
    root.querySelector("button").addEventListener("click", () => n.update((x) => x + 1));
    effect(() => (out.textContent = String(n())));
  });
  const [eager, lazy] = document.querySelectorAll("[data-island]");
  const out = eager.querySelector("output");
  start(document);
  eager.querySelector("button").click();
  await tick();
  assert.equal(out.textContent, "4");
  assert.equal(eager.querySelector("output"), out, "node identity preserved");

  assert.equal(rt.isActive(lazy), false, "interaction island inert before first event");
  lazy.querySelector("button").click();
  await tick();
  await tick();
  assert.equal(rt.isActive(lazy), true);
  assert.equal(lazy.querySelector("output").textContent, "11", "first click replayed, not lost");
});

test("lists: adopt server rows, reorder with moves, fuzz against a model", async () => {
  const { signal, list, tpl, effect } = rt;
  document.body.innerHTML = '<ul><li data-k="1">t1</li><li data-k="2">t2</li><li data-k="3">t3</li></ul>';
  const ul = document.querySelector("ul");
  const server = [...ul.children];
  const row = tpl("<li></li>");
  const items = signal([1, 2, 3].map((id) => ({ id })));
  list(ul, items, (t) => t.id, (item, existing) => {
    const li = existing || row();
    effect(() => (li.textContent = "t" + item().id));
    return li;
  });
  await tick();
  assert.deepEqual([...ul.children], server, "server rows adopted");

  items.set([3, 2, 1].map((id) => ({ id })));
  await tick();
  assert.deepEqual([...ul.children], [...server].reverse(), "reverse moves existing nodes");

  let seed = 7;
  const rand = () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
  for (let round = 0; round < 500; round++) {
    const ids = [...new Set(Array.from({ length: Math.floor(rand() * 12) }, () => 1 + Math.floor(rand() * 20)))];
    items.set(ids.map((id) => ({ id })));
    await tick();
    assert.deepEqual(
      [...ul.children].map((n) => n.textContent),
      ids.map((i) => "t" + i),
      `round ${round}`,
    );
  }
});

test("lists: duplicate keys are rejected", async () => {
  const { signal, list, tpl } = rt;
  document.body.innerHTML = "<ul></ul>";
  const row = tpl("<li></li>");
  assert.throws(
    () => list(document.querySelector("ul"), signal([{ id: 1 }, { id: 1 }]), (t) => t.id, (_, n) => n || row()),
    /duplicate list key/,
  );
});
