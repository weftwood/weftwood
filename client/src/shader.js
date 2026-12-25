// WebGL2 fragment shader runtime for Weftwood islands.
import { effect, onCleanup } from "./index.js";

const HEAD = "#version 300 es\n";
const VERT = HEAD + "void main(){gl_Position=vec4((gl_VertexID&1)*4-1,(gl_VertexID&2)*2-1,0,1);}";
const U = ["u_resolution", "u_pointer", "u_ratio", "u_time", "u_motion"];
const PRELUDE = `${HEAD}precision highp float;\nuniform vec2 ${U[0]},${U[1]};\nuniform float ${U.slice(2)};\nout vec4 color;\n#line 1\n`;
const { min, exp, round } = Math;

const live = new Set();
let seq = 0;

function trim(limit) {
  while (live.size > limit) {
    let oldest;
    for (const i of live) if (!i.v && i.l && (!oldest || i.t < oldest.t)) oldest = i;
    if (!oldest) break;
    oldest.e();
  }
}

export function shader(canvas, source, uniforms = [], file = "", baseLine = 1) {
  let gl, prog, fs, k, locs, vals;
  let frame = 0, last = 0, time = 0, state = 0; // 0 ok, 1 evicting, 2 evicted, 3 lost/restoring
  let px = 0.5, py = 0.5, tx = 0.5, ty = 0.5, mot = 0, tmot = 0;
  let compiling, dead, ptrOn, ready;

  const mq = globalThis.matchMedia?.("(prefers-reduced-motion: reduce)");
  let reduced = !!mq?.matches;
  const inst = { v: false, t: 0, l: null, e: () => ((state = 1), clear(1)) };
  const raf = requestAnimationFrame;
  const lost = () => gl.isContextLost();
  const ext = (n) => gl.getExtension(n);
  const active = () => !dead && inst.v && !document.hidden && canvas.clientWidth && canvas.clientHeight;
  const on = (t, e, f, o) => t?.addEventListener(e, f, o);
  const off = (t, e, f) => t?.removeEventListener(e, f);
  const listen = (t, e, f) => (on(t, e, f), onCleanup(() => off(t, e, f)));

  const stop = () => {
    if (frame) cancelAnimationFrame(frame);
    frame = last = 0;
  };

  const setPtr = (v) => {
    if (v !== !!ptrOn) (ptrOn = v) ? on(globalThis, "pointermove", onPointer, { passive: true }) : off(globalThis, "pointermove", onPointer);
  };

  const onPointer = (e) => {
    if (!inst.v || reduced) return;
    const r = canvas.getBoundingClientRect();
    const x = (e.clientX - r.left) / r.width;
    const y = 1 - (e.clientY - r.top) / r.height;
    if (x >= 0 && x <= 1 && y >= 0 && y <= 1) {
      tx = x;
      ty = y;
      tmot = min(1, tmot + 0.15);
    }
  };

  const clear = (mode) => {
    stop();
    setPtr(false);
    live.delete(inst);
    if (mode && gl && !lost()) {
      if (mode > 1 && prog) gl.deleteProgram(prog);
      inst.l?.loseContext();
    }
    prog = fs = locs = k = compiling = null;
    if (mode > 1) gl = inst.l = null;
  };

  const fail = (msg) => {
    dead = 1;
    clear(2);
    canvas.dataset.shader = "failed";
    if (msg) {
      const s = msg.trim();
      const out = s.replace(/\d+:(\d+):/g, (_, n) => `${file}:${baseLine + +n - 1}:`);
      canvas.dispatchEvent(new CustomEvent("weftwood:island-error", {
        detail: new Error(out === s ? `${file}:${baseLine}: ${s}` : out),
        bubbles: true,
      }));
    }
  };

  const init = () => {
    inst.l = ext("WEBGL_lose_context");
    live.add(inst);
    k = ext("KHR_parallel_shader_compile");
    prog = gl.createProgram();
    for (const [t, src] of [[0x8b30, PRELUDE + source], [0x8b31, VERT]]) {
      const s = gl.createShader(t);
      if (!prog || !s) return lost() || fail();
      if (!fs) fs = s;
      gl.shaderSource(s, src);
      gl.compileShader(s);
      gl.attachShader(prog, s);
      gl.deleteShader(s);
    }
    gl.linkProgram(prog);
    compiling = 1;
  };

  const tick = (now) => {
    frame = 0;
    if (!active() || state || !gl) return;
    if (compiling) {
      const gp = (p) => gl.getProgramParameter(prog, p);
      if (k && !gp(0x91b1)) return (frame = raf(tick));
      compiling = 0;
      if (!gp(0x8b82)) {
        if (!lost()) fail(gl.getShaderInfoLog(fs) || gl.getProgramInfoLog(prog) || "error");
        return;
      }
      fs = null;
      gl.useProgram(prog);
      locs = [...U, ...uniforms.map((u) => u[0])].map((n) => gl.getUniformLocation(prog, n));
      setPtr(!!(locs[1] || locs[4]));
    }

    const ratio = min(devicePixelRatio || 1, 1.5);
    const w = round(canvas.clientWidth * ratio) || 1;
    const h = round(canvas.clientHeight * ratio) || 1;
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    gl.viewport(0, 0, w, h);

    if (!reduced) {
      const dt = last && now > last ? min(0.05, (now - last) / 1e3) : 0;
      last = now;
      time += dt;
      const e = 1 - exp(-dt * 6);
      px += (tx - px) * e;
      py += (ty - py) * e;
      mot += (tmot - mot) * e;
      tmot *= exp(-dt * 1.5);
    }

    gl.uniform2f(locs[0], w, h);
    gl.uniform2f(locs[1], px, py);
    gl.uniform1f(locs[2], ratio);
    gl.uniform1f(locs[3], reduced ? 10 : time);
    gl.uniform1f(locs[4], reduced ? 0 : mot);
    uniforms.forEach((u, i) => (u[1] ? gl.uniform1i(locs[5 + i], vals[i]) : gl.uniform1f(locs[5 + i], vals[i])));
    gl.drawArrays(4, 0, 3);
    ready || (ready = canvas.dataset.shader = "ready");
    if (!reduced) frame = raf(tick);
  };

  const ensure = () => {
    if (!active()) return;
    inst.t = ++seq;
    if (state) {
      if (state === 2) {
        trim(7);
        state = 3;
        inst.l?.restoreContext();
      }
      return;
    }
    if (!gl) {
      trim(7);
      gl = canvas.getContext("webgl2", { premultipliedAlpha: true, antialias: false, powerPreference: "low-power" });
      if (!gl) return fail();
      init();
    }
    if (!frame) frame = raf(tick);
  };

  const sync = () => (active() ? ensure() : stop());

  listen(canvas, "webglcontextlost", (e) => {
    if (dead) return;
    e.preventDefault();
    clear(0);
    if (state === 1) {
      state = 2;
      if (inst.v) setTimeout(ensure);
    } else state = 3;
  });

  listen(canvas, "webglcontextrestored", () => {
    if (dead) return;
    state = 0;
    init();
    trim(8);
    ensure();
  });

  listen(mq, "change", () => ((reduced = !!mq.matches), stop(), ensure()));
  listen(document, "visibilitychange", sync);

  const obs = [
    new IntersectionObserver((entries) => {
      const v = !!entries.pop().isIntersecting;
      if (v === inst.v) return;
      inst.v = v;
      if (v) ensure();
      else {
        inst.t = ++seq;
        stop();
        trim(8);
      }
    }),
    new ResizeObserver(sync),
  ];
  obs.forEach((o) => o.observe(canvas));

  effect(() => {
    vals = uniforms.map((u) => +u[2]());
    if (reduced) ensure();
  });

  onCleanup(() => {
    dead = 1;
    obs.forEach((o) => o.disconnect());
    clear(2);
  });
}
