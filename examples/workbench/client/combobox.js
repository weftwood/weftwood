import * as combobox from "@zag-js/combobox";
import { VanillaMachine, normalizeProps, spreadProps } from "@zag-js/vanilla";
import { island, onCleanup } from "@weftwood/runtime";

function announcements(el) {
  let timer;
  const cancel = () => clearTimeout(timer);
  return {
    cancel,
    announce(message, delay = 100) {
      cancel();
      el.textContent = "";
      timer = setTimeout(() => (el.textContent = message), delay);
    },
  };
}

// The in-flow popup and SSR live regions use app.css. These two effects and
// the dismiss events are adapter seams of the pinned Zag version.
const machine = {
  ...combobox.machine,
  implementations: {
    ...combobox.machine.implementations,
    effects: {
      ...combobox.machine.implementations.effects,
      trackPlacement() {},
      trackLiveRegion({ refs, scope }) {
        const widget = scope.getById(scope.id);
        const selection = widget.querySelector('[data-announcement="selection"]');
        const results = widget.querySelector('[data-announcement="results"]');
        const liveRegion = announcements(selection);
        const resultsRegion = announcements(results);
        refs.set("liveRegion", liveRegion);
        refs.set("resultsRegion", resultsRegion);
        return () => {
          liveRegion.cancel();
          resultsRegion.cancel();
          selection.textContent = results.textContent = "";
          refs.set("liveRegion", null);
          refs.set("resultsRegion", null);
        };
      },
    },
  },
};

island("Assignee", (widget) => {
  const controller = new AbortController();
  const lifetime = controller.signal;
  onCleanup(() => controller.abort());
  const part = (name) => widget.querySelector(`[data-part="${name}"]`);
  const input = part("input");
  const focused = input.ownerDocument.activeElement === input;
  const draft = input.value;
  const edited = draft !== input.defaultValue;
  const options = [...widget.querySelectorAll('[role="option"]')];
  const names = options.map((option) => option.dataset.value);
  let collection = combobox.collection({ items: names });
  const datalist = input.getAttribute("list");
  const id = widget.id;
  let invalid = input.hasAttribute("aria-invalid");
  const machineInstance = new VanillaMachine(machine, () => ({
    id,
    ids: { root: id, label: part("label").id, control: part("control").id, input: input.id,
      content: part("content").id, item: (name) => `${id}:option:${name}` },
    name: input.name,
    collection,
    defaultInputValue: draft,
    defaultValue: names.includes(draft) ? [draft] : [],
    invalid,
    allowCustomValue: true, // Keep invalid typed values for server validation.
    disableLayer: true,
    onInputValueChange: ({ inputValue }) => filter(inputValue),
    onOpenChange: ({ open }) => {
      if (!open) filter("");
    },
  }));
  const connect = () => combobox.connect(machineInstance.service, normalizeProps);
  const cleanups = new Map();
  function filter(query) {
    const needle = query.trim().toLowerCase();
    const matches = names.filter((name) => name.toLowerCase().includes(needle));
    collection = collection.setItems(matches);
    for (const option of options) option.hidden = !matches.includes(option.dataset.value);
  }
  function patch() {
    const api = connect();
    // Zag only produces item props for members of the current collection.
    const props = [
      [widget, api.getRootProps()],
      [part("label"), api.getLabelProps()],
      [part("control"), api.getControlProps()],
      [input, api.getInputProps()],
      [part("content"), api.getContentProps()],
      ...options.filter((option) => !option.hidden).map((option) =>
        [option, api.getItemProps({ item: option.dataset.value })]),
    ];
    for (const [el, attrs] of props) cleanups.set(el, spreadProps(el, attrs));
  }

  input.addEventListener("assignee-invalid", () => {
    const next = input.hasAttribute("aria-invalid");
    if (invalid !== next) {
      invalid = next;
      machineInstance.updateProps({ invalid });
    }
  }, { signal: lifetime });
  input.addEventListener("assignee-reset", () => connect().setValue([]), { signal: lifetime });
  input.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || !connect().open || event.isComposing) return;
    event.preventDefault();
    machineInstance.service.send({ type: "LAYER.ESCAPE", src: "escape-key" });
  }, { signal: lifetime });
  function dismiss(event) {
    if (!widget.contains(event.target) && connect().open) {
      machineInstance.service.send({ type: "LAYER.INTERACT_OUTSIDE", src: "interact-outside" });
    }
  }
  for (const event of ["pointerdown", "focusin"]) {
    document.addEventListener(event, dismiss, { signal: lifetime });
  }

  const unsubscribe = machineInstance.subscribe(patch);
  onCleanup(() => {
    unsubscribe();
    machineInstance.stop();
    for (const cleanup of cleanups.values()) cleanup();
    input.setAttribute("list", datalist);
  });

  machineInstance.start();
  patch();
  input.removeAttribute("list");
  // Native focus and edits have already happened. Adopt them in the machine
  // without blurring, refocusing, or replaying browser editing events.
  if (focused) {
    machineInstance.service.send({ type: "INPUT.FOCUS" });
    if (edited) {
      filter(draft);
      machineInstance.service.send({ type: "INPUT.CHANGE", value: draft });
    }
  }
});
