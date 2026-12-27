import assert from "node:assert/strict";
import { test } from "node:test";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

GlobalRegistrator.register({ url: "https://example.com/" });
const { start } = await import("../src/index.js");
const { island, state } = await import("../src/dev.js");

test("a reload keeps state that JSON can hold, and only that", () => {
  document.body.innerHTML = `<div data-island="Kept" data-protocol="0"></div>`;
  let count, ratio, list;
  island("Kept", (el) => {
    count = state(el, "count", 1);
    ratio = state(el, "ratio", 1);
    list = state(el, "list", []);
  });
  start();
  count.set(5);
  ratio.set(Infinity);
  list.set([1, NaN]);
  dispatchEvent(new Event("weft-dev:reload"));
  const { islands } = JSON.parse(sessionStorage.getItem("weft-dev-state"));
  assert.deepEqual(islands, { "Kept 0": { count: ["1", "5"] } });
});
