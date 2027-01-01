// Progressively enhance a server-rendered input and datalist.
export function mountCombobox(widget: HTMLElement): () => void {
  const input = widget.querySelector<HTMLInputElement>("[data-ui-combobox-input]")!;
  const list = widget.querySelector<HTMLElement>('[role="listbox"]')!;
  const status = widget.querySelector<HTMLElement>("[data-ui-combobox-status]")!;
  const options = Array.from(list.querySelectorAll<HTMLElement>('[role="option"]'));
  const doc = input.ownerDocument;
  const datalist = input.getAttribute("list");
  const lifetime = new AbortController();
  const { signal } = lifetime;
  let matches = options;
  let active: HTMLElement | undefined;
  let composing = input.hasAttribute("data-ui-composing");
  let announcement: number;

  function announce(message: string) {
    window.clearTimeout(announcement);
    status.textContent = "";
    if (message) announcement = window.setTimeout(() => { status.textContent = message; }, 60);
  }

  function highlight(option?: HTMLElement) {
    active?.removeAttribute("data-highlighted");
    active = option;
    if (option) {
      option.setAttribute("data-highlighted", "");
      input.setAttribute("aria-activedescendant", option.id);
      option.scrollIntoView({ block: "nearest" });
    } else {
      input.removeAttribute("aria-activedescendant");
    }
    for (const item of options) {
      item.setAttribute("aria-selected", String(option ? item === option : item.dataset.value === input.value));
    }
  }

  function show(query: string) {
    const needle = query.trim().toLowerCase();
    matches = options.filter(option => {
      const matches = option.dataset.value!.toLowerCase().includes(needle);
      option.hidden = !matches;
      return matches;
    });
    highlight();
    list.hidden = matches.length === 0;
    input.setAttribute("aria-expanded", String(!list.hidden));
    const { none, one, many } = status.dataset;
    const words = matches.length === 0 ? none || "No suggestions." :
      matches.length === 1 ? one || "{n} suggestion available." : many || "{n} suggestions available.";
    announce(words.replace("{n}", String(matches.length)));
  }

  function close() {
    list.hidden = true;
    input.setAttribute("aria-expanded", "false");
    highlight();
    announce("");
  }

  function choose(option: HTMLElement) {
    input.value = option.dataset.value!;
    close();
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
    input.dispatchEvent(new Event("change", { bubbles: true }));
    announce((status.dataset.selected || "{value} selected.").replace("{value}", () => input.value));
  }

  input.addEventListener("compositionstart", () => {
    composing = true;
    close();
  }, { signal });
  input.addEventListener("compositionend", () => {
    composing = false;
    if (doc.activeElement === input) show(input.value);
  }, { signal });
  input.addEventListener("input", event => {
    if (!composing && !(event as InputEvent).isComposing) show(input.value);
  }, { signal });
  input.addEventListener("keydown", event => {
    if (composing || event.isComposing || event.keyCode === 229 ||
        event.ctrlKey || event.metaKey || event.shiftKey) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      const direction = event.key === "ArrowDown" ? 1 : -1;
      if (event.altKey) {
        if (direction > 0 && list.hidden) show("");
        else if (direction < 0 && !list.hidden) close();
        else return;
      } else {
        if (list.hidden) show("");
        const current = active ? matches.indexOf(active) : direction > 0 ? -1 : 0;
        if (matches.length) highlight(matches[(current + direction + matches.length) % matches.length]);
      }
      if (matches.length) event.preventDefault();
    } else if (!event.altKey && event.key === "Enter" && !list.hidden) {
      if (active) {
        event.preventDefault();
        choose(active);
      } else {
        close();
      }
    } else if (!event.altKey && event.key === "Escape" && !list.hidden) {
      event.preventDefault();
      close();
    } else if (active && ["Home", "End", "ArrowLeft", "ArrowRight"].includes(event.key)) {
      highlight();
    }
  }, { signal });

  function clickedOption(event: Event) {
    const option = (event.target as Element).closest<HTMLElement>('[role="option"]');
    return !list.hidden && option && !option.hidden ? option : undefined;
  }
  list.addEventListener("mousedown", event => {
    if (event.button === 0 && clickedOption(event)) event.preventDefault();
  }, { signal });
  list.addEventListener("click", event => {
    const option = clickedOption(event);
    if (option) choose(option);
  }, { signal });
  input.addEventListener("blur", close, { signal });
  input.addEventListener("change", close, { signal });
  doc.addEventListener("pointerdown", event => {
    if (!widget.contains(event.target as Node)) close();
  }, { signal });
  input.form?.addEventListener("reset", () => queueMicrotask(() => {
    if (!signal.aborted) close();
  }), { signal });

  input.removeAttribute("list");
  if (!composing && doc.activeElement === input && input.value !== input.defaultValue) show(input.value);
  else highlight();

  return () => {
    lifetime.abort();
    close();
    for (const option of options) option.hidden = false;
    if (datalist !== null) input.setAttribute("list", datalist);
  };
}
