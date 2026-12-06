package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/weftwood/weftwood/examples/workbench/webassets"
	"github.com/weftwood/weftwood/render"
)

type boardWire struct {
	Tasks  []boardRow     `json:"tasks"`
	Create createTaskView `json:"create"`
}

type boardRow struct {
	Task  taskWire `json:"task"`
	Draft string   `json:"draft"`
	Error string   `json:"error"`
}

type createTaskView struct {
	Title         string
	Priority      string
	Assignee      string
	TitleError    string
	PriorityError string
	AssigneeError string
	Module        string
}

func boardProps(tasks []taskWire, state pageState, module string) boardWire {
	input, errs := state.input, state.errors
	if state.rowID != "" {
		input, errs = taskInput{Priority: "low"}, nil
	}
	props := boardWire{
		Tasks: make([]boardRow, 0, len(tasks)),
		Create: createTaskView{
			Title:         htmlWireString(input.Title),
			Priority:      htmlWireString(input.Priority),
			Assignee:      htmlWireString(input.Assignee),
			TitleError:    errs["title"],
			PriorityError: errs["priority"],
			AssigneeError: errs["assignee"],
			Module:        module,
		},
	}
	for _, task := range tasks {
		task.Title = htmlWireString(task.Title)
		row := boardRow{Task: task, Draft: task.Title}
		if task.ID == state.rowID {
			row.Draft, row.Error = htmlWireString(state.input.Title), state.errors["title"]
		}
		props.Tasks = append(props.Tasks, row)
	}
	return props
}

// Match encoding/json's replacement of invalid UTF-8 at the HTML wire boundary.
func htmlWireString(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	return strings.Map(func(r rune) rune { return r }, value)
}

func (a app) page(w http.ResponseWriter, status int, state pageState) {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Team tasks</title><link rel="icon" href="data:,"><link rel="stylesheet" href="`)
	render.Text(&b, webassets.Build.URL("style"))
	b.WriteString(`">`)
	entries := []string{"sort", "workbench"}
	for _, url := range webassets.Build.Preloads(entries...) {
		b.WriteString(`<link rel="modulepreload" href="`)
		render.Text(&b, url)
		b.WriteString(`">`)
	}
	// Module scripts execute in document order. Sort registers before start().
	for _, entry := range entries {
		b.WriteString(`<script type="module" src="`)
		render.Text(&b, webassets.Build.URL(entry))
		b.WriteString(`"></script>`)
	}
	b.WriteString(`</head><body><main><h1>Team tasks</h1>`)
	if err := Workbench(&b, boardProps(a.tasks.snapshot(), state, webassets.Build.URL("combobox")), nil); err != nil {
		log.Printf("render workbench: %v", err)
		http.Error(w, "Could not render the task board.", http.StatusInternalServerError)
		return
	}
	b.WriteString(`</main></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write([]byte(b.String()))
}

type CreateTaskProps struct {
	Form createTaskView
}

func CreateTask(w io.Writer, component CreateTaskProps, _ render.Children) error {
	props := component.Form
	b := new(strings.Builder)
	b.WriteString(`<section class="create" aria-labelledby="new-task-heading"><h2 id="new-task-heading">New task</h2><form id="create-task" method="post" action="/tasks" novalidate><div><label for="title">Title</label><input id="title" name="title" required aria-describedby="title-error" value="`)
	render.Text(b, props.Title)
	b.WriteString(`"`)
	invalidAttr(b, props.TitleError)
	b.WriteString(`>`)
	fieldError(b, "title-error", props.TitleError)
	b.WriteString(`</div><div><label for="priority">Priority</label><select id="priority" name="priority" aria-describedby="priority-error"`)
	invalidAttr(b, props.PriorityError)
	b.WriteString(`>`)
	if !slices.Contains(priorities, props.Priority) {
		option(b, props.Priority, true)
	}
	for _, p := range priorities {
		option(b, p, p == props.Priority)
	}
	b.WriteString(`</select>`)
	fieldError(b, "priority-error", props.PriorityError)
	b.WriteString(`</div>`)
	assigneeWidget(b, props.Assignee, props.AssigneeError, props.Module)
	b.WriteString(`<button type="submit">Create task</button><p data-create-error role="status"></p></form></section>`)
	_, err := io.WriteString(w, b.String())
	return err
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
