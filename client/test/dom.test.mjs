import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { test } from "node:test";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

const fixtureDirectory = new URL("../../compiler/testdata/islands/", import.meta.url);
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

function resolveRuntimeImports() {
  return registerHooks({
    resolve(specifier, context, nextResolve) {
      const paths = {
        "@weftwood/runtime": "../src/index.js",
        "@weftwood/runtime/dom": "../src/dom.js",
      };
      return nextResolve(paths[specifier] ? new URL(paths[specifier], import.meta.url).href : specifier, context);
    },
  });
}

function snapshot(node) {
  if (node.nodeType !== 1) return [node.nodeType, node.data];
  return [
    node.localName,
    [...node.attributes].sort((a, b) => a.name.localeCompare(b.name)).map(({ name, value }) => [name, value]),
    [...node.childNodes].map(snapshot),
  ];
}

test("Go and JavaScript use the same SafeURL policy", async () => {
  const cases = JSON.parse(readFileSync(new URL("../../render/testdata/safe-url.json", import.meta.url)));
  const { safeURL } = await import("../src/dom.js");
  for (const [input, expected] of cases) assert.equal(safeURL(input), expected, JSON.stringify(input));
});

test("compiled islands adopt SSR, then match new SSR for reactive text, attributes, table rows and branches", async () => {
  const output = execFileSync("go", ["run", "."], { cwd: fixtureDirectory, encoding: "utf8" });
  const [initial, changed, empty] = JSON.parse(output);
  GlobalRegistrator.register({ url: "http://localhost/" });
  const hook = resolveRuntimeImports();
  try {
    const { activate, deactivate, flush } = await import("../src/index.js");
    await import(new URL("fixture_weft.client.ts", fixtureDirectory));
    document.body.innerHTML = initial.html;
    const root = document.querySelector("section");
    // The page shows len(props.Bytes), but nothing in the browser reads it.
    assert.deepEqual(Object.keys(JSON.parse(root.dataset.state)), ["Enabled", "divisor", "rows", "start", "text", "url"]);
    const list = root.querySelector("#rows");
    const first = list.children[0], second = list.children[1];
    const input = root.querySelector("#control");
    input.value = "Typed before activation";
    const edits = [];
    const observer = new MutationObserver((records) => edits.push(...records));
    observer.observe(root, { subtree: true, attributes: true, characterData: true, childList: true });
    globalThis.addEventListener("error", (event) => assert.fail(event.error), { once: true });
    activate(root);
    await tick();
    assert.deepEqual(edits, []);
    assert.equal(input.value, "Typed before activation");
    assert.equal(list.children[0], first);
    assert.equal(list.children[1], second);
    assert.equal(root.querySelector("#expr").textContent, '-2|-1|26|13|2|2|false|true|prefix:🐿️\r\n<&"\uFFFD');
    const nativeAside = root.querySelector("aside");

    async function compare(sample) {
      root.dispatchEvent(new CustomEvent("weft-update", { detail: sample.props }));
      flush();
      await tick();
      const template = document.createElement("template");
      template.innerHTML = sample.html;
      const expected = template.content.querySelector("section");
      // Island markers describe initial wire data. The Go-only aside is
      // deliberately immutable. Compare every other node and attribute.
      expected.setAttribute("data-state", root.getAttribute("data-state"));
      expected.querySelector("aside")?.remove();
      const clone = root.cloneNode(true);
      clone.querySelector("aside")?.remove();
      assert.deepEqual(snapshot(clone), snapshot(expected));
      for (const id of ["#control", "#check"]) {
        const actual = root.querySelector(id), ssr = expected.querySelector(id);
        assert.equal(actual.value, ssr.value);
        assert.equal(actual.checked, ssr.checked);
      }
    }

    await compare(changed);
    assert.equal(list.children[0], second);
    assert.equal(list.children[2], first);
    assert.equal(root.querySelector("#url").getAttribute("href"), "#ZgotmplZ");
    assert.equal(root.querySelectorAll("img, xss").length, 0);
    assert.equal(root.querySelector("aside"), nativeAside);
    assert.ok(edits.length > 0);
    await compare(empty);
    assert.equal(root.querySelector("#nested").localName, "i");

    deactivate(root);
    root.dispatchEvent(new CustomEvent("weft-update", { detail: initial.props }));
    flush();
    assert.equal(list.children.length, 0, "deactivation removes generated listeners");
    observer.disconnect();
  } finally {
    hook.deregister();
    await GlobalRegistrator.unregister();
  }
});

test("compiled keyed scopes keep drafts, validation and pending state through item updates", async () => {
  const html = execFileSync("go", ["run", ".", "row-state"], { cwd: fixtureDirectory, encoding: "utf8" });
  GlobalRegistrator.register({ url: "http://localhost/" });
  const hook = resolveRuntimeImports();
  try {
    const { activate, deactivate, flush, island, isActive, onCleanup } = await import("../src/index.js");
    await import(new URL("fixture_weft.client.ts", fixtureDirectory));
    document.body.innerHTML = html;
    const root = document.querySelector("section");
    const row = (id) => root.querySelector(`[data-k="${id}"]`);
    const order = () => [...root.querySelectorAll("li")].map((el) => el.dataset.k);
    const field = (id) => row(id).querySelector("input");
    const error = (id) => row(id).querySelector("output").textContent;
    const pending = (id) => row(id).querySelector("button").disabled;
    const widget = root.querySelector('[data-island="FixtureWidget"]');
    const widgetField = widget.querySelector("input");
    let widgetCleanups = 0;
    island("FixtureWidget", () => onCleanup(() => widgetCleanups++));
    activate(widget);
    widgetField.value = "nested draft";

    const removed = [];
    root.addEventListener("weft-remove", (event) => removed.push(event.detail));
    const emit = (target, name, detail) => target.dispatchEvent(new CustomEvent(name, { detail }));
    const original = row(1);
    field(1).value = "typed before activation";
    activate(root);
    assert.deepEqual(order(), ["3", "2", "1", "4"], "SSR sorts stably with unknown keys last");
    assert.equal(row(1), original);
    assert.equal(field(1).value, "typed before activation");

    emit(original, "weft-error", "first error");
    emit(original, "weft-pending");
    emit(row(2), "weft-error", "second error");
    emit(root, "weft-unsort");
    await tick();
    assert.deepEqual(order(), ["1", "2", "3", "4"]);
    assert.equal(row(1), original);
    assert.equal(error(1), "first error");
    assert.equal(error(2), "second error");
    assert.equal(error(3), "");
    assert.equal(pending(1), true);
    assert.equal(pending(2), false);

    const accept = (id, title) => emit(row(id), "weft-accept", { id: String(id), title });
    field(1).focus();
    field(1).setSelectionRange(2, 6);
    accept(1, "first server update");
    await tick();
    assert.equal(original.querySelector("strong").textContent, "first server update");
    assert.equal(field(1).value, "typed before activation");
    assert.equal(document.activeElement, field(1));
    assert.deepEqual([field(1).selectionStart, field(1).selectionEnd], [2, 6]);
    assert.equal(error(1), "");
    assert.equal(error(2), "second error");
    assert.equal(pending(1), false);

    field(2).focus();
    accept(2, "focused field's server update");
    field(3).value = "blurred draft";
    accept(3, "blurred field's server update");
    accept(4, "untouched field's server update");
    await tick();
    assert.equal(field(2).value, "second", "a focused field keeps its value even before the first edit");
    assert.equal(field(3).value, "blurred draft", "an unfocused field with a draft keeps it");
    assert.equal(field(4).value, "untouched field's server update");

    emit(root, "weft-update", [{ id: "2", title: "new item payload" }]);
    await tick();
    assert.deepEqual(removed.sort(), ["1", "3", "4"]);
    emit(root, "weft-update", [{ id: "1", title: "reinserted" }]);
    flush();
    assert.notEqual(row(1), original);
    assert.equal(field(1).value, "reinserted");
    assert.equal(root.querySelector('[data-island="FixtureWidget"]'), widget);
    assert.equal(widgetField.value, "nested draft");
    deactivate(root);
    assert.equal(isActive(widget), true);
    assert.equal(widgetCleanups, 0);
    deactivate(widget);
  } finally {
    hook.deregister();
    await GlobalRegistrator.unregister();
  }
});

test("shared arithmetic uses exact signed operations and rejects unsafe results", async () => {
  const { integerOp, domString } = await import("../src/dom.js");
  assert.equal(integerOp("/", -9, 4), -2);
  assert.equal(integerOp("%", -9, 4), -1);
  assert.equal(integerOp("-", 9007199254740991, 1), 9007199254740990);
  assert.equal(integerOp("*", -3002399751580330, 3), -9007199254740990);
  assert.throws(() => integerOp("+", 9007199254740991, 1), RangeError);
  assert.throws(() => integerOp("*", 3002399751580331, 3), RangeError);
  assert.throws(() => integerOp("/", 1, 0), RangeError);
  assert.equal(domString(-0), "0");
  assert.equal(domString(0.1 + 0.2), "0.30000000000000004");
  assert.equal(domString(1e21), "1e+21");
  assert.equal(domString(1e-7), "1e-7");
  assert.equal(domString(123456789012345680000), "123456789012345680000");
});
