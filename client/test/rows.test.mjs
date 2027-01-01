import { test, before, after, beforeEach } from "node:test";
import assert from "node:assert/strict";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

before(async () => {
  GlobalRegistrator.register({ url: "http://localhost/" });
  // Happy DOM lacks both.
  Object.defineProperty(Attr.prototype, "nodeValue", { get() { return this.value; }, set(v) { this.value = v; } });
  const { closest } = Element.prototype;
  Element.prototype.closest = function (s) { return closest.call(this, s.replace(":enabled", ":not(:disabled)")); };
  const { startRows } = await import("../src/rows.js");
  startRows();
  startRows(); // which must not add two rows for a click
});

after(() => GlobalRegistrator.unregister());

const BLANK = 2000000010;
const row = (list, i, more = "", value = "") =>
  `<div title="Row ${i + 1}"><label for="${list}-${i}">Line ${i + 1} of it</label><input id="${list}-${i}" name="${list}.${i}.name" value="${value}"${i === BLANK ? " autofocus" : ""}>` +
  `${more}<button name="_weft_row" value="remove:${list}:${i}"><b>Remove ${i + 1}</b></button></div>`;
const rows = (list, values, { more = "", blank = more, min = 0, max = 5 } = {}) =>
  values.map((v, i) => row(list, i, more, v)).join("") + `<template data-weft-rows="${list}" data-min="${min}" data-max="${max}">${row(list, BLANK, blank)}</template>`;
const add = (list) => `<button name="_weft_row" value="add:${list}">Add</button>`;
const show = (html) => { document.body.innerHTML = `<form>${html}</form>`; };

const button = (value) => [...document.querySelectorAll("button")].find((b) => b.value === value);
// Clicks a button and says whether the browser would send the form.
const click = (value, init = {}, target = button(value)) => target.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, ...init }));
const names = () => [...document.querySelectorAll("input")].map((c) => c.name + "=" + c.value).join(" ");

beforeEach(() => { document.body.innerHTML = ""; });

// left checks that a click is left to the server, and changes nothing.
const left = (value, init) => {
  const before = document.body.innerHTML;
  assert.equal(click(value, init), true);
  assert.equal(document.body.innerHTML, before);
};

test("adds a row at the end and moves the focus there", () => {
  show(rows("lines", ["a"], { max: 3 }) + add("lines"));
  assert.equal(click("add:lines"), false);
  assert.equal(names(), "lines.0.name=a lines.1.name=");
  const [, added] = document.querySelectorAll("form > div");
  assert.equal(added.title, "Row 2");
  assert.equal(added.textContent, "Line 2 of itRemove 2");
  assert.equal(added.querySelector("label").htmlFor, "lines-1");
  assert.equal(added.querySelector("button").value, "remove:lines:1");
  assert.equal(added.nextElementSibling.localName, "template");
  assert.equal(document.activeElement, added.querySelector("input"));
  click("add:lines");
  assert.equal(button("add:lines").disabled, true);
  // The template is as it was.
  assert.match(document.querySelector("template").innerHTML, /name="lines\.2000000010\.name"/);
});

test("removes a row, and the others keep their elements and what people typed", () => {
  show(rows("lines", ["a", "b", "c"], { min: 1, more: '<textarea name="lines.N.text"></textarea><input type="checkbox" name="x">' }).replace(/lines\.N/g, "other") + add("lines"));
  const [, , last] = document.querySelectorAll("form > div"), [input, box] = last.querySelectorAll("input");
  input.value = "typed";
  box.checked = true;
  last.querySelector("textarea").append("more text");
  assert.equal(click("remove:lines:1", {}, button("remove:lines:1").firstChild), false);
  assert.equal(last.title, "Row 2");
  assert.equal(input.name + input.value + box.checked, "lines.1.nametypedtrue");
  assert.equal(document.activeElement, input);
  assert.equal(button("remove:lines:0").disabled, false);
  click("remove:lines:1");
  assert.equal(document.activeElement.name, "lines.0.name");
  assert.equal(button("remove:lines:0").disabled, true);
});

test("without rows, the focus is on the button that adds one", () => {
  show(rows("lines", ["a"]) + add("lines"));
  assert.equal(click("remove:lines:0"), false);
  assert.equal(names(), "");
  assert.equal(document.activeElement, button("add:lines"));
  assert.equal(click("add:lines"), false);
  assert.equal(names(), "lines.0.name=");
});

test("changes only the list of the button", () => {
  const lists = ["line", "lines", "a", "a:1", "$&.*[x]\\".replace(".", ""), "add:a"];
  for (const list of lists) {
    show(lists.map((l) => rows(l, ["x", "y"], { max: 3 }) + add(l)).join("").replace(/\\/g, "\\"));
    const count = () => lists.map((l) => [...document.querySelectorAll("input")].filter((c) => c.name.split(".")[0] === l).length).join();
    const want = (n) => lists.map((l) => l === list ? n : 2).join();
    assert.equal(click("add:" + list), false, list);
    assert.equal(count(), want(3));
    assert.deepEqual([...document.querySelectorAll("button")].filter((b) => b.disabled).map((b) => b.value), ["add:" + list]);
    assert.equal(click(`remove:${list}:0`), false, list);
    assert.equal(click(`remove:${list}:0`), false, list);
    assert.equal(count(), want(1));
  }
});

test("another form with the same list stays as it is", () => {
  document.body.innerHTML = `<form>${rows("lines", ["a"])}${add("lines")}</form><form id="f">${rows("lines", ["b"])}</form><button form="f" name="_weft_row" value="add:lines" id="out">Add</button>`;
  click("", {}, document.getElementById("out"));
  assert.equal(names(), "lines.0.name=a lines.0.name=b lines.1.name=");
});

test("replaces ten numbers", () => {
  show(rows("lines", ["a"], { blank: [...Array(11).keys()].map((n) => BLANK + n).join(), more: "0" }) + add("lines"));
  click("add:lines");
  assert.match(document.querySelectorAll("form > div")[1].textContent, /1,2,3,4,5,6,7,8,9,10,2000000020/);
});

test("the second click of a double click removes nothing", () => {
  show(rows("lines", ["a", "b", "c"]) + add("lines"));
  click("remove:lines:0", { detail: 1 });
  assert.equal(click("remove:lines:0", { detail: 2 }), false);
  assert.equal(names(), "lines.0.name=b lines.1.name=c");
  click("add:lines", { detail: 1 });
  click("add:lines", { detail: 2 });
  assert.equal(names(), "lines.0.name=b lines.1.name=c lines.2.name= lines.3.name=");
});

test("leaves to the server what it cannot be sure of", () => {
  const both = () => { left("add:lines"); left("remove:lines:0"); };
  const page = (html = rows("lines", ["a", "b"]), more = "") => show(html + add("lines") + more);

  page(row("lines", 0) + row("lines", 1)); // no template
  both();
  page(rows("other", ["a"]) + row("lines", 0));
  both();
  page(undefined, '<input name="x" aria-invalid="true">');
  both();
  // Happy DOM does not know :empty; TestE2EChromeInvoicesInstant has an alert.
  page(rows("lines", ["a", "b"], { blank: '<i data-island="Like"></i>' }));
  both();
  page(rows("lines", ["a", "b"], { blank: "<script>1</script>" }));
  both();
  // The marks of a late and a live part, as the parser of the browser leaves them.
  for (const mark of ['<!--?start name="w:f26696c2-2-"-->', "<!--w:v:f9cc56b964e6-2-->"]) {
    page(rows("lines", ["a", "b"], { more: mark }));
    both();
  }
  page(rows("lines", ["a", "b"], { more: "<!-- new: 1 -->" }));
  assert.equal(click("add:lines"), false);
  // The rows are not all there, in order and right before the template.
  page(row("lines", 1) + row("lines", 0) + rows("lines", []));
  both();
  page(row("lines", 0) + "<hr>" + rows("lines", []));
  both();
  page(rows("lines", ["a", "b"]).replace("<template", "<hr><template"));
  both();
  page(row("lines", 0) + rows("lines", ["a", "b"]));
  both();
  page(row("lines", 0) + row("lines", 2) + rows("lines", []));
  both();
  page(undefined, '<input name="lines.7.name">');
  both();
  page(rows("lines", ["a", "b"], { max: 0 }));
  both();
  // A row that needs another number does not look like the template.
  for (const [from, to] of [["Line 2 of", "Line 2 or"], ["<b>Remove 2</b>", "Remove 2"], ["</label><input id=\"lines-1\"", "</label><i></i><input id=\"lines-1\""], ['title="Row 2"', ""]]) {
    assert.ok(rows("lines", ["a", "b"]).includes(from));
    page(rows("lines", ["a", "b"]).replace(from, to));
    left("remove:lines:0");
    // Nor does it matter if the row keeps its number.
    assert.equal(click("remove:lines:1"), false);
    assert.equal(names(), "lines.0.name=a");
  }

  page();
  button("add:lines").disabled = true;
  click("add:lines");
  assert.equal(names(), "lines.0.name=a lines.1.name=b");
  page();
  document.querySelector("form").addEventListener("click", (e) => e.preventDefault(), { once: true });
  assert.equal(click("add:lines"), false);
  assert.equal(names(), "lines.0.name=a lines.1.name=b");
  // An empty place for errors is no error.
  page(undefined, '<p role="alert"></p>');
  assert.equal(click("add:lines"), false);
  assert.equal(names(), "lines.0.name=a lines.1.name=b lines.2.name=");
});

test("other buttons and templates do nothing", () => {
  show(`<template><p>app</p></template><button>Save</button><button value="add:lines">x</button>` + rows("lines", ["a"]));
  for (const b of document.querySelectorAll("form > button")) assert.equal(click("", {}, b), true);
  assert.equal(names(), "lines.0.name=a");
  assert.equal(document.dispatchEvent(new MouseEvent("click", { cancelable: true })), true);
});

test("the results of weft:calc may differ, and only their row gets a number", () => {
  const more = (i, text) => `<output data-weft-calc="x" data-weft-row="lines.${i}" data-weft-args="[2000000012]" title="No. ${i}">${text}</output>`;
  const html = (texts) => rows("lines", ["a", "b", "c"]).replace(/<button name="_weft_row" value="remove:lines:(\d+)/g, (all, i) => more(i, +i === BLANK ? texts[3] : texts[i]) + all);
  const outputs = () => [...document.querySelectorAll("output")].map((o) => [o.dataset.weftRow, o.dataset.weftArgs, o.title, o.textContent].join());
  for (const texts of [["5", "6", "7", ""], ["", "", "", "0"], ["x", "", "y", "2000000010"]]) {
    show(html(texts) + add("lines"));
    assert.equal(click("remove:lines:0"), false);
    assert.equal(click("add:lines"), false);
    assert.deepEqual(outputs(), [texts[1], texts[2], texts[3]].map((t, i) => `lines.${i},[2000000012],No. ${i},${t}`));
  }
  // Any other output is as in the blank row.
  show(html(["5", "6", "7", ""]).replaceAll("data-weft-calc", "data-calc") + add("lines"));
  left("remove:lines:0");
});
