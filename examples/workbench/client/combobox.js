import { island, onCleanup } from "@weftwood/runtime";
import { mountCombobox } from "../components/combobox.ts";

island("Assignee", widget => {
  onCleanup(mountCombobox(widget.querySelector("[data-ui-combobox]")));
});
