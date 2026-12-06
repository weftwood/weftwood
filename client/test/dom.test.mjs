import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { test } from "node:test";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

const fixtureDirectory = new URL("../../compiler/testdata/islands/", import.meta.url);
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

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
  const hook = registerHooks({
    resolve(specifier, context, nextResolve) {
      const paths = {
        "@weftwood/runtime": "../src/index.js",
        "@weftwood/runtime/dom": "../src/dom.js",
      };
      return nextResolve(paths[specifier] ? new URL(paths[specifier], import.meta.url).href : specifier, context);
    },
  });
  try {
    const { activate, deactivate, flush } = await import("../src/index.js");
    await import(new URL("fixture_weft.client.ts", fixtureDirectory));
    document.body.innerHTML = initial.html;
    const root = document.querySelector("section");
    assert.deepEqual(JSON.parse(root.dataset.state).bytes, [0, 255]);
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

test("shared arithmetic uses exact signed operations and rejects unsafe results", async () => {
  const { integerOp } = await import("../src/dom.js");
  assert.equal(integerOp("/", -9, 4), -2);
  assert.equal(integerOp("%", -9, 4), -1);
  assert.equal(integerOp("-", 9007199254740991, 1), 9007199254740990);
  assert.equal(integerOp("*", -3002399751580330, 3), -9007199254740990);
  assert.throws(() => integerOp("+", 9007199254740991, 1), RangeError);
  assert.throws(() => integerOp("*", 3002399751580331, 3), RangeError);
  assert.throws(() => integerOp("/", 1, 0), RangeError);
});
