package main

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

var islandScript = regexp.MustCompile(`<script type="module" src="/assets/weft-route-[0-9a-f]{16}-`)

func TestE2EShaderHTTP(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		path      string
		wantText  string
		hasIsland bool
	}{
		{"/", "Interference Rings", true},
		{"/grid", "Twelve Shaders", true},
		{"/about", "zero shader runtime code", false},
		{"/broken", "Broken Shader", true},
	} {
		res, err := server.Client().Get(server.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		html := string(body)
		if res.StatusCode != http.StatusOK || !strings.Contains(html, tc.wantText) {
			t.Fatalf("GET %s: status %d, missing %q", tc.path, res.StatusCode, tc.wantText)
		}
		if res.Header.Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("GET %s: CSP = %q", tc.path, res.Header.Get("Content-Security-Policy"))
		}
		if got := islandScript.MatchString(html); got != tc.hasIsland {
			t.Fatalf("GET %s: hasIsland = %v, want %v", tc.path, got, tc.hasIsland)
		}
	}
}

// probeScript runs before page scripts in every document (not subject to page CSP)
// to observe WebGL2 context lifecycles, draw calls, CSP violations, and island errors.
const probeScript = `
(() => {
  const probe = {
    contexts: [],
    draws: new WeakMap(),
    peakLive: 0,
    evicted: 0,
    restored: 0,
    islandErrors: [],
    cspViolations: [],
    liveCount() {
      let n = 0;
      for (const rec of probe.contexts) if (!rec.gl.isContextLost()) n++;
      return n;
    },
    drawsFor(canvas) {
      return probe.draws.get(canvas) || 0;
    },
  };
  globalThis.__shaderProbe = probe;

  document.addEventListener("securitypolicyviolation", (e) => {
    probe.cspViolations.push(e.violatedDirective + ": " + e.blockedURI);
  });
  document.addEventListener("weftwood:island-error", (e) => {
    probe.islandErrors.push(e.detail?.message || String(e.detail));
  });

  const origGetContext = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(kind, opts) {
    const gl = origGetContext.call(this, kind, opts);
    if (kind === "webgl2" && gl && !this.__weftTracked) {
      this.__weftTracked = true;
      const rec = { canvas: this, gl };
      probe.contexts.push(rec);
      probe.peakLive = Math.max(probe.peakLive, probe.liveCount());

      const origDraw = gl.drawArrays.bind(gl);
      gl.drawArrays = (...args) => {
        probe.draws.set(this, (probe.draws.get(this) || 0) + 1);
        return origDraw(...args);
      };

      this.addEventListener("webglcontextlost", () => {
        probe.evicted++;
      });
      this.addEventListener("webglcontextrestored", () => {
        probe.restored++;
        probe.peakLive = Math.max(probe.peakLive, probe.liveCount());
      });
    }
    return gl;
  };
})();
`

type chromeSession struct {
	t        *testing.T
	ctx      context.Context
	mu       sync.Mutex
	problems []string
}

func newChromeSession(t *testing.T) *chromeSession {
	t.Helper()
	if testing.Short() {
		t.Skip("Chrome E2E is skipped in short mode")
	}
	var chrome string
	for _, candidate := range []string{
		os.Getenv("CHROME_PATH"),
		"google-chrome",
		"google-chrome-stable",
		"chromium",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	} {
		if candidate == "" {
			continue
		}
		if found, err := exec.LookPath(candidate); err == nil {
			chrome = found
			break
		}
	}
	if chrome == "" {
		t.Skip("Chrome executable unavailable; set CHROME_PATH")
	}
	options := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	options = append(options,
		chromedp.ExecPath(chrome),
		chromedp.Flag("enable-unsafe-swiftshader", true),
		chromedp.WindowSize(1000, 700),
	)
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), options...)
	t.Cleanup(cancelAlloc)
	ctx, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	t.Cleanup(cancel)

	s := &chromeSession{t: t, ctx: ctx}
	chromedp.ListenTarget(ctx, func(ev any) {
		switch ev := ev.(type) {
		case *cdpruntime.EventExceptionThrown:
			s.record("exception: " + ev.ExceptionDetails.Text)
		case *cdpruntime.EventConsoleAPICalled:
			if ev.Type == cdpruntime.APITypeError {
				var parts []string
				for _, arg := range ev.Args {
					if arg.Description != "" {
						parts = append(parts, arg.Description)
					} else if len(arg.Value) > 0 {
						parts = append(parts, string(arg.Value))
					}
				}
				s.record("console.error: " + strings.Join(parts, " "))
			}
		}
	})
	s.run("install probe", chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(probeScript).Do(ctx)
		return err
	}))
	return s
}

func (s *chromeSession) record(msg string) {
	s.mu.Lock()
	s.problems = append(s.problems, msg)
	s.mu.Unlock()
}

func (s *chromeSession) run(label string, actions ...chromedp.Action) {
	s.t.Helper()
	if err := chromedp.Run(s.ctx, actions...); err != nil {
		s.t.Fatalf("%s: %v", label, err)
	}
}

func (s *chromeSession) checkClean(step string) {
	s.t.Helper()
	var csp []string
	s.run(step+" check CSP", chromedp.Evaluate(`window.__shaderProbe?.cspViolations || []`, &csp))
	s.mu.Lock()
	probs := append([]string(nil), s.problems...)
	s.mu.Unlock()
	for _, v := range csp {
		probs = append(probs, "csp: "+v)
	}
	if len(probs) > 0 {
		s.t.Fatalf("%s: unexpected browser errors: %v", step, probs)
	}
}

func waitFrames(n int) chromedp.Action {
	expr := fmt.Sprintf(`new Promise((resolve) => {
		let left = %d;
		const step = () => (--left <= 0 ? resolve(true) : requestAnimationFrame(step));
		requestAnimationFrame(step);
	})`, n)
	return chromedp.Evaluate(expr, nil, func(p *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams {
		return p.WithAwaitPromise(true)
	})
}

func waitPredicate(pred string) chromedp.Action {
	return chromedp.Poll(pred, nil, chromedp.WithPollingTimeout(8*time.Second))
}

type rgb struct{ r, g, b uint8 }

func decodeSamples(t *testing.T, pngBytes []byte) []rgb {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("decode canvas screenshot: %v", err)
	}
	b := img.Bounds()
	if b.Dx() < 20 || b.Dy() < 20 {
		t.Fatalf("canvas screenshot too small: %v", b)
	}
	points := [][2]float64{
		{0.18, 0.22},
		{0.35, 0.65},
		{0.50, 0.50},
		{0.72, 0.30},
		{0.84, 0.78},
	}
	out := make([]rgb, 0, len(points))
	for _, pt := range points {
		x := b.Min.X + int(float64(b.Dx())*pt[0])
		y := b.Min.Y + int(float64(b.Dy())*pt[1])
		r, g, bl, _ := img.At(x, y).RGBA()
		out = append(out, rgb{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)})
	}
	return out
}

func assertVaried(t *testing.T, label string, samples []rgb) {
	t.Helper()
	maxDiff := 0
	for i := 0; i < len(samples); i++ {
		for j := i + 1; j < len(samples); j++ {
			dr := absInt(int(samples[i].r) - int(samples[j].r))
			dg := absInt(int(samples[i].g) - int(samples[j].g))
			db := absInt(int(samples[i].b) - int(samples[j].b))
			if d := dr + dg + db; d > maxDiff {
				maxDiff = d
			}
		}
	}
	if maxDiff < 25 {
		t.Fatalf("%s: canvas appears flat/unrendered, samples=%+v (maxDiff=%d)", label, samples, maxDiff)
	}
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func assertDominantBlue(t *testing.T, label string, samples []rgb) {
	t.Helper()
	for _, c := range samples {
		if int(c.b) <= int(c.r)+40 {
			t.Fatalf("%s: expected cool blue-dominant pixels, got %+v", label, samples)
		}
	}
}

func assertDominantRed(t *testing.T, label string, samples []rgb) {
	t.Helper()
	for _, c := range samples {
		if int(c.r) <= int(c.b)+40 {
			t.Fatalf("%s: expected warm red-dominant pixels, got %+v", label, samples)
		}
	}
}

// TestE2EChromeShaderHero verifies real pixel rendering, display:none skipping,
// reactive uniform updates via state button, off-screen pausing, context loss
// recovery, and releasing contexts on enhanced navigation.
func TestE2EChromeShaderHero(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	s := newChromeSession(t)

	var coolPNG, warmPNG, restoredPNG []byte
	var ctxCount int
	s.run("load hero and render",
		chromedp.Navigate(server.URL+"/"),
		waitPredicate(`document.querySelector(".hero-frame canvas")?.dataset.shader === "ready"`),
		waitFrames(3),
		chromedp.Evaluate(`window.__shaderProbe.contexts.length`, &ctxCount),
		chromedp.Screenshot(".hero-frame canvas", &coolPNG, chromedp.NodeVisible, chromedp.ByQuery),
	)
	if ctxCount != 1 {
		t.Fatalf("expected exactly 1 WebGL2 context (display:none canvas must get none), got %d", ctxCount)
	}
	coolSamples := decodeSamples(t, coolPNG)
	assertVaried(t, "initial cool shader", coolSamples)
	assertDominantBlue(t, "initial cool shader", coolSamples)

	// Toggle state uniform via button -> warm palette.
	s.run("toggle palette uniform",
		chromedp.Click(".toggle-palette", chromedp.ByQuery),
		waitFrames(4),
		chromedp.Screenshot(".hero-frame canvas", &warmPNG, chromedp.NodeVisible, chromedp.ByQuery),
	)
	warmSamples := decodeSamples(t, warmPNG)
	assertVaried(t, "warm shader after state change", warmSamples)
	assertDominantRed(t, "warm shader after state change", warmSamples)

	// Scroll canvas off screen -> drawArrays must stop advancing.
	var drawsOff1, drawsOff2, drawsBack int
	s.run("pause off screen",
		chromedp.Evaluate(`document.getElementById("below-fold").scrollIntoView()`, nil),
		waitFrames(4),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsOff1),
		waitFrames(8),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsOff2),
	)
	if drawsOff2 != drawsOff1 {
		t.Fatalf("shader kept rendering while off screen: draws went %d -> %d", drawsOff1, drawsOff2)
	}

	// Scroll back on screen -> rendering resumes.
	s.run("resume on screen",
		chromedp.Evaluate(`window.scrollTo(0, 0)`, nil),
		waitPredicate(fmt.Sprintf(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas")) > %d`, drawsOff2)),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsBack),
	)
	if drawsBack <= drawsOff2 {
		t.Fatalf("shader did not resume on screen: %d <= %d", drawsBack, drawsOff2)
	}

	// Simulate WebGL context loss and restoration -> recovers and draws pixels again.
	var drawsLost1, drawsLost2 int
	s.run("lose and restore context",
		chromedp.Evaluate(`(() => {
			const c = document.querySelector(".hero-frame canvas");
			const rec = window.__shaderProbe.contexts.find((r) => r.canvas === c);
			window.__testLoseExt = rec.gl.getExtension("WEBGL_lose_context");
			window.__testLoseExt.loseContext();
		})()`, nil),
		waitPredicate(`window.__shaderProbe.liveCount() === 0`),
		waitFrames(2),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsLost1),
		waitFrames(6),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsLost2),
		chromedp.Evaluate(`window.__testLoseExt.restoreContext()`, nil),
		waitPredicate(`window.__shaderProbe.liveCount() === 1`),
		waitPredicate(fmt.Sprintf(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas")) > %d`, drawsLost2)),
		waitFrames(3),
		chromedp.Screenshot(".hero-frame canvas", &restoredPNG, chromedp.NodeVisible, chromedp.ByQuery),
	)
	if drawsLost2 != drawsLost1 {
		t.Fatalf("shader drew while context was lost: %d -> %d", drawsLost1, drawsLost2)
	}
	restoredSamples := decodeSamples(t, restoredPNG)
	assertVaried(t, "restored shader", restoredSamples)
	assertDominantRed(t, "restored shader keeps reactive state", restoredSamples)

	// Enhanced navigation to /about releases all WebGL2 contexts without a full reload.
	var navKeep string
	var liveAfterNav int
	s.run("navigate to about via enhanced navigation",
		chromedp.Evaluate(`document.querySelector("nav").__keep = "alive"`, nil),
		chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery),
		waitPredicate(`document.querySelector("h1")?.textContent === "About"`),
		chromedp.Evaluate(`document.querySelector("nav").__keep || ""`, &navKeep),
		chromedp.Evaluate(`window.__shaderProbe.liveCount()`, &liveAfterNav),
	)
	if navKeep != "alive" {
		t.Fatalf("expected enhanced navigation, got full reload")
	}
	if liveAfterNav != 0 {
		t.Fatalf("expected 0 live contexts after navigating to /about, got %d", liveAfterNav)
	}
	s.checkClean("hero")
}

// TestE2EChromeShaderReducedMotion verifies prefers-reduced-motion: reduce draws
// exactly one still frame, stops looping, and redraws once when a uniform changes.
func TestE2EChromeShaderReducedMotion(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	s := newChromeSession(t)

	var draws1, draws2, drawsAfterClick1, drawsAfterClick2 int
	var coolPNG, warmPNG []byte
	s.run("reduced motion still frame",
		emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{
			{Name: "prefers-reduced-motion", Value: "reduce"},
		}),
		chromedp.Navigate(server.URL+"/"),
		waitPredicate(`document.querySelector(".hero-frame canvas")?.dataset.shader === "ready"`),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &draws1),
		waitFrames(8),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &draws2),
		chromedp.Screenshot(".hero-frame canvas", &coolPNG, chromedp.NodeVisible, chromedp.ByQuery),
	)
	if draws1 != 1 || draws2 != 1 {
		t.Fatalf("reduced motion should draw exactly 1 still frame, got %d then %d", draws1, draws2)
	}
	assertDominantBlue(t, "reduced motion initial", decodeSamples(t, coolPNG))

	s.run("reduced motion redraws once on uniform change",
		chromedp.Click(".toggle-palette", chromedp.ByQuery),
		waitPredicate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas")) === 2`),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsAfterClick1),
		waitFrames(8),
		chromedp.Evaluate(`window.__shaderProbe.drawsFor(document.querySelector(".hero-frame canvas"))`, &drawsAfterClick2),
		chromedp.Screenshot(".hero-frame canvas", &warmPNG, chromedp.NodeVisible, chromedp.ByQuery),
	)
	if drawsAfterClick1 != 2 || drawsAfterClick2 != 2 {
		t.Fatalf("reduced motion should redraw exactly once on uniform change, got %d then %d", drawsAfterClick1, drawsAfterClick2)
	}
	assertDominantRed(t, "reduced motion updated", decodeSamples(t, warmPNG))
	s.checkClean("reduced motion")
}

// TestE2EChromeShaderPoolAndNavigation verifies the 8-context limit across 12
// canvases, LRU eviction of off-screen canvases, restoration when scrolling back,
// and cleanup when leaving the page via enhanced navigation.
func TestE2EChromeShaderPoolAndNavigation(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	s := newChromeSession(t)

	s.run("load 12-canvas grid",
		emulation.SetDeviceMetricsOverride(800, 520, 1, false),
		chromedp.Navigate(server.URL+"/grid"),
		waitPredicate(`document.querySelectorAll(".grid canvas")[0]?.dataset.shader === "ready"`),
		waitPredicate(`document.querySelectorAll(".grid canvas")[1]?.dataset.shader === "ready"`),
	)

	// Scroll through all 6 rows of the 2-column grid so every canvas becomes visible.
	for _, idx := range []int{2, 4, 6, 8, 10} {
		s.run(fmt.Sprintf("scroll to row %d", idx/2),
			chromedp.Evaluate(fmt.Sprintf(`document.querySelectorAll(".grid canvas")[%d].scrollIntoView({block:"center"})`, idx), nil),
			waitPredicate(fmt.Sprintf(`document.querySelectorAll(".grid canvas")[%d].dataset.shader === "ready" && document.querySelectorAll(".grid canvas")[%d].dataset.shader === "ready"`, idx, idx+1)),
			waitFrames(2),
		)
	}

	var mid struct {
		ReadyCount int
		PeakLive   int
		Live       int
		Evicted    int
		FirstLost  bool
		FirstDraws int
	}
	s.run("check pool stats at bottom",
		chromedp.Evaluate(`({
			ReadyCount: [...document.querySelectorAll(".grid canvas")].filter((c) => c.dataset.shader === "ready").length,
			PeakLive: window.__shaderProbe.peakLive,
			Live: window.__shaderProbe.liveCount(),
			Evicted: window.__shaderProbe.evicted,
			FirstLost: window.__shaderProbe.contexts.find((r) => r.canvas === document.querySelectorAll(".grid canvas")[0]).gl.isContextLost(),
			FirstDraws: window.__shaderProbe.drawsFor(document.querySelectorAll(".grid canvas")[0]),
		})`, &mid),
	)
	if mid.ReadyCount != 12 {
		t.Fatalf("expected all 12 canvases ready, got %d", mid.ReadyCount)
	}
	if mid.PeakLive > 8 || mid.Live > 8 {
		t.Fatalf("live contexts exceeded 8: peak=%d current=%d", mid.PeakLive, mid.Live)
	}
	if mid.Evicted == 0 || !mid.FirstLost {
		t.Fatalf("expected oldest off-screen canvas 0 to be evicted: %+v", mid)
	}

	// Scroll back to top -> evicted canvas 0 must restore and draw again, staying <= 8 live.
	var after struct {
		PeakLive   int
		Live       int
		Restored   int
		FirstLost  bool
		FirstDraws int
	}
	s.run("scroll back to top and restore",
		chromedp.Evaluate(`window.scrollTo(0, 0)`, nil),
		waitPredicate(fmt.Sprintf(`!window.__shaderProbe.contexts.find((r) => r.canvas === document.querySelectorAll(".grid canvas")[0]).gl.isContextLost() && window.__shaderProbe.drawsFor(document.querySelectorAll(".grid canvas")[0]) > %d`, mid.FirstDraws)),
		chromedp.Evaluate(`({
			PeakLive: window.__shaderProbe.peakLive,
			Live: window.__shaderProbe.liveCount(),
			Restored: window.__shaderProbe.restored,
			FirstLost: window.__shaderProbe.contexts.find((r) => r.canvas === document.querySelectorAll(".grid canvas")[0]).gl.isContextLost(),
			FirstDraws: window.__shaderProbe.drawsFor(document.querySelectorAll(".grid canvas")[0]),
		})`, &after),
	)
	if after.PeakLive > 8 || after.Live > 8 {
		t.Fatalf("live contexts exceeded 8 after restore: %+v", after)
	}
	if after.Restored == 0 || after.FirstLost || after.FirstDraws <= mid.FirstDraws {
		t.Fatalf("evicted canvas did not restore and resume drawing: %+v (prev draws=%d)", after, mid.FirstDraws)
	}

	// Leaving /grid via enhanced navigation releases all live contexts.
	var liveAfterLeave int
	s.run("leave grid via enhanced navigation",
		chromedp.Click(`nav a[href="/about"]`, chromedp.ByQuery),
		waitPredicate(`document.querySelector("h1")?.textContent === "About"`),
		chromedp.Evaluate(`window.__shaderProbe.liveCount()`, &liveAfterLeave),
	)
	if liveAfterLeave != 0 {
		t.Fatalf("expected 0 live contexts after leaving /grid, got %d", liveAfterLeave)
	}
	s.checkClean("grid pool")
}

// TestE2EChromeShaderBroken verifies a GLSL compile error sets data-shader="failed"
// and reports the browser error mapped to the exact .weft file and line numbers.
func TestE2EChromeShaderBroken(t *testing.T) {
	server := httptest.NewServer(newHandler())
	t.Cleanup(server.Close)
	s := newChromeSession(t)

	var errors []string
	s.run("load broken shader",
		chromedp.Navigate(server.URL+"/broken"),
		waitPredicate(`document.querySelector("canvas")?.dataset.shader === "failed"`),
		chromedp.Evaluate(`window.__shaderProbe.islandErrors`, &errors),
	)
	if len(errors) != 1 {
		t.Fatalf("expected 1 weftwood:island-error event, got %v", errors)
	}
	msg := errors[0]
	for _, want := range []string{
		"broken/page.weft:15:",
		"undefined_first_symbol",
		"broken/page.weft:16:",
		"undefined_second_symbol",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("island error missing %q; got:\n%s", want, msg)
		}
	}
	s.checkClean("broken shader")
}
