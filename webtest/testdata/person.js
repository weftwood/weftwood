window.seen = [];
const name = (t) => (t === window ? "window" : t === document ? "document" : t.id || t.localName);
for (const type of "pointerdown mousedown pointerup mouseup click dblclick focus blur focusin focusout keydown keypress keyup beforeinput input change submit invalid toggle cancel close hashchange".split(" ")) {
  addEventListener(type, (e) => {
    if (e.target === window && /focus|blur/.test(type)) return;
    let s = `${type} ${name(e.target)}`;
    if (/^key/.test(type)) s += ` ${e.key} ${e.code} ${e.keyCode}`;
    if (/input$/.test(type) && e.inputType !== undefined) s += ` ${e.inputType} ${e.data}`;
    if (/^(click|mousedown|mouseup)$/.test(type)) s += ` ${e.detail} ${e.button} ${e.buttons}`;
    if (type === "click") s += e instanceof PointerEvent ? "" : " not a pointer event";
    seen.push(s);
  }, true);
}
const $ = (id) => document.getElementById(id);
$("nofocus").addEventListener("mousedown", (e) => e.preventDefault());
$("form").addEventListener("submit", (e) => { e.preventDefault(); seen.push("submitter " + e.submitter?.id); });
$("open").addEventListener("click", () => $("dialog").showModal());
