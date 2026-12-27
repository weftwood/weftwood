import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { call } from "../src/server.js";

const { fetch } = globalThis;
let sent, opened;

function answer(status, body, headers = {}, extra = {}) {
  sent = opened = undefined;
  globalThis.location = { pathname: "/notes/1", search: "?q=x", assign: (to) => { opened = to; } };
  globalThis.fetch = async (url, options) => {
    sent = [url, options];
    const res = new Response(body, { status, headers });
    for (const [k, value] of Object.entries(extra)) Object.defineProperty(res, k, { value });
    return res;
  };
}
afterEach(() => { globalThis.fetch = fetch; delete globalThis.location; });

test("a call sends its arguments to the page and returns the result", async () => {
  answer(200, `[{"Title":"a"}]`);
  const { signal } = new AbortController();
  assert.deepEqual(await call("Find-1", ["x", { n: 1 }], { signal }), [{ Title: "a" }]);
  const [url, options] = sent;
  assert.equal(url, "/notes/1?q=x");
  assert.equal(options.method, "POST");
  assert.equal(options.headers["Weft-Call"], "Find-1");
  assert.equal(options.body, `["x",{"n":1}]`);
  assert.equal(options.signal, signal);
});

test("a function without a result returns undefined", async () => {
  answer(204, null);
  assert.equal(await call("Save-1", []), undefined);
});

test("an error has the status", async () => {
  answer(403, "Forbidden");
  await assert.rejects(call("Find-1", []), { message: "Find failed with HTTP 403", status: 403 });
});

for (const [name, ...args] of [
  ["from the function", 204, null, { "Weft-Redirect": "/login" }],
  ["from code around the routes", 200, "<html>", {}, { redirected: true, url: "/login" }],
]) {
  test(`a redirect ${name} opens the page, and the call never ends`, async () => {
    answer(...args);
    const first = await Promise.race([call("Find-1", []).then(() => "ended"), new Promise((r) => setTimeout(r, 20, "waiting"))]);
    assert.equal(first, "waiting");
    assert.equal(opened, "/login");
  });
}
