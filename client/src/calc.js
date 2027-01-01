// Weftwood results of a form ("weft-calc"): <output weft:calc={...}> without a
// request. The generated code has a function for each output. It reads the values
// with the functions here, which follow the server: route/form.go, form_rows.go and
// the decoder that the compiler writes for a form.

export const list = (form, name) => form.get(name) || [];
export const bool = (form, name) => list(form, name).length === 1;
export const text = (form, name) => bool(form, name) ? form.get(name)[0] : "";

// The sign, the digits before and after the dot, and the exponent.
const parse = (s) => /^(-?)(?=\.?\d)(\d*)(?:\.(\d+))?(?:e([+-]?\d+))?$/i.exec(s);

export const float = (form, name) => {
  const s = text(form, name);
  return parse(s) && isFinite(s) ? +s : 0;
};

// An integer can have any spelling, such as 1e2 or 5.0. Beyond 2^53 the result is not
// exact, and beyond 64 bits it is 0.
export const int = (form, name, unsigned) => {
  const [, sign, whole, part = "", exp = 0] = parse(text(form, name)) || [];
  const all = (whole + part).replace(/^0+/, ""), digits = all.replace(/0+$/, "");
  const zeros = exp - part.length + all.length - digits.length;
  if (!whole && !part || !digits || zeros < 0 || digits.length + zeros > 20) return 0;
  const n = BigInt(sign + digits + "0".repeat(zeros));
  return BigInt[unsigned ? "asUintN" : "asIntN"](64, n) === n ? Number(n) : 0;
};

export const rows = (form, name, max, read) => {
  const found = [];
  for (const [key, values] of form) {
    const [, i, cell] = key.startsWith(name + ".") && /^(0|[1-9]\d*)\.(.*)$/.exec(key.slice(name.length + 1)) || [];
    if (i < max) (found[i] ||= new Map()).set(cell, values);
  }
  return found.flatMap(read); // leaves out the numbers without a row
};

// The values of a form, and those of its rows by the name of the row, such as lines.3.
const values = (form) => {
  const all = new Map(), rows = new Map();
  for (const [name, value] of new FormData(form)) if (value.replace) { // not a file
    const [, row, cell] = /^(.*)\.(.*)$/.exec(name) || [], found = [...list(all, name), value.replace(/\r\n?|\n/g, "\r\n")];
    all.set(name, found);
    rows.has(row) || rows.set(row, new Map());
    rows.get(row).set(cell, found);
  }
  return [all, rows];
};

let calcs;
const run = () => {
  const forms = new Map();
  for (const out of document.querySelectorAll("[data-weft-calc]")) {
    const { form } = out, { weftCalc, weftRow, weftArgs } = out.dataset, calc = calcs[weftCalc];
    if (!form || !calc) continue;
    let result = "";
    try {
      forms.has(form) || forms.set(form, values(form));
      const [all, rows] = forms.get(form), row = rows.get(weftRow);
      // A row that the form does not have has no result.
      if (row || weftRow == null) result = `${calc(all, row, JSON.parse(weftArgs || "[]"))}`.replace(/\0/g, "\uFFFD");
    } catch (e) {
      reportError(e); // and nothing is better than an old total
    }
    // Screen readers read an output after each change.
    if (out.textContent !== result) out.textContent = result;
  }
};
const later = () => setTimeout(run); // when the fields have their old values

/** Compute the outputs now and when their forms change. */
export function startCalc(all) {
  calcs = all;
  for (const type of ["input", "change", "weft:rows"]) document.addEventListener(type, run);
  document.addEventListener("reset", later);
  // The page came back, or a part of it is new.
  for (const type of ["pageshow", "weft:change"]) addEventListener(type, run);
  run();
}
