// URLs, form data, fetch, and events from the server.

const cached = new Map();
function parseURL(input, base) {
  const key = input + "\n" + (base ?? "");
  let out = cached.get(key);
  if (out === undefined) cached.set(key, (out = host.parseURL(String(input), base ?? "")));
  return out;
}

const encodeQuery = (s) => encodeURIComponent(s.toWellFormed()).replace(/[!'()~]/g, (c) => "%" + c.charCodeAt(0).toString(16).toUpperCase()).replace(/%20/g, "+");
const decodeQuery = (s) => { s = s.replace(/\+/g, " "); try { return decodeURIComponent(s); } catch { return host.unescape(s); } };

class URLSearchParams {
  constructor(init = "") {
    hide(this, "_list", []);
    hide(this, "_url", null);
    if (init == null) init = "";
    if (typeof init === "object" && typeof init[Symbol.iterator] === "function") {
      for (const pair of init) {
        const p = [...pair];
        if (p.length !== 2) throw new TypeError("Failed to construct 'URLSearchParams': Sequence initializer must only contain pair elements");
        this._list.push([String(p[0]), String(p[1])]);
      }
    } else if (typeof init === "object") for (const k of Object.keys(init)) this._list.push([k, String(init[k])]);
    else this._parse(String(init));
  }
  _parse(s) {
    this._list = s.replace(/^\?/, "").split("&").filter(Boolean).map((p) => {
      const i = p.indexOf("=");
      return i < 0 ? [decodeQuery(p), ""] : [decodeQuery(p.slice(0, i)), decodeQuery(p.slice(i + 1))];
    });
  }
  _save() { if (this._url) this._url._setSearch(this.toString()); }
  get size() { return this._list.length; }
  get(k) { return this._list.find((p) => p[0] === String(k))?.[1] ?? null; }
  getAll(k) { return this._list.filter((p) => p[0] === String(k)).map((p) => p[1]); }
  has(k, v) { return this._list.some((p) => p[0] === String(k) && (v === undefined || p[1] === String(v))); }
  append(k, v) { this._list.push([String(k), String(v)]); this._save(); }
  set(k, v) {
    k = String(k);
    const i = this._list.findIndex((p) => p[0] === k);
    if (i < 0) this._list.push([k, String(v)]);
    else { this._list = this._list.filter((p, j) => j <= i || p[0] !== k); this._list[i] = [k, String(v)]; }
    this._save();
  }
  delete(k, v) { this._list = this._list.filter((p) => p[0] !== String(k) || (v !== undefined && p[1] !== String(v))); this._save(); }
  sort() { this._list.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0)); this._save(); }
  forEach(fn, self) { for (const [k, v] of this._list) fn.call(self, v, k, this); }
  keys() { return this._list.map((p) => p[0])[Symbol.iterator](); }
  values() { return this._list.map((p) => p[1])[Symbol.iterator](); }
  entries() { return this._list.map((p) => [...p])[Symbol.iterator](); }
  [Symbol.iterator]() { return this.entries(); }
  toString() { return this._list.map(([k, v]) => `${encodeQuery(k)}=${encodeQuery(v)}`).join("&"); }
}

const PARTS = ["href", "protocol", "username", "password", "hostname", "port", "pathname", "search", "hash"];
class URL {
  constructor(input, base) {
    const p = parseURL(String(input), base === undefined ? undefined : String(base));
    if (!p) throw new TypeError("Invalid URL");
    hide(this, "_p", p);
  }
  static canParse(input, base) { return !!parseURL(String(input), base === undefined ? undefined : String(base)); }
  static parse(input, base) { return URL.canParse(input, base) ? new URL(input, base) : null; }
  static createObjectURL(blob) { const id = `blob:${location.origin}/${crypto.randomUUID()}`; blobs.set(id, blob); return id; }
  static revokeObjectURL(id) { blobs.delete(id); }
  get href() { return this._p[0]; }
  set href(v) { const p = parseURL(String(v)); if (!p) throw new TypeError("Invalid URL"); this._p = p; this._query?._parse(this.search); }
  get host() { return this.hostname + (this.port && ":" + this.port); }
  set host(v) { const [h, p] = String(v).split(":"); this.hostname = h; if (p) this.port = p; }
  get origin() { return /^(https?|wss?|ftp):$/.test(this.protocol) ? `${this.protocol}//${this.host}` : "null"; }
  get searchParams() {
    if (!this._query) { hide(this, "_query", new URLSearchParams(this.search)); this._query._url = this; }
    return this._query;
  }
  _setSearch(s) { this._set(7, s ? "?" + s : ""); }
  _set(i, v) {
    const p = [...this._p];
    p[i] = v;
    const auth = p[2] ? p[2] + (p[3] ? ":" + p[3] : "") + "@" : "";
    const slashes = /^(https?|wss?|ftp|file):$/.test(p[1]) || p[4] ? "//" : "";
    const next = parseURL(`${p[1]}${slashes}${auth}${p[4]}${p[5] ? ":" + p[5] : ""}${p[6]}${p[7]}${p[8]}`);
    if (next) this._p = next;
  }
  toString() { return this.href; }
  toJSON() { return this.href; }
}
PARTS.forEach((k, i) => {
  if (!i) return;
  Object.defineProperty(URL.prototype, k, {
    configurable: true,
    get() { return this._p[i]; },
    set(v) {
      v = String(v);
      if (k === "protocol") v = v.replace(/:?$/, ":");
      if (k === "search") v = v && "?" + v.replace(/^\?/, "").replace(/#/g, "%23");
      if (k === "hash") v = v && "#" + v.replace(/^#/, "");
      if (k === "pathname") v = v.replace(/^\/?/, "/").replace(/\?/g, "%3F").replace(/#/g, "%23");
      this._set(i, v);
      if (k === "search") this._query?._parse(this.search);
    },
  });
});

// ---------- bytes ----------

const encoder = { encode: (s = "") => new Uint8Array(host.encode(String(s))) };
class TextEncoder {
  get encoding() { return "utf-8"; }
  encode(s = "") { return encoder.encode(s); }
  encodeInto(s, into) { const b = encoder.encode(s).subarray(0, into.length); into.set(b); return { read: s.length, written: b.length }; }
}
const bytesOf = (v) => (v instanceof Uint8Array ? v : v instanceof ArrayBuffer ? new Uint8Array(v) : new Uint8Array(v.buffer, v.byteOffset, v.byteLength));
const decode = (v) => { const b = bytesOf(v); return host.decode(b.byteLength === b.buffer.byteLength ? b.buffer : b.slice().buffer); };
class TextDecoder {
  constructor(label = "utf-8", options = {}) { if (!/^utf-?8$/i.test(label)) throw missing(`TextDecoder for ${label}`); this.encoding = "utf-8"; this.fatal = !!options.fatal; this._rest = []; }
  decode(v, { stream } = {}) {
    let b = v ? bytesOf(v) : new Uint8Array(0);
    if (this._rest.length) { const all = new Uint8Array(this._rest.length + b.length); all.set(this._rest); all.set(b, this._rest.length); b = all; this._rest = []; }
    if (stream) {
      // Keep the start of a character that continues in the next chunk.
      let i = b.length - 1, back = 0;
      while (i >= 0 && back < 3 && (b[i] & 0xc0) === 0x80) { i--; back++; }
      const need = i < 0 ? 0 : b[i] >= 0xf0 ? 3 : b[i] >= 0xe0 ? 2 : b[i] >= 0xc0 ? 1 : 0;
      if (need > back) { this._rest = [...b.subarray(i)]; b = b.subarray(0, i); }
    }
    const s = decode(b);
    if (this.fatal && s.includes("\ufffd")) throw new TypeError("The encoded data was not valid.");
    return s;
  }
}

const blobs = new Map();
class Blob {
  constructor(parts = [], options = {}) {
    const list = [...parts].map((p) => (p instanceof Blob ? p._bytes : typeof p === "object" && p !== null && (p instanceof ArrayBuffer || ArrayBuffer.isView(p)) ? bytesOf(p) : encoder.encode(String(p))));
    const all = new Uint8Array(list.reduce((n, b) => n + b.length, 0));
    let at = 0;
    for (const b of list) { all.set(b, at); at += b.length; }
    hide(this, "_bytes", all);
    this.type = lower(options.type ?? "");
  }
  get size() { return this._bytes.length; }
  async arrayBuffer() { return this._bytes.slice().buffer; }
  async bytes() { return this._bytes.slice(); }
  async text() { return decode(this._bytes); }
  slice(a = 0, b = this.size, type = "") { return new Blob([this._bytes.slice(a, b)], { type }); }
  stream() { const s = new ReadableStream(); s._push(this._bytes); s._end(); return s; }
}
class File extends Blob {
  constructor(parts, name, options = {}) { super(parts, options); this.name = String(name); this.lastModified = options.lastModified ?? Date.now(); this.webkitRelativePath = ""; }
}
class FileList extends NodeList {
  constructor(files = []) { super(); if (typeof files === "object") this.push(...files); }
}
class FileReader extends EventTarget {
  constructor() { super(); this.readyState = 0; this.result = this.error = null; }
  _read(blob, make) {
    this.readyState = 1;
    setTimeout(() => {
      this.result = make(blob._bytes);
      this.readyState = 2;
      fire(this, "load");
      fire(this, "loadend");
    }, 0);
  }
  readAsText(b) { this._read(b, decode); }
  readAsArrayBuffer(b) { this._read(b, (x) => x.slice().buffer); }
  readAsDataURL(b) { this._read(b, (x) => `data:${b.type || "application/octet-stream"};base64,${host.base64(x.slice().buffer)}`); }
  abort() {}
}

class FormData {
  constructor(form, submitter) {
    hide(this, "_list", []);
    if (form === undefined) return;
    if (form?.localName !== "form") throw new TypeError("Failed to construct 'FormData': parameter 1 is not of type 'HTMLFormElement'.");
    for (const el of form.elements) {
      const { type } = el, name = el.getAttribute("name");
      if (!name || isDisabled(el) || el.closest("datalist") || el.localName === "output" || el.localName === "fieldset") continue;
      if (/^(submit|button|reset|image)$/.test(type) && el !== submitter) continue;
      if (/^(checkbox|radio)$/.test(type) && !el.checked) continue;
      if (el.localName === "select") { for (const o of el.selectedOptions) if (!isDisabled(o)) this._list.push([name, o.value]); }
      else if (type === "file") { const files = el.files; if (files.length) for (const f of files) this._list.push([name, f]); else this._list.push([name, new File([], "", { type: "application/octet-stream" })]); }
      else this._list.push([name, el.value]);
    }
    if (submitter?.type === "image") { const n = submitter.getAttribute("name"); this._list.push([n ? n + ".x" : "x", "0"], [n ? n + ".y" : "y", "0"]); }
    fire(form, "formdata", { bubbles: true, formData: this }, FormDataEvent);
  }
  _value(v, name) { return v instanceof Blob ? (v instanceof File && name === undefined ? v : new File([v], name ?? "blob", { type: v.type })) : String(v); }
  append(k, v, name) { this._list.push([String(k), this._value(v, name)]); }
  set(k, v, name) {
    k = String(k);
    const i = this._list.findIndex((p) => p[0] === k);
    if (i < 0) this.append(k, v, name);
    else { this._list = this._list.filter((p, j) => j <= i || p[0] !== k); this._list[i] = [k, this._value(v, name)]; }
  }
  get(k) { return this._list.find((p) => p[0] === String(k))?.[1] ?? null; }
  getAll(k) { return this._list.filter((p) => p[0] === String(k)).map((p) => p[1]); }
  has(k) { return this._list.some((p) => p[0] === String(k)); }
  delete(k) { this._list = this._list.filter((p) => p[0] !== String(k)); }
  forEach(fn, self) { for (const [k, v] of this._list) fn.call(self, v, k, this); }
  keys() { return this._list.map((p) => p[0])[Symbol.iterator](); }
  values() { return this._list.map((p) => p[1])[Symbol.iterator](); }
  entries() { return this._list.map((p) => [...p])[Symbol.iterator](); }
  [Symbol.iterator]() { return this.entries(); }
}

const crlf = (s) => s.replace(/\r\n|\r|\n/g, "\r\n");
function encodeForm(data, type) {
  if (type === "multipart/form-data") return encodeMultipart(data);
  const pairs = [...data].map(([k, v]) => [crlf(k), crlf(typeof v === "string" ? v : v.name)]);
  if (type === "text/plain") return [encoder.encode(pairs.map(([k, v]) => `${k}=${v}\r\n`).join("")).buffer, type];
  return [encoder.encode(new URLSearchParams(pairs).toString()).buffer, "application/x-www-form-urlencoded"];
}
function encodeMultipart(data) {
  const boundary = "----webtest" + crypto.randomUUID().replace(/-/g, ""), parts = [];
  const quote = (s) => s.replace(/\r\n|\r|\n/g, "%0D%0A").replace(/"/g, "%22");
  for (const [k, v] of data) {
    parts.push(`--${boundary}\r\nContent-Disposition: form-data; name="${quote(crlf(k))}"`);
    if (typeof v === "string") parts.push(`\r\n\r\n${crlf(v)}\r\n`);
    else parts.push(`; filename="${quote(v.name)}"\r\nContent-Type: ${v.type || "application/octet-stream"}\r\n\r\n`, v, "\r\n");
  }
  parts.push(`--${boundary}--\r\n`);
  return [new Blob(parts)._bytes.buffer, `multipart/form-data; boundary=${boundary}`];
}

// ---------- aborting ----------

class AbortSignal extends EventTarget {
  constructor(key) { super(); if (key !== AbortSignal) throw new TypeError("Illegal constructor"); this.aborted = false; this.reason = undefined; }
  throwIfAborted() { if (this.aborted) throw this.reason; }
  _abort(reason) {
    if (this.aborted) return;
    this.aborted = true;
    this.reason = reason === undefined ? new DOMException("signal is aborted without reason", "AbortError") : reason;
    fire(this, "abort");
  }
  static abort(reason) { const s = new AbortSignal(AbortSignal); s._abort(reason); return s; }
  static timeout(ms) { const s = new AbortSignal(AbortSignal); setTimeout(() => s._abort(new DOMException("signal timed out", "TimeoutError")), ms); return s; }
  static any(list) {
    const s = new AbortSignal(AbortSignal);
    for (const x of list) { if (x.aborted) { s._abort(x.reason); break; } x.addEventListener("abort", () => s._abort(x.reason), { once: true }); }
    return s;
  }
}
class AbortController {
  constructor() { this.signal = new AbortSignal(AbortSignal); }
  abort(reason) { this.signal._abort(reason); }
}

// ---------- streams and fetch ----------

class ReadableStream {
  constructor(source) {
    hide(this, "_chunks", []);
    hide(this, "_waiting", []);
    this.locked = false;
    if (source) {
      const controller = { enqueue: (c) => this._push(c), close: () => this._end(), error: (e) => this._end(e), desiredSize: 1 };
      hide(this, "_source", source);
      hide(this, "_controller", controller);
      Promise.resolve(source.start?.(controller)).catch((e) => this._end(e));
    }
  }
  _push(value) { if (this._done) return; const w = this._waiting.shift(); if (w) w.resolve({ value, done: false }); else this._chunks.push(value); }
  _end(error) {
    if (this._done) return;
    this._done = true;
    this._error = error;
    for (const w of this._waiting.splice(0)) if (error) w.reject(error); else w.resolve({ value: undefined, done: true });
  }
  async _next() {
    if (!this._chunks.length && !this._done && this._source?.pull) await this._source.pull(this._controller);
    if (this._chunks.length) return { value: this._chunks.shift(), done: false };
    if (this._done) { if (this._error) throw this._error; return { value: undefined, done: true }; }
    const w = Promise.withResolvers();
    this._waiting.push(w);
    return w.promise;
  }
  getReader() {
    if (this.locked) throw new TypeError("ReadableStream is locked");
    this.locked = true;
    return { read: () => this._next(), cancel: (r) => this._cancel(r), releaseLock: () => { this.locked = false; }, closed: new Promise(() => {}) };
  }
  async _cancel(reason) { this._chunks.length = 0; this._end(); this._source?.cancel?.(reason); this._oncancel?.(); }
  cancel(reason) { return this._cancel(reason); }
  pipeThrough(transform) {
    const out = new ReadableStream(), reader = this.getReader();
    out._oncancel = () => reader.cancel();
    (async () => {
      try {
        for (;;) {
          const { value, done } = await reader.read();
          const v = transform._transform(value, done);
          if (v !== undefined && v !== "") out._push(v);
          if (done) return out._end();
        }
      } catch (e) { out._end(e); }
    })();
    return out;
  }
  [Symbol.asyncIterator]() { const r = this.getReader(); return { next: () => r.read(), return: async () => { await r.cancel(); return { value: undefined, done: true }; } }; }
}
class TextDecoderStream { constructor() { this._d = new TextDecoder(); } _transform(value, done) { return done ? this._d.decode() : this._d.decode(value, { stream: true }); } }

class Headers {
  constructor(init) {
    hide(this, "_map", new Map());
    if (init) for (const [k, v] of typeof init[Symbol.iterator] === "function" ? init : Object.entries(init)) this.append(k, v);
  }
  append(k, v) { k = lower(k); v = String(v).trim(); this._map.set(k, this._map.has(k) ? `${this._map.get(k)}, ${v}` : v); }
  set(k, v) { this._map.set(lower(k), String(v).trim()); }
  get(k) { return this._map.get(lower(k)) ?? null; }
  has(k) { return this._map.has(lower(k)); }
  delete(k) { this._map.delete(lower(k)); }
  forEach(fn, self) { for (const [k, v] of this) fn.call(self, v, k, this); }
  keys() { return [...this].map((p) => p[0])[Symbol.iterator](); }
  values() { return [...this].map((p) => p[1])[Symbol.iterator](); }
  entries() { return this[Symbol.iterator](); }
  [Symbol.iterator]() { return [...this._map].sort((a, b) => (a[0] < b[0] ? -1 : 1))[Symbol.iterator](); }
}

// encodeBody returns [bytes or null, content type or ""].
function encodeBody(body) {
  if (body == null) return [null, ""];
  if (body instanceof FormData) return encodeMultipart(body);
  if (body instanceof URLSearchParams) return [encoder.encode(body.toString()).buffer, "application/x-www-form-urlencoded;charset=UTF-8"];
  if (body instanceof Blob) return [body._bytes.slice().buffer, body.type];
  if (body instanceof ArrayBuffer || ArrayBuffer.isView(body)) return [bytesOf(body).slice().buffer, ""];
  if (body instanceof ReadableStream) throw missing("streaming request bodies");
  return [encoder.encode(String(body)).buffer, "text/plain;charset=UTF-8"];
}

class Body {
  _init(stream) { hide(this, "_stream", stream); this.bodyUsed = false; }
  get body() { return this._stream; }
  async bytes() {
    if (this.bodyUsed || this._stream?.locked) throw new TypeError("Failed to execute 'text' on 'Response': body stream already read");
    this.bodyUsed = true;
    const chunks = [];
    if (this._stream) { const r = this._stream.getReader(); for (let x; !(x = await r.read()).done; ) chunks.push(typeof x.value === "string" ? encoder.encode(x.value) : x.value); }
    return new Blob(chunks)._bytes;
  }
  async arrayBuffer() { return (await this.bytes()).slice().buffer; }
  async text() { return decode(await this.bytes()).replace(/^\ufeff/, ""); }
  async json() { return JSON.parse(await this.text()); }
  async blob() { return new Blob([await this.bytes()], { type: this.headers.get("content-type") ?? "" }); }
  async formData() {
    const type = this.headers.get("content-type") ?? "";
    if (!type.startsWith("application/x-www-form-urlencoded")) throw missing(`Response.formData for ${type}`);
    const out = new FormData();
    for (const [k, v] of new URLSearchParams(await this.text())) out.append(k, v);
    return out;
  }
}
const streamOf = (bytes) => { const s = new ReadableStream(); if (bytes?.byteLength) s._push(new Uint8Array(bytes)); s._end(); return s; };

class Request extends Body {
  constructor(input, init = {}) {
    super();
    const from = input instanceof Request ? input : null;
    this.url = from ? from.url : new URL(String(input), document.baseURI).href;
    this.method = String(init.method ?? from?.method ?? "GET");
    if (/^(get|post|put|delete|head|options)$/i.test(this.method)) this.method = this.method.toUpperCase();
    this.headers = new Headers(init.headers ?? from?.headers);
    this.redirect = init.redirect ?? from?.redirect ?? "follow";
    this.credentials = init.credentials ?? from?.credentials ?? "same-origin";
    this.mode = init.mode ?? from?.mode ?? "cors";
    this.cache = init.cache ?? from?.cache ?? "default";
    this.keepalive = !!(init.keepalive ?? from?.keepalive);
    this.signal = init.signal ?? from?.signal ?? new AbortSignal(AbortSignal);
    const [bytes, type] = init.body != null ? encodeBody(init.body) : [from?._bytes ?? null, ""];
    if (bytes && /^(GET|HEAD)$/.test(this.method)) throw new TypeError("Failed to execute 'fetch' on 'Window': Request with GET/HEAD method cannot have body.");
    if (type && !this.headers.has("content-type")) this.headers.set("content-type", type);
    hide(this, "_bytes", bytes);
    this._init(bytes ? streamOf(bytes) : null);
  }
  clone() { return new Request(this); }
}
class Response extends Body {
  constructor(body = null, init = {}) {
    super();
    this.status = init.status ?? 200;
    this.statusText = init.statusText ?? "";
    this.headers = new Headers(init.headers);
    this.url = "";
    this.redirected = false;
    this.type = "default";
    if (body instanceof ReadableStream) this._init(body);
    else {
      const [bytes, type] = encodeBody(body);
      if (type && !this.headers.has("content-type")) this.headers.set("content-type", type);
      this._init(body == null ? null : streamOf(bytes));
    }
  }
  get ok() { return this.status >= 200 && this.status < 300; }
  static json(v, init) { const r = new Response(JSON.stringify(v), init); r.headers.set("content-type", "application/json"); return r; }
  static error() { const r = new Response(); r.type = "error"; r.status = 0; return r; }
  clone() {
    if (this.bodyUsed || this._stream?.locked) throw new TypeError("Failed to execute 'clone' on 'Response': Response body is already used");
    const copy = new Response(null, { status: this.status, statusText: this.statusText, headers: this.headers });
    Object.assign(copy, { url: this.url, redirected: this.redirected, type: this.type });
    if (this._stream) {
      const a = new ReadableStream(), b = new ReadableStream(), r = this._stream.getReader();
      (async () => { try { for (let x; !(x = await r.read()).done; ) { a._push(x.value); b._push(x.value); } a._end(); b._end(); } catch (e) { a._end(e); b._end(e); } })();
      hide(this, "_stream", a);
      hide(copy, "_stream", b);
    }
    return copy;
  }
}

function send(req, stream, onHead, onEnd) {
  const body = new ReadableStream();
  const cancel = host.fetch(
    { url: req.url, method: req.method, headers: [...req.headers], body: req._bytes ?? undefined, redirect: req.redirect, credentials: req.credentials !== "omit", stream },
    (head) => onHead(head, body),
    (chunk) => body._push(new Uint8Array(chunk)),
    (error) => { body._end(error ? new TypeError(error) : undefined); onEnd?.(error); },
  );
  body._oncancel = cancel;
  return { body, cancel };
}

function fetch(input, init) {
  return new Promise((resolve, reject) => {
    const req = new Request(input, init), { signal } = req;
    signal.throwIfAborted();
    if (/^(blob|data):/.test(req.url)) {
      const blob = blobs.get(req.url);
      if (!blob) throw missing(`fetch for ${req.url.slice(0, 20)}`);
      resolve(new Response(blob));
      return;
    }
    let settled = false;
    const { body, cancel } = send(req, false, (head, stream) => {
      settled = true;
      if (req.redirect === "error" && head.redirected) return reject(new TypeError("Failed to fetch"));
      const res = new Response(null, { status: head.status, statusText: head.statusText, headers: head.headers });
      Object.assign(res, { url: head.url, redirected: head.redirected, type: head.type });
      if (![204, 205, 304].includes(head.status) && req.method !== "HEAD") hide(res, "_stream", stream);
      resolve(res);
    }, (error) => { if (!settled) reject(new TypeError(error || "Failed to fetch")); });
    signal.addEventListener("abort", () => { cancel(); body._end(signal.reason); reject(signal.reason); }, { once: true });
  });
}

class EventSource extends EventTarget {
  constructor(url) {
    super();
    this.url = new URL(url, document.baseURI).href;
    this.withCredentials = false;
    this.readyState = 0;
    hide(this, "_wait", 3000);
    hide(this, "_last", "");
    this._open();
  }
  _open() {
    const req = new Request(this.url, { headers: { accept: "text/event-stream", "cache-control": "no-cache", ...(this._last ? { "last-event-id": this._last } : {}) } });
    const { cancel } = send(req, true, (head, stream) => {
      const type = new Headers(head.headers).get("content-type") ?? "";
      if (head.status !== 200 || !type.startsWith("text/event-stream")) { this.close(); fire(this, "error"); return; }
      this.readyState = 1;
      fire(this, "open");
      this._read(stream);
    }, () => {
      if (this.readyState === 2) return;
      this.readyState = 0;
      setTimeout(() => {
        fire(this, "error");
        setTimeout(() => { if (this.readyState !== 2) this._open(); }, this._wait);
      }, 0);
    });
    hide(this, "_cancel", cancel);
  }
  async _read(stream) {
    const decoder = new TextDecoder(), reader = stream.getReader();
    let text = "", data = [], type = "";
    for (;;) {
      const x = await reader.read().catch(() => ({ done: true }));
      if (x.done || this.readyState === 2) return;
      text += decoder.decode(x.value, { stream: true });
      for (let m; (m = /\r\n|\n|\r(?!$)/.exec(text)); ) {
        const line = text.slice(0, m.index);
        text = text.slice(m.index + m[0].length);
        if (!line) {
          if (data.length) fire(this, type || "message", { data: data.join("\n"), origin: new URL(this.url).origin, lastEventId: this._last }, MessageEvent);
          data = [];
          type = "";
          continue;
        }
        const i = line.indexOf(":"), k = i < 0 ? line : line.slice(0, i), v = i < 0 ? "" : line.slice(i + 1).replace(/^ /, "");
        if (k === "data") data.push(v);
        else if (k === "event") type = v;
        else if (k === "id") this._last = v;
        else if (k === "retry" && /^\d+$/.test(v)) this._wait = Number(v);
      }
    }
  }
  close() { this.readyState = 2; this._cancel?.(); }
}
Object.assign(EventSource, { CONNECTING: 0, OPEN: 1, CLOSED: 2 });
Object.assign(EventSource.prototype, { CONNECTING: 0, OPEN: 1, CLOSED: 2 });
