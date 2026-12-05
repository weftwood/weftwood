import { computed, effect, island, list, onCleanup, signal, start, tpl } from "@weftwood/runtime";
import { mountAssignee } from "./combobox.js";

// The compiler will emit this fragment and the matching Go taskRow together.
const taskTemplate = tpl('<li><div class="summary"><strong data-title></strong><span data-priority></span><span data-assignee></span></div><div class="actions"><form method="post" data-action="toggle"><label><input type="checkbox" name="done" value="true"> Done</label><button type="submit">Save status</button></form><form method="post" data-action="rename"><label><span class="visually-hidden">New title</span><input name="title" required></label><button type="submit">Rename</button></form><form method="post" data-action="delete"><button type="submit">Delete</button></form></div><p class="error" role="status"></p></li>');
const priorityRank = { high: 0, medium: 1, low: 2 };

function lifetime() {
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  return controller.signal;
}

async function post(form, signal) {
  const fields = Object.fromEntries(new FormData(form));
  if (form.dataset.action === "toggle") fields.done = fields.done === "true";
  const response = await fetch(form.action, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify(fields),
    signal,
  });
  if (response.status === 204) return {};
  if (!response.ok && response.status !== 422) throw new Error(`HTTP ${response.status}`);
  return response.json();
}

function fieldError(input, message) {
  if (message) input.setAttribute("aria-invalid", "true");
  else input.removeAttribute("aria-invalid");
  document.getElementById(input.getAttribute("aria-describedby")).textContent = message || "";
}

function mountCreate(form, add) {
  const signal = lifetime();
  const widget = mountAssignee(form.querySelector(".assignee"), signal);
  const button = form.querySelector("button");
  onCleanup(() => (button.disabled = false));
  const error = form.querySelector("[data-create-error]");
  function showErrors(errors = {}) {
    widget.setInvalid(Boolean(errors.assignee));
    for (const field of ["title", "priority", "assignee"]) fieldError(form.elements[field], errors[field]);
  }

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (button.disabled) return;
    error.textContent = "";
    showErrors();
    button.disabled = true;
    try {
      const result = await post(form, signal);
      if (signal.aborted) return;
      if (result.errors) {
        showErrors(result.errors);
        form.elements[Object.keys(result.errors)[0]].focus();
        return;
      }
      add(result);
      form.elements.title.value = "";
      form.elements.priority.value = "low";
      widget.clear();
    } catch {
      if (!signal.aborted) error.textContent = "Could not create the task. Try again.";
    } finally {
      if (!signal.aborted) button.disabled = false;
    }
  }, { signal });
}

function mountRow(item, existing, update, error) {
  const el = existing || taskTemplate();
  const taskID = item().id;
  const title = el.querySelector("[data-title]");
  const priority = el.querySelector("[data-priority]");
  const assignee = el.querySelector("[data-assignee]");
  const checkbox = el.querySelector('[name="done"]');
  const rename = el.querySelector('[name="title"]');
  const forms = [...el.querySelectorAll("form")];
  const buttons = [...el.querySelectorAll("button")];
  const signal = lifetime();
  let pending = false;
  function enableActions() {
    pending = false;
    for (const button of buttons) button.disabled = false;
    checkbox.disabled = false;
  }
  onCleanup(enableActions);

  if (!existing) {
    for (const form of forms) form.action = `/tasks/${taskID}/${form.dataset.action}`;
    el.querySelector(".error").id = `rename-error-${taskID}`;
    rename.setAttribute("aria-describedby", `rename-error-${taskID}`);
  }
  let previous = existing ? item.peek() : {};
  effect(() => {
    const task = item();
    if (task.title !== previous.title) {
      title.textContent = task.title;
      rename.defaultValue = task.title;
    }
    if (task.priority !== previous.priority) priority.textContent = task.priority;
    if (task.assignee !== previous.assignee) assignee.textContent = task.assignee || "Unassigned";
    if (task.done !== previous.done) checkbox.defaultChecked = checkbox.checked = task.done;
    previous = task;
  });

  el.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (pending) return;
    const form = event.target;
    const action = form.dataset.action;
    pending = true;
    error.textContent = "";
    if (action === "rename") fieldError(rename, "");
    const request = post(form, signal);
    for (const button of buttons) button.disabled = true;
    checkbox.disabled = true;
    try {
      const result = await request;
      if (signal.aborted) return;
      if (result.errors) {
        fieldError(rename, result.errors.title);
      } else {
        if (action === "rename") rename.value = result.title;
        update(taskID, action === "delete" ? null : result);
      }
    } catch {
      if (!signal.aborted) {
        checkbox.checked = item.peek().done;
        error.textContent = "Could not update the task. Try again.";
      }
    } finally {
      if (!signal.aborted) enableActions();
    }
  }, { signal });
  checkbox.addEventListener("change", () => checkbox.form.requestSubmit(), { signal });
  return el;
}

island("Workbench", (el, state) => {
  const tasks = signal(state.tasks);
  const sorted = signal(false);
  const rows = computed(() => sorted()
    ? [...tasks()].sort((a, b) => priorityRank[a.priority] - priorityRank[b.priority])
    : tasks());
  const error = el.querySelector("[data-row-error]");
  const update = (id, task) => tasks.update((all) =>
    task ? all.map((t) => t.id === id ? task : t) : all.filter((t) => t.id !== id));

  list(el.querySelector("#tasks"), rows, (t) => t.id, (item, existing) =>
    mountRow(item, existing, update, error));
  mountCreate(el.querySelector("#create-task"), (task) => tasks.update((all) => [task, ...all]));
  const scope = lifetime();
  el.addEventListener("task-sort", (event) => sorted.set(event.detail), { signal: scope });
  const sortButton = el.querySelector('[data-island="Sort"] button');
  // Pointer sorting keeps focus in the current editor. Tab can still focus the button.
  sortButton.addEventListener("mousedown", (event) => {
    if (event.button === 0) event.preventDefault();
  }, { signal: scope });
  sortButton.hidden = false;
  onCleanup(() => (sortButton.hidden = true));
});

island("Sort", (el) => {
  const button = el.querySelector("button");
  button.addEventListener("click", () => {
    const pressed = button.getAttribute("aria-pressed") === "false";
    button.setAttribute("aria-pressed", pressed);
    el.dispatchEvent(new CustomEvent("task-sort", { detail: pressed, bubbles: true }));
  }, { signal: lifetime() });
});

start();
