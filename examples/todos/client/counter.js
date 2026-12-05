// Hand-written today; this is what the compiler will emit for:
//
//   component Counter(start int) {
//     count := signal(start)
//     <button on:click={count++}>+</button> <span>{count}</span>
//   }
import { signal, effect, island } from "@weftwood/runtime";

island("Counter", (root, state) => {
  const count = signal(state.start);
  const button = root.querySelector("button");
  const text = root.querySelector("output");
  button.addEventListener("click", () => count.update((c) => c + 1));
  effect(() => {
    text.textContent = String(count());
  });
});
