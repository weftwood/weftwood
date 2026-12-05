package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/render"
)

type boardWire struct {
	Tasks []taskWire `json:"tasks"`
}

func (a app) page(w http.ResponseWriter, status int, state pageState) {
	var b strings.Builder
	tasks := a.tasks.snapshot()
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Team tasks</title><link rel="icon" href="data:,"><link rel="stylesheet" href="/app.css">`)
	// Module scripts execute in document order. Sort registers before start().
	for _, entry := range []string{"sort", "workbench"} {
		b.WriteString(`<script type="module" src="`)
		render.Text(&b, a.manifest[entry])
		b.WriteString(`"></script>`)
	}
	b.WriteString(`</head><body><main><h1>Team tasks</h1>`)
	render.IslandOpen(&b, "div", "Workbench", render.OnLoad, boardWire{tasks})
	createForm(&b, state, a.manifest["combobox"])
	b.WriteString(`<section class="board" aria-labelledby="task-heading"><header><h2 id="task-heading">Task list</h2>`)
	render.IslandOpen(&b, "div", "Sort", render.OnInteraction, nil)
	b.WriteString(`<button type="button" aria-pressed="false" hidden>Sort by priority</button>`)
	render.IslandClose(&b, "div")
	b.WriteString(`</header><p data-row-error role="status"></p><ul id="tasks">`)
	for _, t := range tasks {
		taskRow(&b, t, state)
	}
	b.WriteString(`</ul></section>`)
	render.IslandClose(&b, "div")
	b.WriteString(`</main></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write([]byte(b.String()))
}

func createForm(b *strings.Builder, state pageState, module string) {
	in, errs := state.input, state.errors
	if state.rowID != "" {
		in, errs = taskInput{Priority: "low"}, nil
	}
	b.WriteString(`<section class="create" aria-labelledby="new-task-heading"><h2 id="new-task-heading">New task</h2><form id="create-task" method="post" action="/tasks" novalidate><div><label for="title">Title</label><input id="title" name="title" required aria-describedby="title-error" value="`)
	render.Text(b, in.Title)
	b.WriteString(`"`)
	invalidAttr(b, errs["title"])
	b.WriteString(`>`)
	fieldError(b, "title-error", errs["title"])
	b.WriteString(`</div><div><label for="priority">Priority</label><select id="priority" name="priority" aria-describedby="priority-error"`)
	invalidAttr(b, errs["priority"])
	b.WriteString(`>`)
	if !slices.Contains(priorities, in.Priority) {
		option(b, in.Priority, true)
	}
	for _, p := range priorities {
		option(b, p, p == in.Priority)
	}
	b.WriteString(`</select>`)
	fieldError(b, "priority-error", errs["priority"])
	b.WriteString(`</div>`)
	assigneeWidget(b, in.Assignee, errs["assignee"], module)
	b.WriteString(`<button type="submit">Create task</button><p data-create-error role="status"></p></form></section>`)
}

func option(b *strings.Builder, value string, selected bool) {
	b.WriteString(`<option value="`)
	render.Text(b, value)
	b.WriteString(`"`)
	if selected {
		b.WriteString(` selected`)
	}
	b.WriteString(`>`)
	render.Text(b, value)
	b.WriteString(`</option>`)
}

func invalidAttr(b *strings.Builder, message string) {
	if message != "" {
		b.WriteString(` aria-invalid="true"`)
	}
}

func fieldError(b *strings.Builder, id, message string) {
	fmt.Fprintf(b, `<p id="%s" class="error" role="status">`, id)
	render.Text(b, message)
	b.WriteString(`</p>`)
}

// The closed widget attributes match the pinned Zag connect output.
func assigneeWidget(b *strings.Builder, value, message, module string) {
	b.WriteString(`<div id="combobox:assignee" class="assignee" data-scope="combobox" data-part="root"`)
	render.IslandAttrs(b, "Assignee", render.OnInteraction, nil, module)
	zagInvalidAttr(b, message)
	b.WriteString(`><label id="combobox:assignee:label" for="combobox:assignee:input" data-scope="combobox" data-part="label"`)
	zagInvalidAttr(b, message)
	b.WriteString(`>Assignee</label><div id="combobox:assignee:control" data-scope="combobox" data-part="control" data-state="closed"`)
	zagInvalidAttr(b, message)
	b.WriteString(`><input id="combobox:assignee:input" data-scope="combobox" data-part="input" data-state="closed" name="assignee" type="text" list="assignee-suggestions" role="combobox" aria-autocomplete="list" aria-controls="combobox:assignee:content" aria-expanded="false" aria-describedby="assignee-error" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false" value="`)
	render.Text(b, value)
	b.WriteString(`"`)
	invalidAttr(b, message)
	zagInvalidAttr(b, message)
	b.WriteString(`></div><datalist id="assignee-suggestions">`)
	for _, name := range assignees {
		option(b, name, false)
	}
	b.WriteString(`</datalist><ul id="combobox:assignee:content" data-scope="combobox" data-part="content" role="listbox" tabindex="-1" hidden data-state="closed" aria-labelledby="combobox:assignee:label">`)
	for _, name := range assignees {
		selected := name == value
		check := "unchecked"
		if selected {
			check = "checked"
		}
		fmt.Fprintf(b, `<li id="combobox:assignee:option:%s" data-scope="combobox" data-part="item" role="option" tabindex="-1" data-state="%s" aria-selected="%t" data-value="%s">`, name, check, selected, name)
		render.Text(b, name)
		b.WriteString(`</li>`)
	}
	b.WriteString(`</ul><span class="visually-hidden" data-announcement="selection" aria-live="assertive" aria-atomic="true" role="alert"></span><span class="visually-hidden" data-announcement="results" aria-live="polite" aria-atomic="true" role="status"></span>`)
	fieldError(b, "assignee-error", message)
	b.WriteString(`</div>`)
}

func zagInvalidAttr(b *strings.Builder, message string) {
	if message != "" {
		b.WriteString(` data-invalid=""`)
	}
}

// Keep the shape in sync with taskTemplate in client/entry.js until a compiler
// can emit both targets from one source. Chrome compares the parsed DOM.
func taskRow(b *strings.Builder, t taskWire, state pageState) {
	title, message := t.Title, ""
	if t.ID == state.rowID {
		title, message = state.input.Title, state.errors["title"]
	}
	fmt.Fprintf(b, `<li data-k="%s"><div class="summary"><strong data-title>`, t.ID)
	render.Text(b, t.Title)
	b.WriteString(`</strong><span data-priority>`)
	render.Text(b, t.Priority)
	b.WriteString(`</span><span data-assignee>`)
	render.Text(b, displayAssignee(t.Assignee))
	fmt.Fprintf(b, `</span></div><div class="actions"><form method="post" data-action="toggle" action="/tasks/%s/toggle"><label><input type="checkbox" name="done" value="true"`, t.ID)
	if t.Done {
		b.WriteString(` checked`)
	}
	fmt.Fprintf(b, `> Done</label><button type="submit">Save status</button></form><form method="post" data-action="rename" action="/tasks/%s/rename"><label><span class="visually-hidden">New title</span><input name="title" required aria-describedby="rename-error-%s" value="`, t.ID, t.ID)
	render.Text(b, title)
	b.WriteString(`"`)
	invalidAttr(b, message)
	b.WriteString(`></label><button type="submit">Rename</button></form>`)
	fmt.Fprintf(b, `<form method="post" data-action="delete" action="/tasks/%s/delete"><button type="submit">Delete</button></form></div>`, t.ID)
	fieldError(b, "rename-error-"+t.ID, message)
	b.WriteString(`</li>`)
}

func displayAssignee(name string) string {
	if name == "" {
		return "Unassigned"
	}
	return name
}
