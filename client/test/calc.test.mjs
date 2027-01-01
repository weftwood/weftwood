import { test, before, after, beforeEach } from "node:test";
import assert from "node:assert/strict";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

let calc, reported;
const calcs = {};

before(async () => {
  GlobalRegistrator.register({ url: "http://localhost/" });
  globalThis.reportError = (e) => reported.push(e.message);
  calc = await import("../src/calc.js");
  calc.startCalc(calcs);
});

after(() => GlobalRegistrator.unregister());

beforeEach(() => {
  reported = [];
  for (const k in calcs) delete calcs[k];
});

const form = (values) => new Map(Object.entries(values));

test("numbers are as on the server", () => {
  for (const [text, integer, float] of [
    ["", 0, 0], ["5", 5, 5], ["-5", -5, -5], ["1e2", 100, 100], ["5.0", 5, 5], ["5.5", 0, 5.5], ["-0", 0, -0], ["-0.0", 0, -0], ["1e400", 0, 0],
    ["007", 7, 7], [".5", 0, 0.5], [".50e1", 5, 5], ["5.", 0, 0], ["+5", 0, 0], [" 5", 0, 0], ["1e", 0, 0], [".", 0, 0], ["-", 0, 0], ["0x1", 0, 0], ["Infinity", 0, 0],
    ["1200e-2", 12, 12], ["1e-400", 0, 0], ["5.00000000000000000001", 0, 5], ["0e99999999999", 0, 0], ["0".repeat(30) + "7", 7, 7], ["5\n", 0, 0],
    ["9007199254740993", 9007199254740992, 9007199254740992], ["9223372036854775808", 0, 9223372036854775808],
  ]) {
    const f = form({ n: [text] });
    assert.ok(Object.is(calc.int(f, "n"), integer), `int ${text}: ${calc.int(f, "n")}`);
    assert.ok(Object.is(calc.float(f, "n"), float), `float ${text}: ${calc.float(f, "n")}`);
  }
  assert.equal(calc.int(form({ n: ["-5"] }), "n", true), 0);
  assert.equal(calc.int(form({ n: ["9223372036854775808"] }), "n", true), 9223372036854775808);
  assert.equal(calc.int(form({ n: ["18446744073709551616"] }), "n", true), 0);
});

test("a field with two values has none", () => {
  const f = form({ a: ["1", "1"], b: ["1"], c: [""] });
  assert.deepEqual([calc.text(f, "a"), calc.int(f, "a"), calc.float(f, "a"), calc.bool(f, "a"), calc.list(f, "a")], ["", 0, 0, false, ["1", "1"]]);
  assert.deepEqual([calc.text(f, "b"), calc.bool(f, "b"), calc.bool(f, "c"), calc.bool(f, "d"), calc.list(f, "d")], ["1", true, true, false, []]);
});

test("rows are in the order of their numbers", () => {
  const f = form({ "l.10.a": ["ten"], "l.2.a": ["two"], "l.2.b": ["b"], "l.02.a": ["x"], "l.-1.a": ["x"], "l.1e0.a": ["x"], "l.12.a": ["over"], "l.3": ["x"], "ll.4.a": ["x"], "l.5.other": ["y"], "l.x.a": ["x"] });
  assert.deepEqual(calc.rows(f, "l", 12, (row) => ({ a: calc.text(row, "a"), b: calc.text(row, "b") })),
    [{ a: "two", b: "b" }, { a: "", b: "" }, { a: "ten", b: "" }]);
});

test("each output has the values of its own form", () => {
  calcs.a = (f) => calc.text(f, "t");
  document.body.innerHTML = `<output data-weft-calc="a">old</output><template><output data-weft-calc="a">old</output></template>
    <form id="x"><textarea name="t"></textarea><input type="file" name="t"><output data-weft-calc="a"></output><output data-weft-calc="unknown">old</output></form>
    <form><input name="t" value="<b>"><output data-weft-calc="a"></output></form>`;
  document.querySelector("textarea").value = "one\ntwo";
  document.querySelector("textarea").dispatchEvent(new Event("input", { bubbles: true }));
  assert.deepEqual([...document.querySelectorAll("output")].map((o) => o.textContent), ["old", "one\r\ntwo", "old", "<b>"]);
  assert.equal(document.querySelector("template").content.textContent, "old");
  assert.deepEqual(reported, []);
});

test("an output whose function fails is empty, and others go on", () => {
  calcs.bad = () => { throw new RangeError("too large"); };
  calcs.good = () => true;
  document.body.innerHTML = `<form><output data-weft-calc="bad">5</output><output data-weft-calc="good"></output></form>`;
  document.querySelector("form").dispatchEvent(new Event("change", { bubbles: true }));
  assert.equal(document.querySelector("form").textContent, "true");
  assert.deepEqual(reported, ["too large"]);
});

test("a NUL character is as in the text of the server", () => {
  calcs.nul = () => "a\0b\0";
  document.body.innerHTML = `<form><output data-weft-calc="nul"></output></form>`;
  document.querySelector("form").dispatchEvent(new Event("change", { bubbles: true }));
  assert.equal(document.querySelector("form").textContent, "a\uFFFDb\uFFFD");
});

test("a row has its own values, and data of the page is read each time", () => {
  calcs.r = (f, row, data) => `${calc.text(row, "a")}/${calc.rows(f, "l", 9, (r) => calc.text(r, "a"))}/${data.join("+")}`;
  const out = (row, args) => `<output data-weft-calc="r" data-weft-row="${row}"${args ? ` data-weft-args="${args}"` : ""}>old</output>`;
  document.body.innerHTML = `<form><input name="l.0.a" value="x"><input name="l.1.a" value="y"><input name="l.10.a" value="z"><input name="__proto__.a">
    ${out("l.1", "[1,&quot;q&quot;]")}${out("l.0")}${out("l.10")}${out("l.2")}${out("")}</form>`;
  const change = () => document.querySelector("form").dispatchEvent(new Event("change", { bubbles: true }));
  const texts = () => [...document.querySelectorAll("output")].map((o) => o.textContent);
  change();
  assert.deepEqual(texts(), ["y/x,y/1+q", "x/x,y/", "z/x,y/", "", ""]);
  document.querySelector("output").dataset.weftArgs = "[2]";
  change();
  assert.equal(texts()[0], "y/x,y/2");
  assert.deepEqual(reported, []);
});

test("computes after each kind of change", async () => {
  let runs = 0;
  calcs.n = () => ++runs;
  document.body.innerHTML = `<form><output data-weft-calc="n"></output></form>`;
  const f = document.querySelector("form");
  for (const [target, type] of [[f, "input"], [f, "change"], [f, "weft:rows"], [window, "pageshow"], [window, "weft:change"]]) {
    const was = runs;
    target.dispatchEvent(new Event(type, { bubbles: true }));
    assert.equal(runs, was + 1, type);
  }
  const was = runs;
  f.dispatchEvent(new Event("reset", { bubbles: true }));
  assert.equal(runs, was, "the fields have their old values only after the event");
  await new Promise((r) => setTimeout(r, 5));
  assert.equal(runs, was + 1);
});
