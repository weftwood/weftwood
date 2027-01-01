import { test, before, after, beforeEach } from "node:test";
import assert from "node:assert/strict";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

let rt, live, asked, connections;
const tick = (ms = 5) => new Promise((r) => setTimeout(r, ms));
const enc = new TextEncoder();

// answer is what the server does with the next requests: a status, or a stream.
let answer;
const fetchStub = (url, { headers, signal }) => {
  asked.push({ url: String(url), has: headers["Weft-Live"] });
  if (answer === "down") return Promise.reject(new TypeError("Failed to fetch"));
  if (answer !== "stream") return Promise.resolve(new globalThis.NodeResponse(null, { status: answer }));
  let ctl;
  const body = new ReadableStream({ start(c) { ctl = c; c.enqueue(enc.encode(":\n\n")); } });
  const con = {
    open: true,
    send: (...p) => ctl.enqueue(enc.encode(`data: ${JSON.stringify(p)}\n\n`)),
    raw: (s) => ctl.enqueue(enc.encode(s)),
    end() { con.open = false; ctl.close(); },
  };
  signal.addEventListener("abort", () => { if (con.open) { con.open = false; ctl.error(signal.reason); } });
  connections.push(con);
  return Promise.resolve(new globalThis.NodeResponse(body, { headers: { "Content-Type": "text/event-stream" } }));
};

before(async () => {
  const { Response, ReadableStream, TextDecoderStream, AbortController } = globalThis;
  GlobalRegistrator.register({ url: "http://localhost/list?page=2" });
  Object.assign(globalThis, { NodeResponse: Response, ReadableStream, TextDecoderStream, AbortController });
  globalThis.reportError = (e) => { throw e; };
  globalThis.fetch = fetchStub;
  rt = await import("../src/index.js");
  live = await import("../src/live.js");
  asked = [];
  connections = [];
  answer = "stream";
  live.startLive();
});

after(() => GlobalRegistrator.unregister());

const last = () => connections.at(-1);
const block = (id, html, hash = "h0") => `<!--w:v:${id}-->${html}<!--/w:v:${id}:${hash}-->`;

// show puts a page in the document, as nav.js does.
const show = async (html) => {
  document.body.innerHTML = html;
  rt.activateTree();
  await tick();
};

beforeEach(async () => {
  await show("");
  asked.length = connections.length = 0;
  answer = "stream";
  document.documentElement.removeAttribute("data-weft-live");
});

test("asks for the page with what it has, and shows the state", async () => {
  await show(`<main>${block("a", "<p>1</p>", "f1")}<ul>${block("b-1", "<li>x</li>", "f2")}</ul></main>`);
  assert.deepEqual(asked, [{ url: "/list?page=2&weft-live=stream", has: "1,a:f1,b-1:f2" }]);
  assert.equal(document.documentElement.getAttribute("data-weft-live"), "on");

  // Half a message changes nothing.
  const text = `data: ${JSON.stringify(["a", "f3", "<p>2</p>"])}\n\n`;
  last().raw(text.slice(0, 20));
  await tick();
  assert.equal(document.querySelector("p").textContent, "1");
  last().raw(text.slice(20) + ":\n\n");
  await tick();
  assert.equal(document.querySelector("p").textContent, "2");
  last().send("gone", "f", "<p>no such block</p>");
  await tick();
  assert.equal(document.querySelectorAll("p").length, 1);
});

test("a template whose content changes is new", async () => {
  const form = (n) => `<form><div><template data-x="1"><p title="${n}"></p></template></div><input></form>`;
  await show(`<main>${block("a", form(1))}</main>`);
  const input = document.querySelector("input"), old = document.querySelector("template");
  input.value = "typed";
  last().send("a", "h1", form(1).replace("<input>", "<input class=x>"));
  await tick();
  assert.equal(document.querySelector("template"), old);
  last().send("a", "h2", form(2));
  await tick();
  assert.equal(document.querySelector("template").content.firstChild.title, "2");
  assert.equal(document.querySelector("input"), input);
  assert.equal(input.value, "typed");
});

test("no blocks, no connection", async () => {
  await show("<p>plain</p><!-- w:v:a -->");
  assert.equal(asked.length, 0);
  assert.equal(document.documentElement.hasAttribute("data-weft-live"), false);
});

test("changes only what the server changed", async () => {
  await show(`<div>${block("a", `<section class="s" title="t"><details><summary>n</summary></details><input value="v"><p>old <b>x</b></p></section>`)}</div>`);
  const by = (s) => document.querySelector(s);
  const nodes = [by("section"), by("details"), by("input"), by("p"), by("b")];
  by("details").open = true;
  by("section").className = "mine";
  by("input").value = "typed";
  last().send("a", "h1", `<section class="s" data-n="1"><details><summary>n</summary></details><input value="v" max="3"><p>new <b>x</b></p></section>`);
  await tick();
  assert.deepEqual([by("section"), by("details"), by("input"), by("p"), by("b")].map((n, i) => n === nodes[i]), [true, true, true, true, true]);
  assert.equal(by("details").open, true);
  assert.equal(by("section").className, "mine");
  assert.equal(by("section").hasAttribute("title"), false);
  assert.equal(by("section").dataset.n, "1");
  assert.equal(by("input").value, "typed");
  assert.equal(by("p").textContent, "new x");
  // What a visitor closed or a script changed is the server's again once it changes.
  last().send("a", "h2", `<section class="t"><p>new <b>x</b></p></section>`);
  await tick();
  assert.equal(by("section").className, "t");
  assert.equal(by("details"), null);
  assert.equal(by("p"), nodes[3]);
});

// The order of the items, and how many of them had to move.
test("moves keyed items, and few of them", async () => {
  const items = (s) => [...s].map((k) => `<li id="i${k}">${k}</li>`).join("");
  let from = "abcdef";
  await show(`<ul>${block("a", items(from))}</ul>`);
  const ul = document.querySelector("ul"), first = Object.fromEntries([...ul.children].map((n) => [n.id, n]));
  let hash = 1, moved = 0;
  const { insertBefore } = ul;
  ul.insertBefore = function (n, ref) { if (n.isConnected) moved++; return insertBefore.call(this, n, ref); };
  for (const [to, most] of [["fabcde", 1], ["abcdef", 1], ["bacdef", 1], ["fedcba", 5], ["abcdef", 5], ["ace", 0], ["xaycz", 0], ["", 0], ["ab", 0]]) {
    moved = 0;
    last().send("a", `h${hash++}`, items(to));
    await tick();
    assert.equal(ul.textContent, to, `${from} to ${to}`);
    assert.ok(moved <= most, `${from} to ${to}: ${moved} moves`);
    assert.equal(ul.firstChild.data, "w:v:a");
    assert.equal(ul.lastChild.data, "/w:v:a:h0");
    if (to === "abcdef") for (const n of ul.children) assert.equal(n, first[n.id]);
    from = to;
  }
  // An item without a key does not take the place of one that has it.
  last().send("a", "k1", `<li>new</li>${items("ab")}`);
  await tick();
  const a = document.querySelector("#ia");
  last().send("a", "k2", `<li>newer</li><li>new</li>${items("ab")}`);
  await tick();
  assert.equal(ul.textContent, "newernewab");
  assert.equal(document.querySelector("#ia"), a);
  // The same key twice is a mistake of the app, but nothing gets lost.
  last().send("a", "k3", items("bbab"));
  await tick();
  assert.equal(ul.textContent, "bbab");
});

// Every change between random documents ends in the document that the server sent.
test("ends with the markup of the server", async () => {
  let seed = 7;
  const rnd = (n) => (seed = (seed * 48271) % 2147483647) % n;
  const make = (depth) => {
    const ids = new Set();
    return Array.from({ length: rnd(5) }, () => {
      if (rnd(4) === 0 || !depth) return `<i>${rnd(3)}</i>`;
      const k = rnd(6), id = ids.has(k) || rnd(2) ? "" : ` data-k="${k}"`;
      if (id) ids.add(k);
      const tag = ["b", "p", "div"][rnd(3)], outer = tag === "p" ? "div" : tag;
      return `<${outer}${id}${rnd(2) ? ` class="c${rnd(3)}"` : ""}${rnd(3) ? "" : " hidden"}>${rnd(2) ? "text" + rnd(3) : ""}${make(depth - 1)}</${outer}>`;
    }).join(rnd(2) ? " " : "");
  };
  await show(`<main>before ${block("a", make(3))} after</main>`);
  const main = document.querySelector("main");
  for (let i = 1; i < 300; i++) {
    const html = make(3);
    last().send("a", "h" + i, html);
    await tick(0);
    const want = document.createElement("main");
    want.innerHTML = `before ${block("a", html)} after`;
    assert.ok(main.isEqualNode(want), `change ${i}:\n${main.innerHTML}\n${want.innerHTML}`);
  }
});

test("islands keep their state until their props change", async () => {
  const log = [];
  rt.island("Count", (el, { n }) => {
    log.push("start " + n);
    rt.onCleanup(() => log.push("stop " + n));
    el.textContent = "set by the island";
  });
  const island = (n, inner = "0") => `<div data-island="Count" data-state='{"n":${n}}'>${inner}</div>`;
  await show(`<main>${block("a", `<p>1</p>${island(1)}`)}</main>`);
  const el = document.querySelector("[data-island]");
  last().send("a", "h1", `<p>2</p>${island(1)}`);
  await tick();
  assert.equal(document.querySelector("p").textContent, "2");
  assert.equal(document.querySelector("[data-island]"), el);
  assert.equal(el.textContent, "set by the island");
  assert.deepEqual(log, ["start 1"]);
  last().send("a", "h2", `<p>2</p>${island(2)}`);
  await tick();
  assert.deepEqual(log, ["start 1", "stop 1", "start 2"]);
  // The markup alone can hold the props.
  last().send("a", "h3", `<p>2</p>${island(2, "1")}<section>${island(3)}</section>`);
  await tick();
  assert.deepEqual(log.slice(3), ["stop 2", "start 2", "start 3"]);
  last().send("a", "h4", "");
  await tick();
  assert.deepEqual(log.slice(6).sort(), ["stop 2", "stop 3"]);
});

test("replaces nodes that something else has rearranged", async () => {
  await show(`<main>${block("a", "<p>1</p><p>2</p>")}</main>`);
  document.querySelector("p").remove();
  document.querySelector("main").insertBefore(document.createElement("hr"), document.querySelector("p"));
  document.querySelector("p").after("text of an extension");
  last().send("a", "h1", "<p>1</p><p>3</p>");
  await tick();
  assert.equal(document.querySelector("main").innerHTML, block("a", "<p>1</p><p>3</p>"));
});

test("pauses, stays paused on the next page, and catches up", async () => {
  const button = `<button data-weft-pause="live">Pause</button>`;
  await show(`${button}<main>${block("a", "0")}</main>`);
  last().send("a", "h1", "1");
  await tick();
  const pressed = () => document.querySelector("button").getAttribute("aria-pressed");
  assert.equal(pressed(), "false");
  document.querySelector("button").click();
  await tick();
  assert.equal(pressed(), "true");
  assert.equal(last().open, false);
  assert.equal(document.documentElement.getAttribute("data-weft-live"), "paused");
  document.querySelector("button").click();
  await tick();
  assert.equal(asked[1].has, "1,a:h1");
  document.querySelector("button").click();
  document.documentElement.removeAttribute("data-weft-live"); // as nav.js does
  await show(`${button}<main>${block("b", "2")}</main>`);
  await show(`${button}<main>${block("b", "2", "h9")}</main>`);
  assert.equal(document.documentElement.getAttribute("data-weft-live"), "paused");
  assert.equal(asked.length, 2);
  assert.equal(pressed(), "true");
  document.querySelector("button").click();
  await tick();
  assert.equal(asked[2].has, "1,b:h9");
  assert.equal(pressed(), "false");
});

test("keeps the connection while the blocks stay", async () => {
  await show(`<header>${block("a", "1")}</header><main></main>`);
  document.querySelector("main").innerHTML = "<p>another page</p>";
  rt.activateTree();
  await tick();
  assert.equal(asked.length, 1);
  assert.equal(last().open, true);
  document.querySelector("main").innerHTML = block("b", "2");
  rt.activateTree();
  await tick();
  assert.equal(connections[0].open, false);
  assert.equal(asked[1].has, "1,a:h0,b:h0");
  // On another page, a block in the layout may show something else.
  history.pushState(null, "", "/other");
  rt.activateTree();
  await tick();
  assert.deepEqual(asked[2], { url: "/other?&weft-live=stream", has: "1,a:h0,b:h0" });
  assert.equal(connections[1].open, false);
  history.pushState(null, "", "/other#part");
  rt.activateTree();
  await tick();
  assert.equal(asked.length, 3);
  history.pushState(null, "", "/list?page=2");
});

test("stops for good when the server says so, and comes back after an error", async () => {
  answer = 204;
  await show(block("a", "1"));
  assert.equal(document.documentElement.getAttribute("data-weft-live"), "ended");
  await tick(50);
  assert.equal(asked.length, 1);

  const { random } = Math;
  Math.random = () => 0; // no waiting
  try {
    answer = "down";
    await show(block("b", "1"));
    assert.equal(document.documentElement.getAttribute("data-weft-live"), "off");
    answer = "stream";
    await tick(30);
    assert.equal(document.documentElement.getAttribute("data-weft-live"), "on");
  } finally { Math.random = random; }
});

test("keeps what is as before where something was added", async () => {
  const log = [];
  for (const name of ["Keep", "Child"]) rt.island(name, () => { log.push(name); rt.onCleanup(() => log.push(`no ${name}`)); });
  const rest = `<div data-island="Keep" data-state='{"v":1}'>0</div><div><div data-island="Child" data-state='{"v":1}'>0</div></div> <p>a</p>`;
  await show(`<main>${block("a", rest)}</main>`);
  last().send("a", "h1", `<div>banner</div><p>new</p> ${rest}`);
  await tick();
  assert.equal(document.querySelector("main").textContent, "bannernew 00 a");
  // The same nodes, some of them changed.
  last().send("a", "h2", `<div>banner 2</div><p>new</p> ${rest.replace(">a<", ">b<")}`);
  await tick();
  assert.deepEqual(log, ["Keep", "Child"]);
  // The state of an island goes with its name, not with its place among the elements.
  last().send("a", "h3", rest);
  await tick();
  assert.deepEqual(log, ["Keep", "Child"]);
  const keep = rest.slice(0, rest.indexOf("<div><div"));
  last().send("a", "h4", `${keep}<div>x</div>`);
  await tick();
  last().send("a", "h5", `<div>x 2</div>${keep}`);
  await tick();
  assert.deepEqual(log, ["Keep", "Child", "no Child"]);

  // When there are as many as before, nothing moves.
  const cells = (s) => [...s].map((c) => `<b>${c}</b>`).join("");
  last().send("a", "h6", cells("010"));
  await tick();
  const was = [...document.querySelectorAll("b")];
  last().send("a", "h7", cells("100"));
  await tick();
  assert.equal(document.querySelector("main").textContent, "100");
  assert.ok([...document.querySelectorAll("b")].every((n, i) => n === was[i]));
  await show("");
});

test("shows no state on a page without live blocks", async () => {
  const button = `<button data-weft-pause="live">Pause</button>`, state = () => document.documentElement.getAttribute("data-weft-live");
  await show(button + block("a", "1"));
  assert.equal(state(), "on");
  await show(button);
  assert.equal(state(), null);
  document.querySelector("button").click();
  assert.equal(state(), null);
  document.querySelector("button").click();
  assert.equal(state(), null);
});

test("polls when streams are cut off, but not after one cut or an outage", async () => {
  const { random } = Math, { setTimeout: wait } = globalThis;
  const mode = () => /weft-live=(\w+)/.exec(asked.at(-1).url)[1];
  Math.random = () => 0;
  globalThis.setTimeout = (f, ms, ...a) => wait(f, ms === 5e3 ? 1 : ms, ...a); // between polls
  const next = async () => {
    const n = asked.length;
    last().end();
    for (let i = 0; asked.length === n || !last().open; i++) { assert.ok(i < 500, "no request"); await tick(1); }
  };
  const polls = async () => { let n = 0; for (; mode() === "once"; n++) await next(); return n; };
  try {
    await show(block("p", "1"));
    await polls(); // that an earlier test has left
    await next();
    assert.equal(mode(), "stream");
    await next();
    assert.equal(mode(), "once");
    const first = await polls();
    await next();
    assert.equal(await polls(), 2 * first);

    // While the server is gone, no request works, and afterwards streams may.
    answer = "down";
    last().end();
    while (asked.length < 100) await tick(1);
    answer = "stream";
    while (!last().open) await tick(1);
    const n = await polls();
    assert.ok(n <= 12, `${n} polls after an outage`);
  } finally {
    Math.random = random;
    globalThis.setTimeout = wait;
  }
});
