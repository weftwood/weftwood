import { mountCombobox } from "../components/combobox.ts";

let cleanups: (() => void)[] = [];
function mount() {
  for (const cleanup of cleanups) cleanup();
  cleanups = [...document.querySelectorAll<HTMLElement>("[data-ui-combobox]")].map(mountCombobox);
}
mount();
addEventListener("weft:change", mount); // after enhanced navigation
