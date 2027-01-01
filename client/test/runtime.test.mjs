import { test, before, after } from "node:test";
import { registerHooks } from "node:module";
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

test("ownership: re-running an effect disposes its nested effects and callbacks", async () => {
  const { root, effect, signal, onCleanup } = rt;
  const outer = signal(1);
  const inner = signal("a");
  const log = [];
  const dispose = root((dispose) => {
    onCleanup(() => log.push("root cleanup"));
    effect(() => {
      const n = outer();
      onCleanup(() => log.push("outer cleanup " + n));
      effect(() => {
        log.push(n + inner());
        onCleanup(() => log.push("inner cleanup " + n));
      });
    });
    return dispose;
  });

  outer.set(2);
  inner.set("b");
  await tick();
  assert.deepEqual(log, ["1a", "inner cleanup 1", "outer cleanup 1", "2b"]);
  inner.set("c");
  dispose();
  dispose();
  await tick();
  assert.deepEqual(log.slice(4), ["inner cleanup 2", "outer cleanup 2", "root cleanup"]);
});

test("ownership: removed rows stop reacting and release their listeners", async () => {
  const { list, signal, effect, onCleanup } = rt;
  document.body.innerHTML = '<ul><li data-k="1"></li></ul>';
  const ul = document.querySelector("ul");
  const items = signal([1, 2]);
  const value = signal("a");
  const cleaned = [];
  const seen = [];
  const clicks = [];
  const dispose = list(ul, items, (n) => n, (item, existing) => {
    const el = existing || document.createElement("li");
    const id = item();
    const click = () => clicks.push(id);
    el.addEventListener("click", click);
    onCleanup(() => {
      el.removeEventListener("click", click);
      cleaned.push(id);
    });
    effect(() => seen.push(id + value()));
    return el;
  });
  const removed = ul.firstElementChild;
  items.set([2]);
  value.set("b");
  await tick();
  removed.click();
  ul.firstElementChild.click();
  assert.deepEqual(seen, ["1a", "2a", "2b"]);
  assert.deepEqual(clicks, [2]);
  assert.deepEqual(cleaned, [1]);
  dispose();
  assert.deepEqual(cleaned, [1, 2]);
});

test("ownership: deactivation cleans up an island and allows reactivation", async () => {
  const { activate, deactivate, isActive, island, signal, effect, onCleanup } = rt;
  const value = signal(1);
  const el = document.createElement("output");
  el.dataset.island = "Disposable";
  let cleanups = 0;
  island("Disposable", (node) => {
    effect(() => (node.textContent = value()));
    onCleanup(() => cleanups++);
  });
  activate(el);
  deactivate(el);
  assert.equal(isActive(el), false);
  assert.equal(cleanups, 1);
  value.set(2);
  await tick();
  assert.equal(el.textContent, "1");
  activate(el);
  assert.equal(el.textContent, "2");
  deactivate(el);
  assert.equal(cleanups, 2);
});

const runtimeURL = new URL("../src/index.js", import.meta.url).href;

// Resolve same-origin browser URLs to real ESM test modules in Node.
function moduleHook(t, filename, source) {
  const requests = [];
  const hook = registerHooks({
    resolve(specifier, context, next) {
      const url = new URL(specifier, context.parentURL);
      if (url.pathname !== "/assets/" + filename) return next(specifier, context);
      requests.push(url.href);
      const js = source(url);
      return { url: "data:text/javascript," + encodeURIComponent(js), shortCircuit: true };
    },
  });
  t.after(() => hook.deregister());
  return requests;
}

const eventually = async (predicate) => {
  for (let i = 0; i < 100 && !predicate(); i++) await tick();
  assert.ok(predicate(), "condition did not become true");
};

test("lazy islands import once, dedupe across elements and replay captured clicks in order", async (t) => {
  let release;
  globalThis.testIslandGate = new Promise((resolve) => (release = resolve));
  t.after(() => delete globalThis.testIslandGate);
  const requests = moduleHook(t, "shared.js", () => `
    import { island } from ${JSON.stringify(runtimeURL)};
    await globalThis.testIslandGate;
    island("Shared", (el, { start }) => {
      el.dataset.seen = start;
      el.addEventListener("click", (event) => el.dataset.seen += event.target.textContent);
    });
  `);
  document.body.innerHTML = Array.from({ length: 2 }, () =>
    '<div data-island="Shared" data-on="interaction" data-module="/assets/shared.js" data-state=\'{"start":"seen:"}\'>' +
      '<button type="button">a</button><button type="button">b</button></div>').join("");
  const [first, second] = document.body.children;
  rt.start();
  await tick();
  assert.deepEqual(requests, []);
  first.children[1].click();
  first.children[0].click();
  second.children[0].click();
  await eventually(() => requests.length > 0);
  assert.equal(rt.isActive(first), false);
  assert.equal(requests.length, 1);
  release();
  await eventually(() => rt.isActive(first) && rt.isActive(second));
  assert.equal(first.dataset.seen, "seen:ba");
  assert.equal(second.dataset.seen, "seen:a");
  assert.equal(requests.length, 1);
  second.children[1].click();
  assert.equal(second.dataset.seen, "seen:ab");
});

test("lazy import failure reports once, preserves SSR and drops events before retry", async (t) => {
  const requests = moduleHook(t, "retry.js", (url) => url.search
    ? `import { island } from ${JSON.stringify(runtimeURL)};
       island("Retry", (el) => el.addEventListener("click", () => el.dataset.clicks++));`
    : 'throw new Error("test module failure");');
  document.body.innerHTML = '<div data-island="Retry" data-on="interaction" data-module="/assets/retry.js" data-clicks="0">' +
    '<button type="button">SSR</button></div>';
  const el = document.body.firstElementChild;
  const button = el.firstElementChild;
  const errors = [];
  el.addEventListener("weftwood:island-error", (event) => errors.push(event.detail.message));
  rt.start();
  button.click();
  button.click();
  await eventually(() => errors.length > 0);
  assert.deepEqual(errors, ["test module failure"]);
  assert.equal(rt.isActive(el), false);
  assert.equal(el.firstElementChild, button);
  assert.equal(el.textContent, "SSR");
  button.click();
  await eventually(() => rt.isActive(el));
  assert.equal(el.dataset.clicks, "1");
  assert.deepEqual(requests, ["http://localhost/assets/retry.js", "http://localhost/assets/retry.js?_weft_retry=1"]);
});

test("lazy text fields keep native events and setup sees the live value and focus", async (t) => {
  let release;
  globalThis.testInputGate = new Promise((resolve) => (release = resolve));
  t.after(() => delete globalThis.testInputGate);
  const requests = moduleHook(t, "input.js", () => `
    import { island } from ${JSON.stringify(runtimeURL)};
    await globalThis.testInputGate;
    island("NativeInput", (el) => {
      const field = el.querySelector("input");
      el.dataset.value = field.value;
      el.dataset.focused = String(document.activeElement === field);
    });
  `);
  document.body.innerHTML = '<form data-island="NativeInput" data-on="interaction" data-module="/assets/input.js">' +
    '<input value="a"><button type="submit">Submit</button></form>';
  const el = document.body.firstElementChild;
  const [field, submit] = el.children;
  const received = [];
  const events = ["pointerdown", "focusin", "keydown", "beforeinput", "input", "click", "submit"];
  for (const type of events) el.addEventListener(type, (event) => received.push([type, event.defaultPrevented]));
  rt.start();
  field.dispatchEvent(new Event("pointerdown", { bubbles: true, cancelable: true }));
  field.focus();
  field.dispatchEvent(new KeyboardEvent("keydown", { key: "b", bubbles: true, cancelable: true }));
  field.dispatchEvent(new InputEvent("beforeinput", { data: "b", bubbles: true, cancelable: true }));
  field.value = "ab"; // Happy DOM does not implement the browser's native text editing.
  field.dispatchEvent(new InputEvent("input", { data: "b", bubbles: true }));
  submit.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  await eventually(() => requests.length > 0);
  assert.equal(rt.isActive(el), false);
  release();
  await eventually(() => rt.isActive(el));
  assert.deepEqual(received, events.map((type) => [type, false]));
  assert.equal(el.dataset.value, "ab");
  assert.equal(el.dataset.focused, "true");
});

test("a lazy island gets one input and one change of the fields that a person changed", async () => {
  let release, log = [], fail = 1;
  const gate = new Promise((resolve) => (release = resolve));
  rt.lazy(() => gate.then(() => {
    if (fail--) throw new Error("offline");
    rt.island("Edited", (el) => {
      el.querySelector("[name=row]")?.remove(); // the setup can remove a field
      for (const t of ["input", "change", "click"]) el.addEventListener(t, (e) => log.push(t + " " + e.target.name));
    });
  }), "Edited");
  document.body.innerHTML = '<div data-island="Edited" data-on="interaction"><input name="a"><input name="row"><input name="gone">' +
    '<input type="radio" name="r" id="r1"><input type="radio" name="r" id="r2"><button type="button" name="go">Go</button></div>';
  const el = document.body.firstElementChild, $ = (s) => el.querySelector(s);
  const person = (field, ...types) => {
    for (const type of types) {
      const ev = new Event(type, { bubbles: true });
      Object.defineProperty(ev, "isTrusted", { value: true });
      field.dispatchEvent(ev);
    }
  };
  rt.start();
  $("button").click();
  await tick();
  person($("[name=gone]"), "input", "change");
  person($("[name=row]"), "input", "change");
  for (const id of ["#r1", "#r2"]) {
    $(id).checked = true;
    person($(id), "input", "change");
  }
  person($("[name=a]"), "input", "input", "change", "input", "change");
  $("[name=a]").dispatchEvent(new Event("keydown", { bubbles: true }));
  $("[name=gone]").remove();
  const errors = [];
  el.addEventListener("weftwood:island-error", (e) => errors.push(e.detail.message));
  release();
  await eventually(() => errors.length);
  assert.deepEqual([errors, log], [["offline"], []]);
  $("button").click(); // tries again; the first click is lost, as before
  await eventually(() => rt.isActive(el));
  assert.deepEqual(log, ["input r", "change r", "input a", "change a", "click go"]);
  rt.deactivate(el);
  rt.activate(el);
  await eventually(() => rt.isActive(el));
  assert.equal(log.length, 5, "not again");
});

test("a lazy island imports its code when it activates, and replays the click that did it", async () => {
  let release, loads = 0;
  const gate = new Promise((resolve) => (release = resolve));
  rt.lazy(() => {
    loads++;
    return gate.then(() => {
      for (const name of ["Later", "LaterToo"]) rt.island(name, (el) => {
        el.dataset.clicks = "0";
        el.firstElementChild.addEventListener("click", () => el.dataset.clicks++);
      });
    });
  }, "Later", "LaterToo");
  const markup = (name, on) => `<div data-island="${name}" data-on="${on}"><button type="button">SSR</button></div>`;
  document.body.innerHTML = markup("Later", "interaction") + markup("LaterToo", "interaction") + markup("Unknown", "load");
  const [first, second, unknown] = document.body.children;
  rt.start();
  assert.equal(loads, 0);
  first.firstElementChild.dispatchEvent(new Event("pointerdown", { bubbles: true }));
  await tick();
  assert.equal(loads, 1); // before the click
  first.firstElementChild.click();
  first.firstElementChild.click();
  await tick();
  assert.deepEqual([loads, rt.isActive(first)], [1, false]);
  release();
  await eventually(() => rt.isActive(first));
  assert.equal(first.dataset.clicks, "2");
  assert.equal(rt.isActive(second), false);
  second.firstElementChild.click(); // its code is there now
  await tick();
  assert.deepEqual([loads, second.dataset.clicks], [1, "1"]);
  document.body.innerHTML = '<form data-island="LaterToo" data-on="interaction"><button>Send</button></form>';
  const submit = new Event("submit", { bubbles: true, cancelable: true });
  document.body.firstElementChild.dispatchEvent(submit);
  assert.equal(submit.defaultPrevented, true); // it waits for the island, which needs no download
  assert.equal(rt.isActive(unknown), false);
});

test("a lazy island whose code fails to load reports it and tries again", async () => {
  let loads = 0;
  rt.lazy(async () => {
    if (++loads === 1) throw new Error("offline");
    if (loads === 3) rt.island("Flaky", () => {});
  }, "Flaky");
  document.body.innerHTML = '<div data-island="Flaky"><button type="button">SSR</button></div>';
  const el = document.body.firstElementChild, errors = [];
  el.addEventListener("weftwood:island-error", (event) => errors.push(event.detail.message));
  rt.start();
  for (const count of [1, 2]) {
    await eventually(() => errors.length === count);
    await tick();
    el.firstElementChild.click();
  }
  await eventually(() => rt.isActive(el));
  assert.deepEqual([loads, errors], [3, ["offline", "weftwood: module did not register Flaky"]]);
});

test("ABI mismatch reports and leaves events alone", async () => {
  assert.equal(rt.ABI_VERSION, "0");
  document.body.innerHTML = '<div data-island="WrongABI" data-weft="999"><button>SSR</button></div>';
  const el = document.body.firstElementChild;
  let setups = 0, clicks = 0, errors = 0;
  rt.island("WrongABI", () => setups++);
  el.addEventListener("weftwood:island-error", (event) => {
    assert.match(event.detail.message, /incompatible island ABI/);
    errors++;
  });
  el.addEventListener("click", () => clicks++);
  rt.start();
  el.firstElementChild.click();
  rt.activate(el);
  await tick();
  assert.deepEqual([setups, clicks, errors], [0, 1, 1]);
});

test("module markers accept only same-origin HTTP URLs", async () => {
  for (const url of ["//other.example/foreign.js", "data:text/javascript,throw%200", "blob:http://localhost/test"]) {
    const el = document.createElement("div");
    el.dataset.island = "Foreign";
    el.dataset.module = url;
    let error;
    el.addEventListener("weftwood:island-error", (event) => (error = event.detail));
    rt.activate(el);
    assert.match(error.message, /same-origin module URL/);
    assert.equal(rt.isActive(el), false);
  }
});

test("idle and visible islands wait for their scheduler, with a visibility fallback", (t) => {
  const originalIdle = globalThis.requestIdleCallback;
  const originalObserver = globalThis.IntersectionObserver;
  t.after(() => {
    globalThis.requestIdleCallback = originalIdle;
    globalThis.IntersectionObserver = originalObserver;
  });
  let idle, intersect, observed;
  let disconnected = false;
  globalThis.requestIdleCallback = (callback) => (idle = callback);
  globalThis.IntersectionObserver = class {
    constructor(callback) { intersect = callback; }
    observe(el) { observed = el; }
    disconnect() { disconnected = true; }
  };
  document.body.innerHTML = '<div data-island="Modes" data-on="idle"></div><div data-island="Modes" data-on="visible"></div>';
  rt.island("Modes", () => {});
  const [idleIsland, visibleIsland] = document.body.children;
  rt.start();
  assert.equal(observed, visibleIsland);
  assert.equal(rt.isActive(idleIsland), false);
  assert.equal(rt.isActive(visibleIsland), false);
  intersect([{ isIntersecting: false }]);
  assert.equal(rt.isActive(visibleIsland), false);
  idle();
  intersect([{ isIntersecting: true }]);
  assert.equal(disconnected, true);
  assert.equal(rt.isActive(idleIsland), true);
  assert.equal(rt.isActive(visibleIsland), true);

  globalThis.IntersectionObserver = undefined;
  document.body.innerHTML = '<div data-island="Modes" data-on="visible"></div>';
  rt.start(document.body);
  assert.equal(rt.isActive(document.body.firstElementChild), true);
});

test("writes batch effects, use Object.is and retrack dynamic computed dependencies", async () => {
  const pickA = rt.signal(true);
  const a = rt.signal(NaN);
  const b = rt.signal(1);
  const value = rt.computed(() => pickA() ? a() : b());
  const seen = [];
  const dispose = rt.effect(() => seen.push(value()));
  a.set(NaN);
  await tick();
  assert.deepEqual(seen, [NaN]);
  a.set(-0);
  a.set(0);
  assert.deepEqual(seen, [NaN]);
  rt.flush();
  assert.deepEqual(seen, [NaN, 0]);
  a.set(-0);
  await tick();
  assert.deepEqual(seen, [NaN, 0, -0]);
  pickA.set(false);
  b.set(2);
  await tick();
  a.set(7);
  await tick();
  assert.deepEqual(seen, [NaN, 0, -0, 2]);
  dispose();
});

test("a computed with an equal value updates nothing", () => {
  const { signal, computed, effect, flush } = rt;
  const n = signal(0), other = signal(0), log = [];
  const small = computed(() => (log.push("small"), n() < 3));
  const text = computed(() => (log.push("text"), small() ? "few" : "many"));
  effect(() => log.push(text()));
  effect(() => log.push(`${other()} ${small()}`));
  log.length = 0;
  n.set(1);
  flush();
  assert.deepEqual(log, ["small"]);
  log.length = 0;
  n.set(2);
  other.set(1);
  flush();
  assert.deepEqual(log.sort(), ["1 true", "small"]);
  log.length = 0;
  n.set(3);
  assert.equal(text(), "many"); // a read before the flush is current
  flush();
  assert.deepEqual(log, ["small", "text", "many", "1 false"]);
});

test("a computed that throws gives its error to the effect that reads it", () => {
  const n = rt.signal(1);
  const inverse = rt.computed(() => {
    if (!n()) throw new Error("zero");
    return 1 / n();
  });
  let cleaned = false;
  rt.effect(() => (inverse(), rt.onCleanup(() => { cleaned = true; })));
  n.set(0);
  assert.throws(rt.flush, /zero/);
  assert.equal(cleaned, true);
});

test("random graphs settle on the values of a plain recalculation, without needless runs", () => {
  let seed = 7;
  const random = (n) => (seed = (seed * 48271) % 2147483647) % n;
  for (let graph = 0; graph < 300; graph++) {
    const signals = Array.from({ length: 4 }, () => rt.signal(random(4)));
    const nodes = [...signals], plain = signals.map((s) => () => s.peek());
    for (let i = 0; i < 8; i++) {
      const [a, b, c] = [random(nodes.length), random(nodes.length), random(nodes.length)];
      const mod = 2 + random(3);
      // The first value decides which of the others is read.
      nodes.push(rt.computed(() => (nodes[a]() % 2 ? nodes[b]() : nodes[c]() + 1) % mod));
      plain.push(() => (plain[a]() % 2 ? plain[b]() : plain[c]() + 1) % mod);
    }
    const seen = new Map();
    const disposers = [4, 7, 9, 11].map((i) => rt.effect(() => {
      const value = nodes[i]();
      assert.ok(!seen.has(i) || !Object.is(seen.get(i), value), "ran without a change");
      seen.set(i, value);
    }));
    for (let step = 0; step < 20; step++) {
      for (let writes = 1 + random(3); writes--;) signals[random(4)].set(random(4));
      if (random(3) === 0) nodes[4 + random(8)]();
      rt.flush();
      for (const [i, value] of seen) assert.equal(value, plain[i]());
    }
    for (const dispose of disposers) dispose();
  }
});

test("throwing setup disposes children before callbacks and clears active state", () => {
  const el = document.createElement("div");
  el.dataset.island = "FailingSetup";
  const cleaned = [];
  rt.island("FailingSetup", () => {
    rt.onCleanup(() => cleaned.push("first"));
    rt.effect(() => rt.onCleanup(() => cleaned.push("child")));
    rt.onCleanup(() => cleaned.push("last"));
    throw new Error("setup error");
  });
  assert.throws(() => rt.activate(el), /setup error/);
  assert.deepEqual(cleaned, ["child", "first", "last"]);
  assert.equal(rt.isActive(el), false);
  assert.throws(() => rt.onCleanup(() => {}), /requires an owner/);
});

test("list rejects duplicate server keys and collisions after string conversion", () => {
  const ul = document.createElement("ul");
  ul.innerHTML = '<li data-k="1"></li><li data-k="1"></li>';
  const items = rt.signal([]);
  const row = (_, existing) => existing || document.createElement("li");
  assert.throws(() => rt.list(ul, items, (key) => key, row), /duplicate list key "1"/);
  ul.lastElementChild.remove();
  items.set([1, "1"]);
  assert.throws(() => rt.list(ul, items, (key) => key, row), /duplicate list key "1"/);
});

test("load mode imports a deferred entry and reports its throwing setup", async (t) => {
  const requests = moduleHook(t, "throwing-setup.js", () => `
    import { island, onCleanup } from ${JSON.stringify(runtimeURL)};
    island("ThrowingLazy", (el) => {
      onCleanup(() => el.dataset.cleaned = "yes");
      throw new Error("lazy setup error");
    });
  `);
  document.body.innerHTML = '<div data-island="ThrowingLazy" data-on="load" data-module="/assets/throwing-setup.js">SSR</div>';
  const el = document.body.firstElementChild;
  const errors = [];
  el.addEventListener("weftwood:island-error", (event) => errors.push(event.detail.message));
  rt.start();
  await eventually(() => errors.length > 0);
  assert.deepEqual(errors, ["lazy setup error"]);
  assert.equal(requests.length, 1);
  assert.equal(el.dataset.cleaned, "yes");
  assert.equal(el.textContent, "SSR");
  assert.equal(rt.isActive(el), false);
});

test("start attaches capture listeners once per root; activateTree only schedules new islands", () => {
  const root = document.createElement("div");
  let listeners = 0;
  const add = root.addEventListener;
  root.addEventListener = function (...args) { listeners++; return add.apply(this, args); };
  let setups = 0;
  rt.island("Once", () => setups++);
  root.innerHTML = '<div data-island="Once"></div>';
  rt.start(root);
  rt.start(root);
  assert.equal(listeners, 7);
  assert.equal(setups, 1);
  root.insertAdjacentHTML("beforeend", '<div data-island="Once"></div>');
  rt.activateTree(root);
  assert.equal(setups, 2);
  assert.equal(listeners, 7);
});

test("deactivate cancels pending idle and visible activation; removed lazy islands never mount", async (t) => {
  const originalIdle = globalThis.requestIdleCallback;
  const originalCancel = globalThis.cancelIdleCallback;
  const originalObserver = globalThis.IntersectionObserver;
  t.after(() => {
    globalThis.requestIdleCallback = originalIdle;
    globalThis.cancelIdleCallback = originalCancel;
    globalThis.IntersectionObserver = originalObserver;
  });
  let idle, cancelled = 0, disconnected = 0, intersect;
  globalThis.requestIdleCallback = (callback) => ((idle = callback), 7);
  globalThis.cancelIdleCallback = (id) => id === 7 && cancelled++;
  globalThis.IntersectionObserver = class {
    constructor(callback) { intersect = callback; }
    observe() {}
    disconnect() { disconnected++; }
  };
  let setups = 0;
  rt.island("Pending", () => setups++);
  document.body.innerHTML = '<div data-island="Pending" data-on="idle"></div><div data-island="Pending" data-on="visible"></div>';
  const [idleIsland, visibleIsland] = document.body.children;
  rt.activateTree(document.body);
  rt.deactivate(idleIsland);
  rt.deactivate(visibleIsland);
  assert.equal(cancelled, 1);
  assert.equal(disconnected, 1);
  document.body.replaceChildren();
  idle();
  intersect([{ isIntersecting: true }]);
  assert.equal(setups, 0);

  // A lazy module that resolves after its island left the page does not mount
  // it and reports nothing.
  let release;
  globalThis.testDetachGate = new Promise((resolve) => (release = resolve));
  t.after(() => delete globalThis.testDetachGate);
  moduleHook(t, "detach.js", () => `
    import { island } from ${JSON.stringify(runtimeURL)};
    await globalThis.testDetachGate;
    island("Detach", () => { globalThis.testDetachMounted = true; });
  `);
  const errors = [];
  document.body.innerHTML = '<div data-island="Detach" data-on="load" data-module="/assets/detach.js"></div>';
  const lazy = document.body.firstElementChild;
  // The element is detached when the module settles, so listen on it.
  lazy.addEventListener("weftwood:island-error", (e) => errors.push(e));
  rt.activateTree(document.body);
  rt.deactivate(lazy);
  lazy.remove();
  release();
  await tick();
  await tick();
  assert.equal(globalThis.testDetachMounted, undefined);
  assert.equal(rt.isActive(lazy), false);
  assert.deepEqual(errors, []);
});

test("lists: only the rows outside the longest increasing run move", () => {
  const { reorder } = rt;
  const ul = document.createElement("ul");
  ul.innerHTML = "<li></li>".repeat(8);
  const rows = [...ul.children];
  let moves = [];
  const insertBefore = ul.insertBefore;
  ul.insertBefore = function (node, ref) {
    moves.push(rows.indexOf(node));
    return insertBefore.call(this, node, ref);
  };
  const place = (order) => {
    moves = [];
    const nodes = order.map((i) => rows[i] ??= document.createElement("li"));
    reorder(ul, nodes);
    assert.deepEqual([...ul.children], nodes);
    return moves.sort((a, b) => a - b);
  };
  assert.deepEqual(place([0, 1, 2, 3, 4, 5, 6, 7]), []);
  assert.deepEqual(place([7, 0, 1, 2, 3, 4, 5, 6]), [7]);
  assert.deepEqual(place([7, 5, 1, 2, 3, 4, 0, 6]), [0, 5]);
  assert.deepEqual(place([7, 5, 8, 1, 2, 3, 4, 0, 6, 9]), [8, 9]);
  assert.equal(place([9, 6, 0, 4, 3, 2, 1, 8, 5, 7]).length, 9);
});

test("a write runs effects in a microtask, also after flush and after a disposed effect", async () => {
  const { signal, effect, flush } = rt;
  const a = signal(0), b = signal(0), seen = [];
  const stop = effect(() => seen.push("a" + a()));
  effect(() => seen.push("b" + b()));
  seen.length = 0;
  a.set(1);
  flush();
  b.set(1);
  assert.deepEqual(seen, ["a1"]);
  await null;
  assert.deepEqual(seen, ["a1", "b1"]);
  a.set(2);
  stop();
  b.set(2);
  await null;
  assert.deepEqual(seen, ["a1", "b1", "b2"]);
  b.set(3);
  await null;
  assert.deepEqual(seen, ["a1", "b1", "b2", "b3"]);
});

test("each retry of a failed module asks for a new URL, and islands share it", async (t) => {
  const requests = moduleHook(t, "twice.js", (url) => url.search === "?v=1&_weft_retry=2"
    ? `import { island } from ${JSON.stringify(runtimeURL)}; island("Twice", () => {});`
    : 'throw new Error("not yet");');
  document.body.innerHTML = '<div data-island="Twice" data-on="interaction" data-module="/assets/twice.js?v=1"></div>'.repeat(2);
  const [first, second] = document.body.children;
  const errors = [];
  document.body.addEventListener("weftwood:island-error", (event) => errors.push(event.target));
  for (let failed = 2; failed <= 4; failed += 2) {
    rt.activate(first);
    rt.activate(second);
    await eventually(() => errors.length === failed);
  }
  rt.activate(first);
  rt.activate(second);
  await eventually(() => rt.isActive(first) && rt.isActive(second));
  assert.deepEqual(requests.map((url) => new URL(url).search), ["?v=1", "?v=1&_weft_retry=1", "?v=1&_weft_retry=2"]);
});

test("module URLs of a similar origin are refused", () => {
  for (const url of ["http://localhost.example/a.js", "http://localhost:81/a.js", "https://localhost/a.js", "file:///a.js"]) {
    const el = document.createElement("div");
    el.dataset.island = "Foreign";
    el.dataset.module = url;
    let error;
    el.addEventListener("weftwood:island-error", (event) => (error = event.detail));
    rt.activate(el);
    assert.match(error?.message ?? "", /same-origin module URL/, url);
  }
});

test("only a click on a button of the island itself waits for its module", async (t) => {
  let release;
  globalThis.testButtonGate = new Promise((resolve) => (release = resolve));
  t.after(() => delete globalThis.testButtonGate);
  moduleHook(t, "button.js", () => `
    import { island } from ${JSON.stringify(runtimeURL)};
    await globalThis.testButtonGate;
    island("Button", () => {});
  `);
  const island = (inner) => `data-island="Button" data-on="interaction" data-module="/assets/button.js">${inner}`;
  document.body.innerHTML = `<button type="button"><span ${island("<b></b>")}</span></button>` +
    `<div ${island('<button type="button"><i></i></button>')}</div><button type="button" ${island("<u></u>")}</button>`;
  rt.start();
  const prevented = (selector) =>
    !document.querySelector(selector).dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  assert.deepEqual(["b", "i", "u"].map(prevented), [false, true, true]);
  release();
  await eventually(() => [...document.querySelectorAll("[data-island]")].every(rt.isActive));
});

test("move keeps the state of a connected node where the browser can", () => {
  const calls = [];
  const parent = {
    moveBefore: (node, ref) => calls.push(["moveBefore", node, ref]),
    insertBefore: (node, ref) => calls.push(["insertBefore", node, ref]),
  };
  const shown = { isConnected: true }, created = { isConnected: false };
  rt.move(parent, shown, null);
  rt.move(parent, created, shown);
  parent.moveBefore = undefined;
  rt.move(parent, shown, null);
  assert.deepEqual(calls, [
    ["moveBefore", shown, null], ["insertBefore", created, shown], ["insertBefore", shown, null],
  ]);
});

test("lists: a duplicate key is found before any row changes", async () => {
  const { signal, list, flush } = rt;
  document.body.innerHTML = '<ul><li data-k="1"></li><li data-k="2"></li></ul>';
  const ul = document.querySelector("ul");
  const items = signal([{ id: 1, n: "a" }, { id: 2, n: "b" }]);
  const rows = [];
  const dispose = list(ul, items, (t) => t.id, (item, existing) => {
    rows.push(item);
    return existing ?? document.createElement("li");
  });
  const before = ul.innerHTML;
  items.set([{ id: 3, n: "c" }, { id: 1, n: "changed" }, { id: 1, n: "again" }]);
  assert.throws(flush, /duplicate list key "1"/);
  assert.equal(ul.innerHTML, before);
  assert.deepEqual(rows.map((item) => item.peek().n), ["a", "b"]);
  dispose();
});
