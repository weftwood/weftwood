import "../board_weft.client.ts";
import { start } from "@weftwood/runtime";

// The deferred entry can arrive after composition starts. Record its state
// while the native datalist still owns the input.
for (const event of ["compositionstart", "compositionend"]) {
  document.addEventListener(event, ({ target }) => {
    if (target.matches?.("[data-ui-combobox-input]")) {
      target.toggleAttribute("data-ui-composing", event === "compositionstart");
    }
  }, true);
}

start();
