// Command benchmarks measures the same page made with Weftwood, Next.js, templ
// and html/template. See README.md.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

// Report is what -o writes. The website reads it.
type Report struct {
	Date, Machine, System string
	Go, Node              string
	Rounds                int
	Seconds               float64 // of load for each measurement
	Results               []Result
}

type Result struct {
	Name, Version string
	MedianMicros  float64 // to answer one request at a time
	P99Micros     float64
	PerSecond     float64 // with all cores and 32 connections
	PerCPUSecond  float64 // requests for each second of processor time
	ScriptBytes   int     // compressed
	HTMLBytes     int     // compressed
	MemoryBytes   int64   // after the load
	StartMillis   float64 // until the first answer
	DeployBytes   int64   // the files to copy to a server
}

type app struct {
	name, version string
	command       func(port string) *exec.Cmd
	deploy        string
}

const nextServer = "next/.next/standalone"

var apps = []app{
	{name: "Weftwood", command: binary("weft"), deploy: "bin/weft"},
	{name: "Next.js", deploy: nextServer, command: func(port string) *exec.Cmd {
		cmd := exec.Command("node", "server.js")
		cmd.Dir = nextServer
		cmd.Env = append(os.Environ(), "PORT="+port, "HOSTNAME=127.0.0.1", "NODE_ENV=production", "NEXT_TELEMETRY_DISABLED=1")
		return cmd
	}},
	{name: "templ", command: binary("templ"), deploy: "bin/templ"},
	{name: "html/template", command: binary("template"), deploy: "bin/template"},
}

func binary(name string) func(string) *exec.Cmd {
	return func(port string) *exec.Cmd { return exec.Command("bin/"+name, "-addr", "127.0.0.1:"+port) }
}

func main() {
	log.SetFlags(0)
	rounds := flag.Int("rounds", 3, "how often to measure each app; the result is the median")
	load := flag.Duration("time", 3*time.Second, "how long to send requests for each measurement")
	build := flag.Bool("build", true, "build the apps first")
	out := flag.String("o", "", "write the results to this JSON file")
	flag.Parse()
	if *rounds < 1 || *load <= 0 {
		log.Fatal("benchmarks: -rounds and -time must be more than zero")
	}
	if *build {
		if err := buildApps(); err != nil {
			log.Fatal(err)
		}
	}
	report, err := measure(*rounds, *load)
	if err != nil {
		log.Fatal(err)
	}
	report.print(os.Stdout)
	if *out != "" {
		data, err := json.MarshalIndent(report, "", "\t")
		if err == nil {
			err = os.WriteFile(*out, append(data, '\n'), 0o644)
		}
		if err != nil {
			log.Fatal(err)
		}
	}
}

func buildApps() error {
	steps := []struct {
		dir  string
		args []string
	}{
		{".", []string{"go", "build", "-trimpath", "-ldflags=-s -w", "-o", "bin/", "./weft", "./templ", "./template"}},
		{"next", []string{"npm", "ci", "--no-audit", "--no-fund"}},
		{"next", []string{"npm", "run", "build"}},
	}
	if err := os.MkdirAll("bin", 0o755); err != nil {
		return err
	}
	for _, s := range steps {
		log.Println("$", strings.Join(s.args, " "))
		cmd := exec.Command(s.args[0], s.args[1:]...)
		cmd.Dir, cmd.Env = s.dir, append(os.Environ(), "NEXT_TELEMETRY_DISABLED=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%w\n%s", err, out)
		}
	}
	// Next.js leaves this step to the user.
	static := nextServer + "/.next/static"
	if err := os.RemoveAll(static); err != nil {
		return err
	}
	return os.CopyFS(static, os.DirFS("next/.next/static"))
}

func measure(rounds int, load time.Duration) (*Report, error) {
	report := &Report{
		Date: time.Now().Format(time.DateOnly), Machine: machine(), System: runtime.GOOS + "/" + runtime.GOARCH,
		Go: strings.TrimPrefix(runtime.Version(), "go"), Node: strings.TrimPrefix(output("node", "--version"), "v"), Rounds: rounds, Seconds: load.Seconds(),
	}
	samples := make([][]Result, len(apps))
	var rows []string
	for round := range rounds {
		for i, a := range apps {
			log.Printf("round %d of %d: %s", round+1, rounds, a.name)
			r, got, err := a.run(load)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", a.name, err)
			}
			if rows == nil {
				rows = got
			}
			if !slices.Equal(got, rows) {
				return nil, fmt.Errorf("%s shows other rows than %s:\n%q\n%q", a.name, apps[0].name, got, rows)
			}
			samples[i] = append(samples[i], r)
		}
	}
	versions, err := versions()
	if err != nil {
		return nil, err
	}
	for i, a := range apps {
		r := samples[i][0]
		mid := func(value func(Result) float64) float64 {
			var all []float64
			for _, s := range samples[i] {
				all = append(all, value(s))
			}
			slices.Sort(all)
			return all[len(all)/2]
		}
		r.Name, r.Version = a.name, versions[a.name]
		r.MedianMicros = mid(func(r Result) float64 { return r.MedianMicros })
		r.P99Micros = mid(func(r Result) float64 { return r.P99Micros })
		r.PerSecond = mid(func(r Result) float64 { return r.PerSecond })
		r.PerCPUSecond = mid(func(r Result) float64 { return r.PerCPUSecond })
		r.StartMillis = mid(func(r Result) float64 { return r.StartMillis })
		r.MemoryBytes = int64(mid(func(r Result) float64 { return float64(r.MemoryBytes) }))
		report.Results = append(report.Results, r)
	}
	return report, nil
}

// run starts the app, checks its page and sends it requests.
func (a app) run(load time.Duration) (r Result, rows []string, err error) {
	port, err := freePort()
	if err != nil {
		return r, nil, err
	}
	cmd := a.command(port)
	var logged bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logged, &logged
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return r, nil, err
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if err != nil && logged.Len() > 0 {
			err = fmt.Errorf("%w\n%s", err, logged.Bytes())
		}
	}()
	origin := "http://127.0.0.1:" + port
	var page []byte
	for {
		if page, err = get(origin + "/"); err == nil {
			break
		}
		if time.Since(start) > 20*time.Second {
			return r, nil, fmt.Errorf("did not start: %w", err)
		}
		time.Sleep(time.Millisecond)
	}
	r.StartMillis = float64(time.Since(start).Microseconds()) / 1000

	if rows = tableRows(string(page)); len(rows) != 51 {
		return r, nil, fmt.Errorf("%d table rows, want 51", len(rows))
	}
	r.HTMLBytes = compressed(page)
	links, err := scripts(origin, string(page))
	if err != nil {
		return r, nil, err
	}
	for _, link := range links {
		script, err := get(link)
		if err != nil {
			return r, nil, err
		}
		r.ScriptBytes += compressed(script)
	}
	if r.DeployBytes, err = size(a.deploy); err != nil {
		return r, nil, err
	}

	addr := "127.0.0.1:" + port
	// JavaScript gets faster while it runs, so warm up for as long as the rest.
	if _, _, err := send(addr, connections, 2*load); err != nil {
		return r, nil, err
	}
	times, _, err := send(addr, 1, load)
	if err != nil {
		return r, nil, err
	}
	r.MedianMicros, r.P99Micros = micros(times[len(times)/2]), micros(times[len(times)*99/100])

	before, err := cpuTime(cmd.Process.Pid)
	if err != nil {
		return r, nil, err
	}
	times, took, err := send(addr, connections, load)
	if err != nil {
		return r, nil, err
	}
	after, err := cpuTime(cmd.Process.Pid)
	if err != nil {
		return r, nil, err
	}
	if after <= before {
		return r, nil, errors.New("too few requests to measure the processor time; use a longer -time")
	}
	r.PerSecond = float64(len(times)) / took.Seconds()
	r.PerCPUSecond = float64(len(times)) / (after - before).Seconds()
	r.MemoryBytes, err = memory(cmd.Process.Pid)
	return r, rows, err
}

func micros(d time.Duration) float64 { return float64(d.Nanoseconds()) / 1000 }

func get(url string) ([]byte, error) {
	res, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(res.Body)
}

var (
	row     = regexp.MustCompile(`(?s)<tr.*?</tr>`)
	comment = regexp.MustCompile(`(?s)<!--.*?-->`)
	tag     = regexp.MustCompile(`<[^>]*>`)
	loads   = regexp.MustCompile(`<script [^>]*>|<link [^>]*>`)
	address = regexp.MustCompile(` (?:src|href)="([^"]+)"`)
)

// tableRows returns the text of each row, so that all apps show the same.
func tableRows(page string) (rows []string) {
	for _, r := range row.FindAllString(page, -1) {
		text := tag.ReplaceAllString(comment.ReplaceAllString(r, ""), " ")
		rows = append(rows, strings.Join(strings.Fields(html.UnescapeString(text)), " "))
	}
	return rows
}

// scripts returns what a browser of today loads for the page.
func scripts(origin, page string) (links []string, err error) {
	base, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	for _, tag := range loads.FindAllString(page, -1) {
		script := strings.HasPrefix(tag, "<script") && !strings.Contains(strings.ToLower(tag), "nomodule")
		preload := strings.Contains(tag, `rel="modulepreload"`) || strings.Contains(tag, `rel="preload"`) && strings.Contains(tag, `as="script"`)
		m := address.FindStringSubmatch(tag)
		if m == nil || !script && !preload {
			continue
		}
		link, err := base.Parse(html.UnescapeString(m[1]))
		if err != nil {
			return nil, err
		}
		if !slices.Contains(links, link.String()) {
			links = append(links, link.String())
		}
	}
	return links, nil
}

// compressed is the size after gzip, the same for every app.
func compressed(data []byte) int {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Len()
}

func size(path string) (total int64, err error) {
	err = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			total += info.Size()
		}
		return err
	})
	return total, err
}

func versions() (map[string]string, error) {
	var pkg struct{ Dependencies map[string]string }
	data, err := os.ReadFile("next/package.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, err
	}
	v := map[string]string{
		"Weftwood":      output("git", "describe", "--tags", "--always"),
		"Next.js":       pkg.Dependencies["next"],
		"html/template": strings.TrimPrefix(runtime.Version(), "go"),
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/a-h/templ" {
				v["templ"] = strings.TrimPrefix(dep.Version, "v")
			}
		}
	}
	if v["templ"] == "" {
		v["templ"] = strings.TrimPrefix(output("go", "list", "-m", "-f", "{{.Version}}", "github.com/a-h/templ"), "v")
	}
	return v, nil
}

func output(name string, args ...string) string {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func (r *Report) print(w io.Writer) {
	fmt.Fprintf(w, "\n%s, %s, Go %s, Node.js %s, %s\n\n", r.Machine, r.System, r.Go, r.Node, r.Date)
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(t, "\tversion\tmedian µs\tp99 µs\trequests/s\tper CPU second\tscript KB\tHTML KB\tmemory MB\tstart ms\tdeploy MB\t")
	for _, a := range r.Results {
		fmt.Fprintf(t, "%s\t%s\t%.0f\t%.0f\t%.0f\t%.0f\t%.1f\t%.1f\t%.0f\t%.0f\t%.1f\t\n", a.Name, a.Version, a.MedianMicros, a.P99Micros, a.PerSecond, a.PerCPUSecond,
			float64(a.ScriptBytes)/1e3, float64(a.HTMLBytes)/1e3, float64(a.MemoryBytes)/1e6, a.StartMillis, float64(a.DeployBytes)/1e6)
	}
	_ = t.Flush()
}
