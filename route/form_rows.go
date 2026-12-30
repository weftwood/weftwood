package route

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/render"
)

// ChangesRows reports whether a button that adds or removes a row sent the form,
// so that nothing is checked or saved. It is for generated code only.
func ChangesRows(input url.Values) bool { return input.Has(render.RowParameter) }

// SubmittedRows returns the fields of each row of a list in a submitted form, and
// adds or removes a row if such a button sent it. A new row is nil. The browser
// moves the focus to the row with the number focus, as in render.NewFormRows. It
// is for generated code only.
func SubmittedRows(input url.Values, spec *render.FormRowsSpec, errs *FormErrors, list Field) (rows []url.Values, focus int) {
	tooMany := false
	byNumber := make(map[int]url.Values)
	for key, values := range input {
		cell, ok := strings.CutPrefix(key, spec.Name+".")
		number, field, isCell := strings.Cut(cell, ".")
		row, err := strconv.Atoi(number)
		if !ok || !isCell || err != nil || row < 0 || strconv.Itoa(row) != number {
			continue
		}
		if row >= spec.Max {
			tooMany = true
			continue
		}
		if byNumber[row] == nil {
			byNumber[row] = make(url.Values)
		}
		byNumber[row][field] = values
	}
	numbers := slices.Sorted(maps.Keys(byNumber))
	for _, number := range numbers {
		rows = append(rows, byNumber[number])
	}

	focus = -1
	change := input.Get(render.RowParameter)
	if number, ok := strings.CutPrefix(change, "remove:"+spec.Name+":"); ok {
		i := slices.IndexFunc(numbers, func(n int) bool { return strconv.Itoa(n) == number })
		if i >= 0 && len(rows) > spec.Min {
			rows = slices.Delete(rows, i, i+1)
			focus = max(0, min(i, len(rows)-1))
		}
	} else if change == "add:"+spec.Name && len(rows) < spec.Max {
		focus = len(rows)
		rows = append(rows, nil)
	}

	if errs.rows == nil {
		errs.rows = make(map[*string]int)
	}
	errs.rows[list.name] = len(rows)
	if tooMany {
		errs.Report(list, FormProblem{Rule: "maxrows", Limit: strconv.Itoa(spec.Max), Message: "Enter at most " + rowCount(spec.Max) + "."})
	} else if len(rows) < spec.Min {
		errs.Report(list, FormProblem{Rule: "minrows", Limit: strconv.Itoa(spec.Min), Message: "Enter at least " + rowCount(spec.Min) + "."})
	}
	return rows, focus
}

func rowCount(n int) string {
	if n == 1 {
		return "1 row"
	}
	return strconv.Itoa(n) + " rows"
}
