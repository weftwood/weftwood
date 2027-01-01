package main

import (
	"strings"
	"testing"

	"github.com/weftwood/weftwood/webtest"
)

func TestSwitchAndBack(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/")
	page.At("/en")
	page.Click("Concert in the park")
	page.Click("Deutsch")
	page.At("/de/events/park-concert")
	page.See("Was ist los")
	page.See("Konzert im Park")
	page.See("Samstag, 17. Juli 2027")
	if !strings.Contains(page.HTML(), `<html lang="de"`) {
		t.Error("the German page does not say that it is German")
	}

	page.Back()
	page.At("/en/events/park-concert")
	page.See("Town events")
	page.See("Concert in the park")
	if !strings.Contains(page.HTML(), `<html lang="en"`) {
		t.Error("the English page does not say that it is English")
	}

	page.Open("/") // the choice stays
	page.At("/de")
}

func TestBook(t *testing.T) {
	page := webtest.Open(t, newHandler(), "/de/events/park-concert")
	page.SkipBrowserChecks()
	page.Fill("Plätze", "2")
	page.Click("Buchen")
	page.Status(422)
	page.See("Bitte ausfüllen.")

	page.Fill("Name", "Ada")
	page.Click("Buchen")
	page.At("/de/events/park-concert")
	page.See("Danke, Ada. Deine 2 Plätze sind gebucht.")
}
