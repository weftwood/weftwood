package main

import (
	"testing"

	"github.com/weftwood/weftwood/mail"
	"github.com/weftwood/weftwood/webtest"
)

func TestSignUpInABrowser(t *testing.T) {
	box := new(mail.Recorder)
	h, _, err := newHandler(handlerOptions{mail: box, baseURL: "http://localhost:8080", keys: testKeys()})
	if err != nil {
		t.Fatal(err)
	}
	page := webtest.Open(t, h, "/dashboard")
	page.At("/login?next=%2Fdashboard")
	page.Within("main").Click("Sign up")
	page.Fill("Email", alice)
	page.Click("Continue")
	page.See("Check your email")

	page.Open(mailLink(t, waitMail(t, box, 1), "/signup/confirm"))
	page.Fill("Password", oldPassword)
	page.Click("Create account")
	page.At("/dashboard")
	page.See(alice)
	page.Within("main").Click("Sign out")
	page.Open("/dashboard")
	page.At("/login?next=%2Fdashboard")
}
