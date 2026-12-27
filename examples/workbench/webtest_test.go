package main

import (
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestBoard(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	create := page.Within("form#create-task")
	create.Fill("Title", "Write the tests")
	create.Choose("Priority", "high")
	create.Fill("Assignee", "Av")
	page.Click("Ava")
	create.Click("Create task")
	row := page.Within("#tasks > li", "Write the tests")
	row.See("Ava")
	row.See("high")
	row.Check("Done")
	row.Fill("New title", "Write more tests")
	row.Click("Rename")
	page.Within("#tasks > li", "Write more tests").Click("Delete")
	page.DontSee("Write more tests")
	page.Click("Sort by priority")
	page.Within("#tasks > li:first-child").See("Prepare launch checklist")
}
