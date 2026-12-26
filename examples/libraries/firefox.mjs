// Opens every page of the built app in headless Firefox, by a full load and by
// a link: node firefox.mjs ./app. FIREFOX_PATH overrides the browser's path.
import { spawn } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const origin = "http://127.0.0.1:8094";
const mac = "/Applications/Firefox.app/Contents/MacOS/firefox";
const path = process.env.FIREFOX_PATH || (process.platform === "darwin" ? mac : "firefox");
const pages = {
  "/": `document.querySelector(".uplot canvas")?.width > 0`,
  "/editor": `!!document.querySelector(".editor")?.shadowRoot?.querySelector(".cm-line")`,
  "/map": `document.querySelectorAll(".leaflet-tile-loaded").length > 1`,
  "/globe": `document.querySelector("section")?.getAttribute("aria-busy") === "false"`,
};

const app = spawn(process.argv[2], ["-addr", "127.0.0.1:8094"], { stdio: "inherit" });
const firefox = spawn(path, ["--headless", "--no-remote", "--remote-debugging-port", "9340",
  "--profile", mkdtempSync(join(tmpdir(), "weft-firefox-"))], { stdio: "ignore" });

async function connect() {
  for (let i = 0; i < 300; i++) {
    const socket = new WebSocket("ws://127.0.0.1:9340/session");
    if (await new Promise((done) => { socket.onopen = () => done(true); socket.onerror = () => done(false); })) return socket;
    await sleep(100);
  }
  throw new Error("Firefox did not start");
}

let failed = false;
try {
  const socket = await connect();
  const waiting = new Map();
  socket.onmessage = ({ data }) => {
    const message = JSON.parse(data);
    if (message.id) waiting.get(message.id)(message);
    else if (message.params.level === "error") {
      failed = true;
      console.error("console:", message.params.text);
    }
  };
  let id = 0;
  const send = (method, params) => new Promise((done, fail) => {
    waiting.set(++id, (m) => m.type === "error" ? fail(new Error(m.message)) : done(m.result));
    socket.send(JSON.stringify({ id, method, params }));
  });

  const { capabilities } = await send("session.new", { capabilities: {} });
  console.log("Firefox", capabilities.browserVersion);
  await send("session.subscribe", { events: ["log.entryAdded"] });
  const { context } = (await send("browsingContext.getTree", {})).contexts[0];
  const evaluate = async (expression) =>
    (await send("script.evaluate", { expression, target: { context }, awaitPromise: false })).result?.value;
  const check = async (how, page) => {
    for (let i = 0; i < 200; i++) {
      if (await evaluate(`location.pathname === "${page}" && (${pages[page]})`)) return console.log("ok", how, page);
      await sleep(50);
    }
    failed = true;
    console.error("FAIL", how, page);
  };

  await send("browsingContext.navigate", { context, url: origin, wait: "complete" });
  if (!await evaluate(`!!document.createElement("canvas").getContext("webgl2")`)) {
    // Machines without a GPU, such as GitHub's. Chrome's test draws the globe there.
    console.log("skip /globe: this Firefox has no WebGL2");
    delete pages["/globe"];
  }
  for (const page in pages) {
    await send("browsingContext.navigate", { context, url: origin + page, wait: "complete" });
    await check("load", page);
  }
  await send("browsingContext.navigate", { context, url: origin + "/map", wait: "complete" });
  await evaluate("globalThis.sameDocument = true");
  for (const page of [...Object.keys(pages), "/editor"]) {
    await evaluate(`document.querySelector('nav a[href="${page}"]').click()`);
    await check("link", page);
  }
  if (!await evaluate("globalThis.sameDocument")) {
    failed = true;
    console.error("FAIL a link caused a full load");
  }
} catch (error) {
  failed = true;
  console.error(error);
} finally {
  firefox.kill();
  app.kill();
}
process.exit(failed ? 1 : 0);
