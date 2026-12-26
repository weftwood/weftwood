import assert from "node:assert/strict";
import { test } from "node:test";
import { GlobalRegistrator } from "@happy-dom/global-registrator";

import { flush, root, signal } from "../src/index.js";
import { shader } from "../src/shader.js";

function createHarness({ reducedMotion = false, webgl = true, parallelFrames = 0, linkError = "", activeUniforms = null } = {}) {
  const ios = new Map();
  const ros = new Map();
  const rafQueue = new Map();
  let nextRaf = 1;
  let now = 1000;
  const contexts = [];
  const winListeners = new Map();

  const mqListeners = new Set();
  const mq = {
    matches: reducedMotion,
    addEventListener(type, fn) { if (type === "change") mqListeners.add(fn); },
    removeEventListener(type, fn) { if (type === "change") mqListeners.delete(fn); },
    setMatches(v) {
      this.matches = v;
      for (const fn of [...mqListeners]) fn({ matches: v });
    },
  };

  class MockIO {
    constructor(cb) { this.cb = cb; this.targets = new Set(); }
    observe(el) { this.targets.add(el); ios.set(el, this); }
    disconnect() { for (const el of this.targets) if (ios.get(el) === this) ios.delete(el); this.targets.clear(); }
  }

  class MockRO {
    constructor(cb) { this.cb = cb; this.targets = new Set(); }
    observe(el) { this.targets.add(el); ros.set(el, this); }
    disconnect() { for (const el of this.targets) if (ros.get(el) === this) ros.delete(el); this.targets.clear(); }
  }

  const origAdd = globalThis.addEventListener.bind(globalThis);
  const origRem = globalThis.removeEventListener.bind(globalThis);
  globalThis.addEventListener = (type, fn, opt) => {
    if (!winListeners.has(type)) winListeners.set(type, new Set());
    winListeners.get(type).add({ fn, opt });
    origAdd(type, fn, opt);
  };
  globalThis.removeEventListener = (type, fn, opt) => {
    const set = winListeners.get(type);
    if (set) for (const item of set) if (item.fn === fn) set.delete(item);
    origRem(type, fn, opt);
  };

  globalThis.IntersectionObserver = MockIO;
  globalThis.ResizeObserver = MockRO;
  globalThis.matchMedia = () => mq;
  globalThis.requestAnimationFrame = (cb) => {
    const id = nextRaf++;
    rafQueue.set(id, cb);
    return id;
  };
  globalThis.cancelAnimationFrame = (id) => {
    rafQueue.delete(id);
  };
  Object.defineProperty(globalThis, "devicePixelRatio", { value: 2, configurable: true });

  function makeGL(canvas) {
    let lost = false;
    let pollsLeft = parallelFrames;
    let linked = false;
    let deletedPrograms = 0;
    const sources = [];
    const uniformValues = new Map();
    const draws = [];
    let linkStatusReads = 0;
    let completionReads = 0;
    let loseCalls = 0;
    let restoreCalls = 0;

    const loseExt = {
      loseContext() {
        if (lost) return;
        lost = true;
        loseCalls++;
        const ev = new Event("webglcontextlost", { cancelable: true });
        queueMicrotask(() => canvas.dispatchEvent(ev));
      },
      restoreContext() {
        if (!lost) return;
        lost = false;
        restoreCalls++;
        pollsLeft = parallelFrames;
        linked = false;
        queueMicrotask(() => canvas.dispatchEvent(new Event("webglcontextrestored")));
      },
    };

    const parallelExt = parallelFrames > 0 ? { COMPLETION_STATUS_KHR: 0x91b1 } : null;

    const gl = {
      canvas,
      sources,
      uniformValues,
      draws,
      get linkStatusReads() { return linkStatusReads; },
      get completionReads() { return completionReads; },
      get loseCalls() { return loseCalls; },
      get restoreCalls() { return restoreCalls; },
      get deletedPrograms() { return deletedPrograms; },
      isContextLost: () => lost,
      getExtension(name) {
        if (name === "WEBGL_lose_context") return loseExt;
        if (name === "KHR_parallel_shader_compile") return parallelExt;
        return null;
      },
      createProgram: () => (lost ? null : { id: Math.random() }),
      createShader: (type) => (lost ? null : { type }),
      shaderSource: (s, src) => { s.src = src; sources.push(src); },
      compileShader: () => {},
      attachShader: () => {},
      deleteShader: () => {},
      linkProgram: () => { linked = true; },
      deleteProgram: () => { deletedPrograms++; },
      getProgramParameter(prog, p) {
        if (p === 0x91b1) {
          completionReads++;
          if (pollsLeft > 0) { pollsLeft--; return false; }
          return true;
        }
        if (p === 0x8b82) {
          linkStatusReads++;
          return !lost && linked && !linkError;
        }
        return false;
      },
      getShaderInfoLog: () => linkError,
      getProgramInfoLog: () => "",
      useProgram: () => {},
      getUniformLocation(prog, name) {
        if (activeUniforms && !activeUniforms.includes(name)) return null;
        return { name };
      },
      viewport: () => {},
      uniform1f(loc, v) { if (loc) uniformValues.set(loc.name, v); },
      uniform1i(loc, v) { if (loc) uniformValues.set(loc.name, v); },
      uniform2f(loc, a, b) { if (loc) uniformValues.set(loc.name, [a, b]); },
      drawArrays(mode, first, count) { draws.push([mode, first, count]); },
    };
    contexts.push(gl);
    return gl;
  }

  function makeCanvas(w = 200, h = 100) {
    const canvas = document.createElement("canvas");
    let cw = w, ch = h;
    Object.defineProperty(canvas, "clientWidth", { get: () => cw, configurable: true });
    Object.defineProperty(canvas, "clientHeight", { get: () => ch, configurable: true });
    canvas.setSize = (nw, nh) => {
      cw = nw; ch = nh;
      ros.get(canvas)?.cb([]);
    };
    canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: cw, height: ch });
    canvas.getContextCalls = [];
    canvas.getContext = (kind, opts) => {
      canvas.getContextCalls.push({ kind, opts });
      if (kind !== "webgl2" || !webgl) return null;
      if (!canvas._gl) canvas._gl = makeGL(canvas);
      return canvas._gl;
    };
    document.body.appendChild(canvas);
    return canvas;
  }

  const setVisible = (canvas, v) => {
    ios.get(canvas)?.cb([{ isIntersecting: v }]);
  };

  const stepFrame = (dtMs = 16) => {
    now += dtMs;
    const batch = [...rafQueue.entries()];
    rafQueue.clear();
    for (const [, cb] of batch) cb(now);
  };

  const liveCount = () => contexts.filter((g) => !g.isContextLost()).length;

  return {
    mq, contexts, winListeners, rafQueue, makeCanvas, setVisible, stepFrame, liveCount,
    restore() {
      globalThis.addEventListener = origAdd;
      globalThis.removeEventListener = origRem;
    },
  };
}

async function withDOM(opts, fn) {
  GlobalRegistrator.register({ url: "http://localhost/" });
  const h = createHarness(opts);
  const disposers = [];
  const mount = (...args) => {
    let d;
    root((dispose) => {
      d = dispose;
      shader(...args);
    });
    disposers.push(d);
    return d;
  };
  try {
    await fn(h, mount);
  } finally {
    for (const d of disposers) d();
    h.restore();
    await GlobalRegistrator.unregister();
  }
}

test("lazy context creation, full-screen triangle, ratio cap, reactive uniforms, and off-screen pause", async () => {
  await withDOM({ activeUniforms: ["u_resolution", "u_ratio", "u_time", "level", "dark"] }, async (h, mount) => {
    const canvas = h.makeCanvas(0, 0); // display: none initially
    const level = signal(3);
    const dark = signal(true);
    const dispose = mount(canvas, "void main(){color=vec4(1.0);}", [
      ["level", 0, () => level()],
      ["dark", 1, () => dark()],
    ], "waves.weft", 10);

    // Off-screen and zero-size: no context created.
    assert.equal(canvas.getContextCalls.length, 0);
    h.setVisible(canvas, true);
    assert.equal(canvas.getContextCalls.length, 0, "display:none canvas must not get a WebGL2 context");

    // Give canvas nonzero size -> creates context with required options.
    canvas.setSize(200, 100);
    assert.equal(canvas.getContextCalls.length, 1);
    assert.deepEqual(canvas.getContextCalls[0].opts, {
      premultipliedAlpha: true,
      antialias: false,
      powerPreference: "low-power",
    });
    // Pointer listener must NOT be attached when u_pointer/u_motion are inactive.
    assert.equal(h.winListeners.get("pointermove")?.size || 0, 0);

    h.stepFrame(16);
    const gl = canvas._gl;
    assert.equal(canvas.dataset.shader, "ready");
    assert.deepEqual(gl.draws[0], [4, 0, 3], "draws one full-screen triangle");
    assert.equal(gl.uniformValues.get("u_ratio"), 1.5, "ratio capped at 1.5");
    assert.deepEqual(gl.uniformValues.get("u_resolution"), [300, 150]);
    assert.equal(gl.uniformValues.get("level"), 3);
    assert.equal(gl.uniformValues.get("dark"), 1);

    // Fragment prelude includes #version 300 es, precision, built-ins, out vec4 color, #line 1.
    const fragSrc = gl.sources[0];
    assert.match(fragSrc, /^#version 300 es\nprecision highp float;/);
    assert.match(fragSrc, /out vec4 color;\n#line 1\n/);

    // Time advances on screen, clamped on large gaps (hidden tab return).
    h.stepFrame(20);
    const t1 = gl.uniformValues.get("u_time");
    assert.ok(t1 > 0 && t1 <= 0.05);
    h.stepFrame(5000); // 5 second gap -> clamped to 0.05s
    const t2 = gl.uniformValues.get("u_time");
    assert.ok(Math.abs(t2 - t1 - 0.05) < 1e-6, `dt must be clamped to 0.05s, got ${t2 - t1}`);

    // Reactive uniform change appears on next frame.
    level.set(7);
    dark.set(false);
    flush();
    h.stepFrame(16);
    assert.equal(gl.uniformValues.get("level"), 7);
    assert.equal(gl.uniformValues.get("dark"), 0);

    // Off-screen stops rAF and freezes u_time.
    const drawsBefore = gl.draws.length;
    const timeBefore = gl.uniformValues.get("u_time");
    h.setVisible(canvas, false);
    assert.equal(h.rafQueue.size, 0, "off-screen canvas must cancel rAF");
    h.stepFrame(1000);
    assert.equal(gl.draws.length, drawsBefore);

    // Returning on screen resumes from frozen u_time without jumping.
    h.setVisible(canvas, true);
    h.stepFrame(1000);
    assert.equal(gl.uniformValues.get("u_time"), timeBefore);

    // Cleanup disposes GL program and loses context.
    dispose();
    assert.equal(gl.deletedPrograms, 1);
    assert.equal(gl.isContextLost(), true);
  });
});

test("reduced motion draws one still frame with u_time=10, u_motion=0, and redraws on uniform or resize change", async () => {
  await withDOM({ reducedMotion: true }, async (h, mount) => {
    const canvas = h.makeCanvas(100, 50);
    const hue = signal(1);
    mount(canvas, "void main(){color=vec4(1.0);}", [["hue", 0, () => hue()]], "still.weft", 5);
    h.setVisible(canvas, true);
    h.stepFrame(16);

    const gl = canvas._gl;
    assert.equal(gl.draws.length, 1);
    assert.equal(h.rafQueue.size, 0, "reduced motion must stop after one frame");
    assert.equal(gl.uniformValues.get("u_time"), 10);
    assert.equal(gl.uniformValues.get("u_motion"), 0);
    assert.equal(gl.uniformValues.get("hue"), 1);

    // Uniform change triggers exactly one redraw.
    hue.set(2);
    flush();
    assert.equal(h.rafQueue.size, 1);
    h.stepFrame(16);
    assert.equal(gl.draws.length, 2);
    assert.equal(gl.uniformValues.get("hue"), 2);
    assert.equal(h.rafQueue.size, 0);

    // Resize triggers one redraw.
    canvas.setSize(200, 100);
    h.stepFrame(16);
    assert.equal(gl.draws.length, 3);
    assert.deepEqual(gl.uniformValues.get("u_resolution"), [300, 150]);
    assert.equal(h.rafQueue.size, 0);

    // Turning off reduced motion resumes animation loop.
    h.mq.setMatches(false);
    h.stepFrame(16);
    assert.equal(h.rafQueue.size, 1);
    h.stepFrame(16);
    assert.equal(gl.draws.length, 5);
  });
});

test("KHR_parallel_shader_compile polls once per frame before reading LINK_STATUS", async () => {
  await withDOM({ parallelFrames: 2 }, async (h, mount) => {
    const canvas = h.makeCanvas(100, 100);
    mount(canvas, "void main(){color=vec4(1.0);}", [], "p.weft", 1);
    h.setVisible(canvas, true);

    const gl = canvas._gl;
    h.stepFrame(16); // poll 1 -> false
    assert.equal(gl.completionReads, 1);
    assert.equal(gl.linkStatusReads, 0, "must not read LINK_STATUS while compiling");
    assert.equal(gl.draws.length, 0);

    h.stepFrame(16); // poll 2 -> false
    assert.equal(gl.completionReads, 2);
    assert.equal(gl.linkStatusReads, 0);

    h.stepFrame(16); // poll 3 -> true -> link + draw
    assert.equal(gl.completionReads, 3);
    assert.equal(gl.linkStatusReads, 1);
    assert.equal(gl.draws.length, 1);
    assert.equal(canvas.dataset.shader, "ready");
  });
});

test("context pool keeps at most 8 live contexts, evicts LRU off-screen, never evicts on-screen, and restores", async () => {
  await withDOM({}, async (h, mount) => {
    const canvases = [];
    for (let i = 0; i < 12; i++) {
      const c = h.makeCanvas(100, 100);
      mount(c, "void main(){color=vec4(1.0);}", [], "grid.weft", 1);
      canvases.push(c);
    }

    // Show 0..3, then hide 0..3 (so 0 is oldest off-screen).
    for (let i = 0; i < 4; i++) h.setVisible(canvases[i], true);
    h.stepFrame(16);
    for (let i = 0; i < 4; i++) h.setVisible(canvases[i], false);
    // Show 4..7 -> total 8 live (0..3 off-screen, 4..7 on-screen).
    for (let i = 4; i < 8; i++) h.setVisible(canvases[i], true);
    h.stepFrame(16);
    assert.equal(h.liveCount(), 8);

    // Show 8..11 while 4..7 stay on screen -> must evict off-screen 0..3 in LRU order, never 4..7.
    for (let i = 8; i < 12; i++) {
      h.setVisible(canvases[i], true);
      assert.ok(h.liveCount() <= 8, `live count exceeded 8: ${h.liveCount()}`);
    }
    for (let i = 0; i < 4; i++) assert.equal(canvases[i]._gl.isContextLost(), true, `canvas ${i} should be evicted`);
    for (let i = 4; i < 12; i++) assert.equal(canvases[i]._gl.isContextLost(), false, `on-screen canvas ${i} must stay live`);

    // Let webglcontextlost microtasks run.
    await Promise.resolve();

    // Hide 8..11 and bring canvas 0 back on screen -> restores canvas 0!
    for (let i = 8; i < 12; i++) h.setVisible(canvases[i], false);
    h.setVisible(canvases[0], true);
    await Promise.resolve(); // webglcontextrestored microtask
    assert.equal(canvases[0]._gl.isContextLost(), false, "evicted canvas must restore when visible again");
    assert.ok(h.liveCount() <= 8);
    h.stepFrame(16);
    assert.ok(canvases[0]._gl.draws.length >= 2, "restored canvas must draw again");
  });
});

test("webglcontextlost stops drawing and webglcontextrestored rebuilds and continues", async () => {
  await withDOM({}, async (h, mount) => {
    const canvas = h.makeCanvas(100, 100);
    mount(canvas, "void main(){color=vec4(1.0);}", [], "recover.weft", 1);
    h.setVisible(canvas, true);
    h.stepFrame(16);
    const gl = canvas._gl;
    assert.equal(gl.draws.length, 1);

    // Simulate external context loss.
    let prevented = false;
    const lostEv = new Event("webglcontextlost", { cancelable: true });
    const origPrevent = lostEv.preventDefault.bind(lostEv);
    lostEv.preventDefault = () => { prevented = true; origPrevent(); };
    canvas.dispatchEvent(lostEv);
    assert.equal(prevented, true, "webglcontextlost must call preventDefault");
    assert.equal(h.rafQueue.size, 0);

    // Restore context -> rebuilds and draws again.
    canvas.dispatchEvent(new Event("webglcontextrestored"));
    h.stepFrame(16);
    assert.equal(gl.draws.length, 2);
  });
});

test("pointer listeners attach passively only when u_pointer or u_motion is used, and clean up", async () => {
  await withDOM({ activeUniforms: ["u_resolution", "u_pointer", "u_motion"] }, async (h, mount) => {
    const canvas = h.makeCanvas(200, 100);
    const dispose = mount(canvas, "void main(){color=vec4(u_pointer,u_motion,1.0);}", [], "ptr.weft", 1);
    h.setVisible(canvas, true);
    h.stepFrame(16);

    const listeners = [...(h.winListeners.get("pointermove") || [])];
    assert.equal(listeners.length, 1);
    assert.deepEqual(listeners[0].opt, { passive: true });

    const gl = canvas._gl;
    assert.deepEqual(gl.uniformValues.get("u_pointer"), [0.5, 0.5]);
    assert.equal(gl.uniformValues.get("u_motion"), 0);

    // Move pointer to top-right (200, 0) -> (1.0, 1.0) in bottom-left coordinates.
    const ev = new Event("pointermove");
    ev.clientX = 200;
    ev.clientY = 0;
    globalThis.dispatchEvent(ev);
    h.stepFrame(50);
    const [px, py] = gl.uniformValues.get("u_pointer");
    assert.ok(px > 0.5 && py > 0.5, `pointer should move toward (1,1), got (${px},${py})`);
    assert.ok(gl.uniformValues.get("u_motion") > 0, "u_motion should rise on pointer movement");

    dispose();
    assert.equal(h.winListeners.get("pointermove")?.size || 0, 0, "cleanup must remove pointermove listener");
  });
});

test("compile error sets data-shader=failed and dispatches weftwood:island-error with mapped .weft lines", async () => {
  const errLog = "ERROR: 0:2: 'bogus' : undeclared identifier\nERROR: 0:4: 'nope' : undeclared identifier\n";
  await withDOM({ linkError: errLog }, async (h, mount) => {
    const canvas = h.makeCanvas(100, 100);
    const events = [];
    canvas.addEventListener("weftwood:island-error", (e) => events.push(e.detail));
    mount(canvas, "void main(){\n  color=vec4(bogus);\n\n  color=vec4(nope);\n}", [], "broken.weft", 7);
    h.setVisible(canvas, true);
    h.stepFrame(16);

    assert.equal(canvas.dataset.shader, "failed");
    assert.equal(events.length, 1);
    assert.ok(events[0] instanceof Error);
    assert.match(events[0].message, /broken\.weft:8:.*bogus/);
    assert.match(events[0].message, /broken\.weft:10:.*nope/);
  });
});

test("missing WebGL2 sets data-shader=failed without error event", async () => {
  await withDOM({ webgl: false }, async (h, mount) => {
    const canvas = h.makeCanvas(100, 100);
    const events = [];
    canvas.addEventListener("weftwood:island-error", (e) => events.push(e.detail));
    mount(canvas, "void main(){color=vec4(1.0);}", [], "fallback.weft", 1);
    h.setVisible(canvas, true);
    assert.equal(canvas.dataset.shader, "failed");
    assert.equal(events.length, 0);
  });
});
