import { island, onCleanup } from "@weftwood/runtime";

island("Sort", (el) => {
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  const button = el.querySelector("button");
  button.addEventListener("click", () => {
    const pressed = button.getAttribute("aria-pressed") === "false";
    button.setAttribute("aria-pressed", pressed);
    el.dispatchEvent(new CustomEvent("task-sort", { detail: pressed, bubbles: true }));
  }, { signal: controller.signal });
});
