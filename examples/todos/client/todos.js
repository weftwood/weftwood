// Hand-written today; the compiler will derive the row template from the same
// source as the Go row markup so server and browser rows can never drift.
import { signal, effect, island, list, tpl } from "@weftwood/runtime";

const rowTemplate = tpl('<li><label><input type="checkbox"> <span></span></label><button type="button" aria-label="Delete">×</button></li>');

island("Todos", (root, state) => {
  const todos = signal(state.items);
  const form = root.querySelector("form");
  const input = form.querySelector("input");
  const ul = root.querySelector("ul");
  const remaining = root.querySelector("[data-remaining]");
  let nextID = Math.max(0, ...state.items.map((t) => t.id)) + 1;

  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const title = input.value.trim();
    if (!title) return;
    todos.update((ts) => [...ts, { id: nextID++, title, done: false }]);
    input.value = "";
  });

  effect(() => {
    remaining.textContent = String(todos().filter((t) => !t.done).length);
  });

  list(ul, todos, (t) => t.id, (item, existing) => {
    const li = existing || rowTemplate();
    const box = li.querySelector("input");
    const span = li.querySelector("span");
    effect(() => {
      li.classList.toggle("done", item().done);
      box.checked = item().done;
      span.textContent = item().title;
    });
    box.addEventListener("change", () =>
      todos.update((ts) => ts.map((t) => (t.id === item().id ? { ...t, done: box.checked } : t))),
    );
    li.querySelector("button").addEventListener("click", () =>
      todos.update((ts) => ts.filter((t) => t.id !== item().id)),
    );
    return li;
  });
});
