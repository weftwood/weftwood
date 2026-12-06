// Package ui embeds the source files used by the weft component registry.
package ui

import "embed"

// Source contains the registry files and their license.
// The .tmpl suffix keeps the registry out of application code generation.
//
//go:embed registry/*
var Source embed.FS
