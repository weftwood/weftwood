import assert from "node:assert/strict";
import { test } from "node:test";
import { Window } from "happy-dom";
import { startStyle } from "../src/style.js";

const { window } = Object.assign(globalThis, { window: new Window() });
Object.assign(globalThis, { document: window.document, MutationObserver: window.MutationObserver });
const at = (id, name) => document.getElementById(id).style.getPropertyValue(name);
const settle = () => new Promise((resolve) => setTimeout(resolve, 5));

test("does nothing where CSS has a typed attr()", () => {
  globalThis.CSS = { supports: () => true };
  document.body.innerHTML = `<p id="a" data-style-share="78"></p>`;
  startStyle(["share"]);
  assert.equal(document.getElementById("a").hasAttribute("style"), false);
});

test("sets the variables elsewhere, now and when the page changes", async () => {
  globalThis.CSS = { supports: () => false };
  document.body.innerHTML = `<p id="a" data-style-share="78" data-style-color="oklch(0.6 0.1 180)" style="--own: 1"></p>`;
  startStyle(["color", "share"]);
  assert.equal(at("a", "--share"), "78");
  assert.equal(at("a", "--color"), "oklch(0.6 0.1 180)");

  document.getElementById("a").setAttribute("data-style-share", "12");
  document.getElementById("a").removeAttribute("data-style-color");
  document.body.insertAdjacentHTML("beforeend", `text<div id="b" data-style-share="1"><i id="c" data-style-share="2"></i></div>`);
  await settle();
  assert.equal(at("a", "--share"), "12");
  assert.equal(at("a", "--color"), "");
  assert.equal(at("a", "--own"), "1");
  assert.equal(at("b", "--share"), "1");
  assert.equal(at("c", "--share"), "2");
});

test("a value cannot load a file", async () => {
  const p = document.getElementById("a");
  for (const value of ["url(/x)", "URL(/x)", `image-set("/x" 1x)`, `src("/x")`, `image("/x")`, "u\\72l(/x)"]) {
    p.setAttribute("data-style-share", "3");
    await settle();
    p.setAttribute("data-style-share", value);
    await settle();
    assert.equal(at("a", "--share"), "", value);
  }
  p.setAttribute("data-style-share", `"an image of a url"`);
  await settle();
  assert.equal(at("a", "--share"), `"an image of a url"`);
});
