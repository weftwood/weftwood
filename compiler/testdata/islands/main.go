package main

import (
	"encoding/json"
	"os"
	"strings"
)

type sample struct {
	HTML  string       `json:"html"`
	Props FixtureProps `json:"props"`
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "row-state" {
		if err := RowState(os.Stdout, RowStateProps{Sorted: true, Rows: []Row{
			{ID: "1", Title: "other-a"},
			{ID: "2", Title: "second"},
			{ID: "3", Title: "first"},
			{ID: "4", Title: "other-b"},
		}}, nil); err != nil {
			panic(err)
		}
		return
	}
	fixtures := []FixtureProps{
		{
			Start: -9, Divisor: 4, Enabled: true, Text: "🐿️\r\n<&\"\x00", URL: "/start?x=1&y=2", Bytes: []byte{0, 255},
			Rows: []Row{{"1", "Adopt this row", false}, {"2", "Retain this row", true}},
		},
		{
			Start: 13, Divisor: 4, Enabled: true, Text: "𐀀<xss>\r\x00", URL: "javascript:example", Bytes: []byte{0, 255},
			Rows: []Row{{"2", "Retain this row", false}, {"3\r", "<img src=x>\r\x00", true}, {"1", "Adopt this row", false}},
		},
		{
			Start: 13, Divisor: 4, Enabled: false, Text: "", URL: "/again", Bytes: []byte{0, 255},
			Rows: []Row{},
		},
	}
	var output []sample
	for _, props := range fixtures {
		var html strings.Builder
		if err := Fixture(&html, props, nil); err != nil {
			panic(err)
		}
		output = append(output, sample{html.String(), props})
	}
	if err := json.NewEncoder(os.Stdout).Encode(output); err != nil {
		panic(err)
	}
}
