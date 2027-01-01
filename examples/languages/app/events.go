package app

import "time"

// Event is something to book. A real app has these in its database.
type Event struct {
	ID          string
	Name        map[Lang]string
	Day         time.Time
	Cents, Free int
}

var events = []Event{
	{"lantern-walk", map[Lang]string{English: "Lantern walk", German: "Laternenwanderung"}, time.Date(2027, 3, 12, 0, 0, 0, 0, time.UTC), 450, 24},
	{"bread-workshop", map[Lang]string{English: "Bread workshop", German: "Brotbackkurs"}, time.Date(2027, 5, 8, 0, 0, 0, 0, time.UTC), 3900, 1},
	{"park-concert", map[Lang]string{English: "Concert in the park", German: "Konzert im Park"}, time.Date(2027, 7, 17, 0, 0, 0, 0, time.UTC), 1250, 180},
}

func findEvent(id string) (Event, bool) {
	for _, event := range events {
		if event.ID == id {
			return event, true
		}
	}
	return Event{}, false
}
