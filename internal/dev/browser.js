// This module runs only behind the development proxy.
const stylesheet = new CSSStyleSheet();
stylesheet.replaceSync(`
  :host {
    position: fixed;
    inset: 0;
    z-index: 2147483647;
    background: rgb(0 0 0 / 70%);
    color: #f8f8f8;
    font: 14px/1.5 system-ui, sans-serif;
    overflow: auto;
  }
  section {
    margin: 5vh auto;
    max-width: 70rem;
    padding: 1.5rem;
    background: #202023;
    border-top: 4px solid #fa7373;
  }
  pre { white-space: pre-wrap; overflow-wrap: anywhere; }
`);

let overlay;
function showError({ diagnostics, log }) {
  if (!overlay) {
    overlay = document.createElement("weft-dev-overlay");
    const root = overlay.attachShadow({ mode: "open" });
    root.adoptedStyleSheets = [stylesheet];
    const section = document.createElement("section");
    section.setAttribute("role", "alert");
    const title = document.createElement("h1");
    title.textContent = "Weft dev error";
    const locations = document.createElement("pre");
    const output = document.createElement("pre");
    section.append(title, locations, output);
    root.append(section);
    document.body.append(overlay);
  }
  const [locations, output] = overlay.shadowRoot.querySelectorAll("pre");
  locations.textContent = diagnostics.map(({ file, line, col, code, message }) => {
    const location = file ? `${file}:${line}:${col}: ` : "";
    return `${location}${code}: ${message}`;
  }).join("\n");
  output.textContent = log;
}

// An island that fails in the browser, such as a shader that does not compile. The server
// knows nothing of it: its "ok", also the first one after a load, leaves this error while the island is there.
let broken, island;
document.addEventListener("weftwood:island-error", ({ detail, target }) => {
  island = target;
  console.error(detail);
  showError(broken = { diagnostics: [], log: detail?.message ?? String(detail) });
});

function swapCSS(pairs) {
  for (const { from, to } of pairs) {
    for (const link of document.querySelectorAll('link[rel~="stylesheet"][href]')) {
      if (link.href === new URL(from, location.origin).href) link.href = to;
    }
  }
}

let revision = document.querySelector('meta[name="weft-dev-revision"]')?.content;
let delay = 250;

function connect() {
  const url = new URL("/__weft/events", location.origin);
  if (revision) url.searchParams.set("since", revision);
  const source = new EventSource(url);
  source.onopen = () => { delay = 250; };
  const listen = (kind, apply) => source.addEventListener(kind, event => {
    if (!(event instanceof MessageEvent)) return;
    if (event.lastEventId) revision = event.lastEventId;
    apply(JSON.parse(event.data));
  });
  listen("reload", () => {
    source.close();
    dispatchEvent(new Event("weft-dev:reload")); // client/src/dev.js saves island state
    location.reload();
  });
  listen("css", swapCSS);
  listen("error", showError);
  listen("ok", () => {
    if (island?.isConnected) return showError(broken);
    overlay?.remove();
    overlay = undefined;
  });
  source.onerror = event => {
    if (event instanceof MessageEvent) return;
    source.close();
    setTimeout(connect, delay);
    delay = Math.min(delay * 2, 4000);
  };
}

connect();
