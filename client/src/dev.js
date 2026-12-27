// Development only: weft dev reloads the page after an edit. This keeps the state
// of its islands across that reload.
import { island as register, onCleanup, signal } from "./index.js";

const KEY = "weft-dev-state";
const live = new Map(); // island element → Map of state name → [initial JSON, signal]
const page = () => location.pathname + location.search;

let saved = {}; // island → state name → [initial JSON, JSON], until the island activates
try {
  const last = JSON.parse(sessionStorage.getItem(KEY));
  if (last?.page === page()) saved = last.islands;
  sessionStorage.removeItem(KEY);
} catch {}

// JSON has no Infinity or NaN and would write null.
const strict = (_, v) => {
  if (typeof v === "number" && !Number.isFinite(v)) throw new Error("weftwood: not JSON");
  return v;
};

// The same island can appear several times. Without an id, its position counts.
const identify = (el) => {
  const name = el.dataset.island;
  return `${name} ${el.id || [...document.querySelectorAll(`[data-island="${name}"]`)].indexOf(el)}`;
};

/** Registers an island that gets its state back once it is set up. */
export function island(name, setup) {
  register(name, (el, props) => {
    const states = new Map();
    live.set(el, states);
    onCleanup(() => live.delete(el));
    setup(el, props);
    const id = identify(el), old = saved[id];
    delete saved[id];
    for (const state in old) {
      const [initial, value] = old[state], now = states.get(state);
      // New data from the server, or an edited initial value, wins over old state.
      if (now?.[0] === initial) now[1].set(JSON.parse(value));
    }
  });
}

/** A signal for the state called name of the island el. */
export function state(el, name, initial) {
  const s = signal(initial);
  live.get(el).set(name, [JSON.stringify(initial), s]);
  return s;
}

addEventListener("weft-dev:reload", () => {
  const islands = saved; // what is left belongs to islands that are not active yet
  for (const [el, states] of live) {
    if (!el.isConnected) continue;
    for (const [name, [initial, s]] of states) {
      let now;
      try { now = JSON.stringify(s.peek(), strict); } catch {} // a cycle, a BigInt or Infinity is not kept
      if (now && now !== initial) (islands[identify(el)] ??= {})[name] = [initial, now];
    }
  }
  try { sessionStorage.setItem(KEY, JSON.stringify({ page: page(), islands })); } catch {}
});
