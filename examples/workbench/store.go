package main

import (
	"slices"
	"strconv"
	"sync"
)

type task struct {
	id       uint64
	title    string
	priority string
	assignee string
	done     bool
	ownerID  string
}

// taskWire is the complete public projection used in HTML state and JSON.
type taskWire struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Priority string `json:"priority"`
	Assignee string `json:"assignee"`
	Done     bool   `json:"done"`
}

func (t task) wire() taskWire {
	return taskWire{strconv.FormatUint(t.id, 10), t.title, t.priority, t.assignee, t.done}
}

var priorities = []string{"low", "medium", "high"}
var assignees = []string{"Ava", "Mateo", "Maya"}

type store struct {
	mu    sync.Mutex
	next  uint64
	tasks []task // newest first
}

func newStore() *store {
	s := new(store)
	s.create(taskInput{Title: "Prepare launch checklist", Priority: "high", Assignee: "Maya"})
	s.create(taskInput{Title: "Archive last week's notes", Priority: "low", Assignee: "Ava"})
	s.update(2, "toggle", taskInput{Done: true})
	s.create(taskInput{Title: "Review onboarding feedback", Priority: "medium", Assignee: "Mateo"})
	return s
}

func (s *store) snapshot() []taskWire {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]taskWire, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t.wire())
	}
	return out
}

func (s *store) create(in taskInput) taskWire {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	t := task{id: s.next, title: in.Title, priority: in.Priority, assignee: in.Assignee, ownerID: "internal-team"}
	s.tasks = slices.Insert(s.tasks, 0, t)
	return t.wire()
}

func (s *store) update(id uint64, action string, in taskInput) (taskWire, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		t := &s.tasks[i]
		if t.id != id {
			continue
		}
		switch action {
		case "toggle":
			t.done = in.Done
		case "rename":
			t.title = in.Title
		case "delete":
			s.tasks = slices.Delete(s.tasks, i, i+1)
			return taskWire{}, true
		}
		return t.wire(), true
	}
	return taskWire{}, false
}
