// Tests built example apps in Safari: node safari.mjs <directory of binaries> [app...].
// Safari must allow it once: sudo safaridriver --enable, or "Allow remote
// automation" in Safari's Developer settings. WEBDRIVER_URL uses another driver.
import { spawn } from "node:child_process";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const driver = process.env.WEBDRIVER_URL || "http://127.0.0.1:9350";
const children = [];
let session, failures = 0, port = 8120;

async function send(method, path, body) {
  const res = await fetch(driver + path, { method, body: body && JSON.stringify(body) });
  const { value } = await res.json();
  if (value?.error) throw new Error(`${value.error}: ${value.message}`);
  return value;
}

// Safari can answer before the module scripts of the page ran.
async function open(url) {
  await send("POST", `/session/${session}/url`, { url });
  if (!await until(() => read(`document.readyState === "complete"`))) throw new Error(`${url} did not load`);
}
const run = (script) => send("POST", `/session/${session}/execute/sync`, { script, args: [] });
const read = (expression) => run(`return ${expression}`);

function report(name, passed, detail = "") {
  if (!passed) failures++;
  console.log(passed ? "ok  " : "FAIL", name, detail);
}

async function until(probe, ms = 10_000, log = {}) {
  log.probes = log.slowest = 0;
  for (const end = Date.now() + ms; Date.now() < end; await sleep(50)) {
    const start = Date.now();
    try {
      const value = await probe();
      if (value) return value;
    } catch (error) {
      log.error = error.message; // the page may be changing
    }
    log.probes++;
    log.slowest = Math.max(log.slowest, Date.now() - start);
  }
}

async function check(name, expression) {
  const log = {};
  const passed = await until(() => read(expression), 10_000, log);
  // Say what the page looks like, for failures that are hard to repeat.
  const page = passed || await read(`[location.href, document.readyState, document.documentElement.outerHTML].join(" ")`).catch((e) => e.message);
  report(name, passed, passed ? "" : `${JSON.stringify(log)}\n${page}`);
  return passed;
}
const click = (selector) => run(`document.querySelector(${JSON.stringify(selector)}).click()`);

/** Fill fields by CSS selector, then press the form's submit button. */
const submit = (form, fields) => run(`
  const form = document.querySelector(${JSON.stringify(form)});
  for (const [field, value] of Object.entries(${JSON.stringify(fields)})) form.querySelector(field).value = value;
  form.querySelector("[type=submit]").click();`);

/** Start an app and wait until it answers. */
async function start(name, ...args) {
  const addr = `127.0.0.1:${port++}`;
  const app = spawn(join(process.argv[2], name), ["-addr", addr, ...args], { stdio: ["ignore", "ignore", "pipe"] });
  children.push(app);
  app.log = "";
  app.stderr.on("data", (data) => { app.log += data; });
  app.origin = `http://${addr}`;
  if (!await until(() => fetch(app.origin))) throw new Error(`${name} did not start: ${app.log}`);
  return app;
}

const tests = {
  // The checks of compiler/fields_test.go, which run in the page.
  async fieldsapp() {
    const { origin } = await start("fieldsapp");
    await open(origin);
    await check("form fields of islands", `document.querySelector("#answers")?.textContent === "all passed"`);
  },

  async stream() {
    const { origin } = await start("stream", "-slow", "3s");
    const filled = `document.querySelector("#slow-section .ready") && document.querySelector("#metrics-body tr + tr")
      && document.querySelector("#broken-section .failed") && !document.querySelector("weft-late, template")`;
    // Safari's clock for its first page starts up to 2 s after the request, while
    // the browser starts. Measure the second page.
    await open(origin + "/about");
    await open(origin);
    if (!await check("late sections after a load", filled)) {
      // Safari 27.2 has lost a part of this page twice. If it received all of the
      // bytes, it lost them while parsing.
      const sent = Buffer.byteLength(await (await fetch(origin)).text());
      for (let i = 0; i < 5; i++) {
        const got = await read(`performance.getEntriesByType("navigation")[0].decodedBodySize`);
        console.log(`load ${i}: ${got} of ${sent} bytes,`, await read(filled) ? "complete" : "damaged");
        await open(origin);
        await until(() => read(filled), 5000);
      }
    }
    // Safari holds a short page back until it ends, unless the router adds text.
    // The load event comes after the last section, at 3 s or later.
    const load = await until(() => read(`performance.getEntriesByType("navigation")[0].loadEventStart`));
    const paint = await read(`performance.getEntriesByName("first-contentful-paint")[0].startTime`);
    report("the shell shows before the late sections", paint < load - 1000, `${Math.round(paint)} of ${Math.round(load)} ms`);
    await click("#shell-counter button");
    await click("#late-counter button");
    await check("styles from data in a late section and an island", `getComputedStyle(document.querySelector(".meter")).backgroundSize === "78% 3px"
      && getComputedStyle(document.querySelector("#shell-counter")).borderLeftWidth === "2px"`);
    await check("islands in the shell and in a late section",
      `document.querySelector("#shell-counter output").textContent === "1" && document.querySelector("#late-counter output").textContent === "11"`);
    await run("globalThis.sameDocument = true");
    await click(`nav a[href="/about"]`);
    await check("a link", `location.pathname === "/about" && !document.querySelector("#slow-section")`);
    await click(`nav a[href="/"]`);
    await check("late sections after a link", `globalThis.sameDocument && ${filled}`);
  },

  async notes() {
    const { origin } = await start("notes");
    await open(origin + "/invoices");
    await run(`globalThis.invoice = document.querySelector("#new-invoice");
      globalThis.press = (value) => [...invoice.querySelectorAll("button")].find((b) => b.value === value).click();
      press("add:lines"); press("add:lines");
      for (const i of [0, 1, 2]) invoice.querySelector('[name="lines.' + i + '.name"]').value = "line " + i;
      press("remove:lines:1");`);
    await check("rows without a request",
      `document.querySelector("#new-invoice") === globalThis.invoice && document.activeElement.name === "lines.1.name"
        && [...invoice.querySelectorAll("[name$='.name']")].map((e) => e.name + "=" + e.value).join() === "lines.0.name=line 0,lines.1.name=line 2"
        && [...invoice.querySelectorAll("label")].some((l) => l.textContent === "Line 2 item" && l.control === document.activeElement)`);
    await run(`for (const [i, value] of ["4", "38"].entries()) {
        const field = invoice.querySelector('[name="lines.' + i + '.qty"]');
        field.value = value;
        field.dispatchEvent(new Event("input", { bubbles: true }));
      }
      globalThis.sum = document.querySelector("#total-quantity").textContent;
      press("remove:lines:0");`);
    await check("a total while people type",
      `document.querySelector("#new-invoice") === globalThis.invoice && globalThis.sum === "42" && document.querySelector("#total-quantity").textContent === "38"`);
    await check("a result in a row", `[...document.querySelectorAll(".packs")].map((e) => e.textContent).join() === "7 packs"`);
    await open(origin + "/notes");
    // GitHub's Macs ask for reduced motion, which turns the app's own rule off.
    await run(`globalThis.sameDocument = true;
      document.styleSheets[0].insertRule("@view-transition { navigation: auto }", document.styleSheets[0].cssRules.length);
      const start = document.startViewTransition;
      document.startViewTransition = (options) => {
        const transition = start.call(document, options);
        transition.ready.then(() => { globalThis.animated = options.types.join(); }, (e) => { globalThis.animated = String(e); });
        return transition;
      };`);
    await click(`a[href="/notes/welcome"]`);
    await check("a link", `location.pathname === "/notes/welcome" && !!document.querySelector("article button")`);
    await until(async () => {
      await click("article button");
      return read(`document.querySelector("article output").textContent !== "0"`);
    });
    await check("an island after a link", `document.querySelector("article output").textContent !== "0"`);
    await run("history.back()");
    await check("back", `location.pathname === "/notes" && !!document.querySelector("#new-note")`);
    await check("going back is animated", `globalThis.animated === "back"`);
    await run("history.forward()");
    await check("forward", `location.pathname === "/notes/welcome" && !!document.querySelector("article h1")`);
    await run("history.back()");
    await check("back again", `!!document.querySelector("#new-note")`);
    await run(`document.querySelector("#new-note textarea").value = "Half a note"`);
    await click(`a[href="/notes/welcome"]`);
    await check("a link away from a half-filled form", `!!document.querySelector("article h1")`);
    await run("history.back()");
    await check("back keeps the text", `document.querySelector("#new-note textarea")?.value === "Half a note"`);
    await submit("#new-note", { "[name=title]": "Welcome", textarea: "Draft" });
    await check("a form error keeps the draft and moves focus",
      `!!document.querySelector("#new-note [role=alert]") && document.querySelector("#new-note textarea").value === "Draft"
        && document.activeElement.name === "title"`);
    await submit("#new-note", { "[name=title]": "From Safari", textarea: "Saved" });
    await check("a form redirects",
      `globalThis.sameDocument && document.querySelector("article h1")?.textContent === "From Safari"`);
    await run(`document.querySelector("main").insertAdjacentHTML("beforeend",
      '<form id="find" action="/notes"><input name="q" value="a b"><button name="by" value="title" type="submit">Find</button></form>')`);
    await submit("#find", {});
    await check("a GET form", `globalThis.sameDocument && location.search === "?q=a+b&by=title" && !!document.querySelector("#new-note")`);
    await open(origin + "/attachments");
    await run(`const data = new DataTransfer();
      data.items.add(new File([new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10])], "a.png", { type: "image/png" }));
      document.querySelector("#attach-image [type=file]").files = data.files;`);
    // The module for fields loads after the page.
    await check("the module for fields", `performance.getEntriesByType("resource").some((e) => e.name.includes("/chunks/fields-"))`);
    await submit("#attach-image", { "[name=caption]": "x" });
    await check("a file stays after a mistake in another field",
      `!!document.querySelector("#attach-image [name=caption][aria-invalid=true]") && document.querySelector("#attach-image [type=file]").files[0]?.name === "a.png"`);
    // Same host, other port: the case in which Safari applied form-action to links.
    const other = (await start("ui-gallery")).origin + "/";
    await run(`const a = document.createElement("a"); a.href = "${other}"; document.querySelector("main").append(a); a.click()`);
    await check("a link to another origin after a form", `location.href === "${other}"`);
  },

  async auth() {
    const app = await start("auth");
    await open(app.origin + "/dashboard");
    await check("a protected page asks to sign in", `location.pathname === "/login"`);
    await open(app.origin + "/signup");
    await submit("form.auth-form", { "[name=email]": "safari@example.com" });
    // Safari reports a new page as loaded too early if this answer arrives during the load.
    await check("asking for the email", `location.search === "?sent=1" && !document.querySelector("form.auth-form")`);
    // The app logs its emails.
    const link = await until(() => app.log.match(/\((http:\S+\/signup\/confirm\S+)\)/)?.[1]);
    await open(link);
    await submit("form.auth-form", { "[name=password]": "correct horse battery staple" });
    await check("signing up", `location.pathname === "/dashboard" && document.body.innerText.includes("safari@example.com")`);
    await open(app.origin + "/dashboard");
    await check("the session cookie over plain HTTP", `location.pathname === "/dashboard"`);
  },

  async "ui-gallery"() {
    const { origin } = await start("ui-gallery");
    await open(origin);
    const id = await read(`document.querySelector("dialog").id`);
    await click(`[commandfor="${id}"][command="show-modal"]`);
    await check("a dialog opens", `document.getElementById("${id}").matches(":modal")`);
    await click(`dialog[open] [commandfor="${id}"]`);
    await check("a dialog closes", `!document.getElementById("${id}").open`);
    await click(".ui-tab:nth-child(2) > summary");
    await check("a tab opens and the others close", `[...document.querySelector(".ui-tabs").children].map((tab) => tab.open).join() === "false,true,false"`);
    await click('[popovertarget="language-help"]');
    await check("a tooltip opens", `document.getElementById("language-help").matches(":popover-open")`);
    await click('[popovertarget="overlay-menu"]');
    await check("a menu opens at its button", `document.getElementById("overlay-menu").matches(":popover-open") && (!CSS.supports("position-area", "top")
      || Math.abs(document.getElementById("overlay-menu").getBoundingClientRect().left - document.querySelector("[popovertarget=overlay-menu]").getBoundingClientRect().left) < 2)`);
    await click("#overlay-menu [type=submit]");
    await check("a toast", `document.querySelector(".ui-toast").open && document.querySelector(".ui-toast").innerText.includes("Entry duplicated.")`);
    await click(".ui-toast-close");
    await check("a toast closes", `!document.querySelector(".ui-toast").checkVisibility()`);
    await click('[commandfor="overlay-sheet"][command="show-modal"]');
    await check("a side panel slides in", `Math.abs(document.getElementById("overlay-sheet").getBoundingClientRect().right - innerWidth) < 2`);
    await click('#overlay-sheet [command="close"]');
    await check("a side panel closes", `!document.getElementById("overlay-sheet").checkVisibility()`);
    await open(origin + "/?due=2026-01-31&status=Paid");
    // The page may not have started its islands yet.
    await until(async () => {
      if (await read(`document.querySelector(".ui-date-popover").matches(":popover-open")`)) return true;
      await click(".ui-date-trigger");
      await sleep(300);
    });
    await check("a calendar opens at the date", `document.activeElement.dataset.date === "2026-01-31"`);
    await click('[data-date="2026-01-15"]');
    await check("choosing a date", `document.querySelector("[name=due]").value === "2026-01-15" && document.activeElement.matches(".ui-date-trigger")`);
    await click('.ui-sort[href*="sort=amount"]');
    await check("sorting a table", `scrollY > 0 && document.activeElement.textContent === "Amount" && location.search === "?due=2026-01-31&sort=amount&status=Paid" && !!document.querySelector("[aria-sort=ascending] [href*=desc]")`);
  },

  async live() {
    const { origin } = await start("live");
    const page = `${origin}/auctions/clock`;
    const highest = (amount) => `document.querySelector("#highest").textContent === "$${amount}"`;
    const bid = async (amount) => {
      const res = await fetch(page, { method: "POST", body: new URLSearchParams({ name: "Node", amount }), redirect: "manual" });
      if (res.status !== 303) throw new Error(`the bid got status ${res.status}`);
    };
    await open(page);
    await check("a live block connects", `document.documentElement.dataset.weftLive === "on"`);
    await run(`document.querySelector("details").open = true;
      document.querySelector("#notes").value = "a gift";
      document.querySelector("#notes").focus();
      document.querySelector(".watch").click();`);
    await bid(500);
    await check("an update keeps what the visitor did", `${highest(500)} && document.querySelector("details").open
      && document.querySelector("#notes").value === "a gift" && document.activeElement.id === "notes"
      && document.querySelector(".watch").ariaPressed === "true"`);
    await click("[data-weft-pause]");
    await check("pausing", `document.documentElement.dataset.weftLive === "paused"`);
    await bid(600);
    await click("[data-weft-pause]");
    await check("resuming catches up", highest(600));
    await run(`globalThis.sameDocument = true`);
    await click("nav a");
    await check("live rows after a link", `globalThis.sameDocument && document.querySelector("#row-clock")?.textContent.includes("$600")
      && document.documentElement.dataset.weftLive === "on"`);
    await bid(700);
    await check("a live row", `document.querySelector("#row-clock").textContent.includes("$700")`);
  },

  async shader() {
    const { origin } = await start("shader");
    await open(origin);
    if (!await read(`!!document.createElement("canvas").getContext("webgl2")`)) {
      return console.log("skip shaders: no WebGL2 on this machine");
    }
    await check("a shader", `document.querySelector("canvas").dataset.shader === "ready"`);
  },

  async libraries() {
    const { origin } = await start("libraries");
    const pages = {
      "/": `document.querySelector(".uplot canvas")?.width > 0`,
      "/editor": `!!document.querySelector(".editor")?.shadowRoot?.querySelector(".cm-line")`,
      "/map": `document.querySelectorAll(".leaflet-tile-loaded").length > 1`,
      "/globe": `document.querySelector("section")?.getAttribute("aria-busy") === "false"`,
    };
    await open(origin);
    if (!await read(`!!document.createElement("canvas").getContext("webgl2")`)) delete pages["/globe"];
    for (const page in pages) {
      await open(origin + page);
      await check(`load ${page}`, pages[page]);
    }
    for (const page in pages) {
      await click(`nav a[href="${page}"]`);
      await check(`link ${page}`, `location.pathname === "${page}" && (${pages[page]})`);
    }
  },
};

try {
  if (!process.env.WEBDRIVER_URL) children.push(spawn("safaridriver", ["--port", "9350"], { stdio: "inherit" }));
  if (!await until(() => send("GET", "/status"))) throw new Error("safaridriver did not start");
  const { sessionId, capabilities } = await send("POST", "/session", {
    capabilities: { alwaysMatch: { browserName: "safari" } },
  });
  session = sessionId;
  console.log("Safari", capabilities.browserVersion);
  for (const name of process.argv.length > 3 ? process.argv.slice(3) : Object.keys(tests)) {
    console.log(`\n${name}`);
    await tests[name]().catch((error) => report(name, false, error.message));
  }
} catch (error) {
  report("start", false, error.message);
} finally {
  if (session) await send("DELETE", `/session/${session}`).catch(() => {});
  for (const child of children) child.kill();
}
process.exit(failures ? 1 : 0);
