import { mountCombobox } from "../components/combobox.ts";

for (const widget of document.querySelectorAll<HTMLElement>("[data-ui-combobox]")) {
  mountCombobox(widget);
}
