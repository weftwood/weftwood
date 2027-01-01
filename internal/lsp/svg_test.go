package lsp

import "testing"

func TestRenameInSVG(t *testing.T) {
	p := newProject(t, `
-- app/page.weft --
package app

type Day struct {
	«Count» int
}

component Page() {
	<Chart days={[]Day{{«Count»: 1}}} />
}

component Chart(days []Day) {
	<svg>
		for _, day := range days {
			<circle cx={day.«Count»}><title>Sold: {day.«Count»}</title></circle>
			if day.«Count» < 5 {
				<text x={day.«Count»}>{day.«Count»}</text>
			}
		}
	</svg>
}
`)
	p.check("Sold")
}
