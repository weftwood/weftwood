// Package bench holds the results of the last run of the benchmarks.
package bench

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

//go:embed results.json
var data []byte

// Report is what the command in benchmarks writes.
type Report struct {
	Date, Machine, System, Go, Node string
	Rounds                          int
	Seconds                         float64
	Results                         []Result
}

type Result struct {
	Name, Version                                    string
	MedianMicros, P99Micros, PerSecond, PerCPUSecond float64
	ScriptBytes, HTMLBytes, MemoryBytes, DeployBytes int64
	StartMillis                                      float64
}

// Last is the last run.
var Last = func() (r Report) {
	if err := json.Unmarshal(data, &r); err != nil {
		panic(err)
	}
	return r
}()

// Chart compares the apps by one measure.
type Chart struct {
	Title, About string
	Bars         []Bar
}

// Bar is one app. Width is out of 1000 for the longest.
type Bar struct {
	Name, Value string
	Width       int
}

// Charts holds what the page shows.
var Charts = []Chart{
	chart("JavaScript to download", "Compressed. templ and html/template have nothing for the browser, so their apps have a small script written by hand.",
		func(r Result) float64 { return float64(r.ScriptBytes) }, func(n float64) string { return decimal(n/1e3) + " KB" }),
	chart("Pages for each second of processor time", "Longer is better. The fair way to compare servers here, because Node.js runs JavaScript on one core and Go uses them all.",
		func(r Result) float64 { return r.PerCPUSecond }, func(n float64) string { return thousands(n) }),
	chart("Time to answer one request", "The median, on the same machine, so without a network.",
		func(r Result) float64 { return r.MedianMicros }, func(n float64) string { return thousands(n) + " µs" }),
	chart("Memory after the load", "",
		func(r Result) float64 { return float64(r.MemoryBytes) }, func(n float64) string { return thousands(n/1e6) + " MB" }),
	chart("Time to start", "From the command to the first page.",
		func(r Result) float64 { return r.StartMillis }, func(n float64) string { return thousands(n) + " ms" }),
	chart("Files to deploy", "Next.js needs Node.js too, which is not counted.",
		func(r Result) float64 { return float64(r.DeployBytes) }, func(n float64) string { return decimal(n/1e6) + " MB" }),
}

func chart(title, about string, value func(Result) float64, format func(float64) string) Chart {
	c := Chart{Title: title, About: about}
	longest := 0.0
	for _, r := range Last.Results {
		longest = max(longest, value(r))
	}
	for _, r := range Last.Results {
		c.Bars = append(c.Bars, Bar{r.Name, format(value(r)), max(2, int(math.Round(value(r)/longest*1000)))})
	}
	return c
}

func decimal(n float64) string { return strconv.FormatFloat(n, 'f', 1, 64) }

// thousands writes 12345.6 as 12,346.
func thousands(n float64) string {
	i := int(math.Round(n))
	if i < 1000 {
		return strconv.Itoa(i)
	}
	return fmt.Sprintf("%d,%03d", i/1000, i%1000)
}
