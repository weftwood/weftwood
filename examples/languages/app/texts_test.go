package app

import (
	"reflect"
	"testing"
)

func TestTextsAreComplete(t *testing.T) {
	for _, lang := range Languages {
		if lang.T() == nil {
			t.Errorf("%s has no texts", lang)
			continue
		}
		texts := reflect.ValueOf(*lang.T())
		for i := range texts.NumField() {
			if texts.Field(i).IsZero() {
				t.Errorf("%s has no %s", lang, texts.Type().Field(i).Name)
			}
		}
	}
}
