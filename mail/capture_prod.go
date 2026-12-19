//go:build !weftdev

package mail

func captureDir() string { return "" }

func capture(string, envelope) error { return nil }
