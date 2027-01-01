package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strings"
	"testing"
)

type wireWithMarshaler struct {
	Values []byte `json:"values"`
	Empty  []bool `json:"empty"`
}

func (wireWithMarshaler) MarshalJSON() ([]byte, error) {
	return []byte(`{"unexpected":"custom marshaler output"}`), nil
}

type namedFloat float64

func (namedFloat) MarshalJSON() ([]byte, error) {
	return []byte(`"custom"`), nil
}

func TestWireProjection(t *testing.T) {
	state, err := WireState(wireWithMarshaler{Values: []byte{0, 255}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(state)
	if err != nil || string(got) != `{"empty":[],"values":[0,255]}` {
		t.Fatalf("WireState = %s, %v", got, err)
	}
	for _, invalid := range []any{
		struct{ private string }{"private"},
		struct {
			Field string `json:"-"`
		}{"omitted"},
		struct{ Value float32 }{1.5},
		struct{ Value int64 }{1 << 53},
		struct{ Value int64 }{-1 << 53},
		struct{ Value uint64 }{1 << 53},
	} {
		if _, err := WireState(invalid); err == nil {
			t.Errorf("accepted a field outside the wire contract: %T", invalid)
		}
	}
}

func TestWireProjectionFloat(t *testing.T) {
	type point struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	type payload struct {
		Price   namedFloat `json:"price"`
		NegZero float64    `json:"neg_zero"`
		Points  []point    `json:"points"`
		Weights []float64  `json:"weights"`
	}
	state, err := WireState(payload{
		Price:   12.5,
		NegZero: math.Copysign(0, -1),
		Points:  []point{{X: 0.5, Y: -1.25}},
		Weights: []float64{1e21, 5e-324},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"neg_zero":-0,"points":[{"x":0.5,"y":-1.25}],"price":12.5,"weights":[1e+21,5e-324]}`
	if string(got) != want {
		t.Fatalf("WireState JSON = %s, want %s", got, want)
	}

	type badStruct struct {
		Ratio float64
	}
	for _, tc := range []struct {
		name string
		val  any
		want string
	}{
		{"NaN", badStruct{Ratio: math.NaN()}, "Ratio:"},
		{"+Inf", badStruct{Ratio: math.Inf(1)}, "Ratio:"},
		{"-Inf", badStruct{Ratio: math.Inf(-1)}, "Ratio:"},
		{"slice NaN", struct{ Values []float64 }{[]float64{1, math.NaN()}}, "Values: [1]:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := WireState(tc.val); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "finite") {
				t.Fatalf("WireState(%s) = %v, want error naming %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestFloatOpAndNeg(t *testing.T) {
	if got := FloatOp("+", 0.1, 0.2); got != 0.30000000000000004 {
		t.Fatalf("FloatOp(+, 0.1, 0.2) = %.17g, want 0.30000000000000004", got)
	}
	x := 1.0 + math.Ldexp(1, -52)
	y := 1.0 + math.Ldexp(1, -52)
	z := -(1.0 + math.Ldexp(2, -52))
	if got := FloatOp("+", FloatOp("*", x, y), z); got != 0 {
		t.Fatalf("FMA fused: got %.17g, want 0", got)
	}
	if negZero := FloatNeg(0.0); negZero != 0 || !math.Signbit(negZero) {
		t.Fatalf("FloatNeg(0.0) = %v (signbit=%v), want -0", negZero, math.Signbit(negZero))
	}
	if posZero := FloatNeg(math.Copysign(0, -1)); posZero != 0 || math.Signbit(posZero) {
		t.Fatalf("FloatNeg(-0.0) = %v (signbit=%v), want +0", posZero, math.Signbit(posZero))
	}

	eval := func(fn func() float64) (err error) {
		defer CatchIslandExpression(&err)
		_ = fn()
		return nil
	}
	for _, tc := range []struct {
		name string
		op   string
		a, b float64
		want string
	}{
		{"div zero", "/", 1, 0, "division by zero"},
		{"zero div zero", "/", 0, 0, "division by zero"},
		{"div neg zero", "/", 1, math.Copysign(0, -1), "division by zero"},
		{"add overflow", "+", 1e308, 1e308, "not finite"},
		{"sub overflow", "-", -1e308, 1e308, "not finite"},
		{"mul overflow", "*", 1e200, 1e200, "not finite"},
		{"div overflow", "/", 1e308, 1e-100, "not finite"},
	} {
		err := eval(func() float64 { return FloatOp(tc.op, tc.a, tc.b) })
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestIslandValueFloatTable(t *testing.T) {
	a, b := 0.1, 0.2
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{0.1, "0.1"},
		{-0.1, "-0.1"},
		{100, "100"},
		{a + b, "0.30000000000000004"},
		{1e20, "100000000000000000000"},
		{1e21, "1e+21"},
		{math.Nextafter(1e21, 0), "999999999999999900000"},
		{123456789012345680000, "123456789012345680000"},
		{1e-6, "0.000001"},
		{math.Nextafter(1e-6, 0), "9.999999999999997e-7"},
		{1e-7, "1e-7"},
		{-1e-7, "-1e-7"},
		{math.SmallestNonzeroFloat64, "5e-324"},
		{math.Nextafter(math.SmallestNonzeroFloat64, 1), "1e-323"},
		{math.Float64frombits(0x000fffffffffffff), "2.225073858507201e-308"},
		{math.Float64frombits(0x0010000000000000), "2.2250738585072014e-308"},
		{math.MaxFloat64, "1.7976931348623157e+308"},
		{-math.MaxFloat64, "-1.7976931348623157e+308"},
		{9007199254740991, "9007199254740991"},
		{9007199254740992, "9007199254740992"},
		{1.0 / 3.0, "0.3333333333333333"},
	}
	for _, tc := range cases {
		var buf strings.Builder
		if err := IslandValue(&buf, tc.in); err != nil {
			t.Fatalf("IslandValue(%v): %v", tc.in, err)
		}
		if buf.String() != tc.want {
			t.Errorf("IslandValue(%.17g) = %q, want %q", tc.in, buf.String(), tc.want)
		}
		buf.Reset()
		if err := IslandInputValue(&buf, tc.in); err != nil {
			t.Fatalf("IslandInputValue(%v): %v", tc.in, err)
		}
		if buf.String() != tc.want {
			t.Errorf("IslandInputValue(%.17g) = %q, want %q", tc.in, buf.String(), tc.want)
		}
	}
}

func TestCalcArgs(t *testing.T) {
	type item struct {
		Name  string `json:"n"`
		Price float64
		On    bool
	}
	var out strings.Builder
	err := CalcArgs(&out, "\"<&>'</output>\r\n\u2028\x00\U0001F600", []item{{"a", 0.1, true}, {"", 1e21, false}}, []string(nil), []int{}, -5, 1<<53-1)
	const want = ` data-weft-args="[&#34;\&#34;\u003c\u0026\u003e&#39;\u003c/output\u003e\r\n\u2028\u0000😀&#34;,` +
		`[{&#34;On&#34;:true,&#34;Price&#34;:0.1,&#34;n&#34;:&#34;a&#34;},{&#34;On&#34;:false,&#34;Price&#34;:1e+21,&#34;n&#34;:&#34;&#34;}],[],[],-5,9007199254740991]"`
	if err != nil || out.String() != want {
		t.Errorf("got  %s, %v\nwant %s", out.String(), err, want)
	}
	for _, bad := range []any{"a\xff", 1 << 53, math.NaN(), []item{{Price: math.Inf(1)}}} {
		out.Reset()
		if err := CalcArgs(&out, 1, bad); err == nil || out.Len() != 0 || !strings.Contains(err.Error(), "weft:calc: ") {
			t.Errorf("%v: %v, %s", bad, err, out.String())
		}
	}
}

func TestCalcRow(t *testing.T) {
	var out strings.Builder
	list := NewFormRows(&FormRowsSpec{Name: `a"<`}, 1, -1, "")
	if err := CalcRow(&out, list.Row(3)); err != nil || out.String() != ` data-weft-row="a&#34;&lt;.3"` {
		t.Errorf("%s, %v", out.String(), err)
	}
	out.Reset()
	if err := CalcRow(&out, FormRow{}); err != nil || out.String() != ` data-weft-row=""` {
		t.Errorf("without a form: %s, %v", out.String(), err)
	}
}

func TestCalcValue(t *testing.T) {
	type euros float64
	check := func(want string, write func(w io.Writer) error) {
		t.Helper()
		var buf strings.Builder
		if err := write(&buf); err != nil || buf.String() != want {
			t.Errorf("got %q, %v, want %q", buf.String(), err, want)
		}
	}
	check("&lt;b&gt;", func(w io.Writer) error { return CalcValue(w, "<b>") })
	check("true", func(w io.Writer) error { return CalcValue(w, true) })
	check("1e+21", func(w io.Writer) error { return CalcValue(w, euros(1e21)) })
	check("9007199254740991", func(w io.Writer) error { return CalcValue(w, 1<<53-1) })
	check("-9007199254740991", func(w io.Writer) error { return CalcValue(w, int64(1-1<<53)) })
	check("", func(w io.Writer) error { return CalcValue(w, 1<<53) })
	check("", func(w io.Writer) error { return CalcValue(w, -1<<53) })
	check("", func(w io.Writer) error { return CalcValue(w, math.NaN()) })
	check("", func(w io.Writer) error { return CalcValue(w, math.Inf(-1)) })
}

func TestIslandValueFloatMatchesNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping JavaScript String(n) float formatting parity test")
	}

	var values []float64
	addNeighbors := func(v float64, count int) {
		values = append(values, v, -v)
		lo, hi := v, v
		for range count {
			lo = math.Nextafter(lo, math.Inf(-1))
			hi = math.Nextafter(hi, math.Inf(1))
			if !math.IsInf(lo, 0) && !math.IsNaN(lo) {
				values = append(values, lo, -lo)
			}
			if !math.IsInf(hi, 0) && !math.IsNaN(hi) {
				values = append(values, hi, -hi)
			}
		}
	}
	values = append(values, 0, math.Copysign(0, -1))
	for _, border := range []float64{
		1e-7, 1e-6, 1e-5, 0.1, 0.2, 0.3, 1, 100, 1e20, 1e21,
		123456789012345680000, 9007199254740991, 9007199254740992,
		math.SmallestNonzeroFloat64,
		math.Float64frombits(0x000fffffffffffff),
		math.Float64frombits(0x0010000000000000),
		math.MaxFloat64,
	} {
		addNeighbors(border, 10)
	}
	// Powers of 2 across the full binary64 range including subnormals.
	for exp := -1074; exp <= 1023; exp += 7 {
		v := math.Ldexp(1, exp)
		values = append(values, v, -v)
	}
	// Powers of 10.
	for exp := -323; exp <= 308; exp += 3 {
		v := math.Pow10(exp)
		if !math.IsInf(v, 0) {
			values = append(values, v, -v)
		}
	}
	// Subnormals and deterministic random bit patterns (splitmix64).
	state := uint64(0x9e3779b97f4a7c15)
	nextBits := func() uint64 {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		return z ^ (z >> 31)
	}
	for range 500 {
		sub := nextBits() & 0x800fffffffffffff
		values = append(values, math.Float64frombits(sub))
	}
	for len(values) < 4000 {
		bits := nextBits()
		f := math.Float64frombits(bits)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		values = append(values, f)
	}

	var stdin bytes.Buffer
	for _, f := range values {
		fmt.Fprintf(&stdin, "%016x\n", math.Float64bits(f))
	}
	script := `
const fs = require("fs");
const lines = fs.readFileSync(0, "utf8").trim().split("\n");
const buf = new ArrayBuffer(8);
const dv = new DataView(buf);
const out = new Array(lines.length);
for (let i = 0; i < lines.length; i++) {
  dv.setBigUint64(0, BigInt("0x" + lines[i]));
  out[i] = String(dv.getFloat64(0));
}
process.stdout.write(out.join("\n"));
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = &stdin
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node parity script failed: %v\n%s", err, out)
	}
	wantLines := strings.Split(string(out), "\n")
	if len(wantLines) != len(values) {
		t.Fatalf("node returned %d lines, want %d", len(wantLines), len(values))
	}
	for i, f := range values {
		var buf strings.Builder
		if err := IslandValue(&buf, f); err != nil {
			t.Fatalf("IslandValue(%x): %v", math.Float64bits(f), err)
		}
		if buf.String() != wantLines[i] {
			t.Fatalf("mismatch at #%d (bits=0x%016x): Go=%q, Node=%q", i, math.Float64bits(f), buf.String(), wantLines[i])
		}
	}
}
