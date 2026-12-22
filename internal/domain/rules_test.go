package domain

import (
	"math"
	"strings"
	"testing"
)

func TestEvaluate(t *testing.T) {
	vars := map[string]float64{"m0": 25.1034, "m1": 27.1050, "m2": 27.0231, "x": 4}
	for formula, want := range map[string]float64{
		"(m1-m2)/(m1-m0)*100": 4.091726619,
		"-x^2":                -16,
		"2^-1":                0.5,
		"2^3^2":               512,
		"sqrt(x) + log(100)":  4,
		"10-4-3":              3,
		"24/4/2":              3,
		"abs(-x)*ln(1)":       0,
	} {
		got, err := evaluate(formula, vars)
		if err != nil || math.Abs(got-want) > 1e-8 {
			t.Errorf("%s = %v (%v), want %v", formula, got, err, want)
		}
	}
	for _, formula := range []string{"", "x/(x-4)", "sqrt(-1)", "y+1", "(x", "x)", "2x", "sqrt x", strings.Repeat("(", 80), strings.Repeat("-", 9999) + "1", "9^9^9"} {
		if v, err := evaluate(formula, vars); err == nil {
			t.Errorf("%q gave %v instead of an error", formula, v)
		}
	}
}

func TestCheckFormula(t *testing.T) {
	in := []Input{{"a", "A"}, {"b", "B"}}
	if err := checkFormula("a/b", in); err != nil {
		t.Error(err)
	}
	if err := checkFormula("a*2", in); err == nil {
		t.Error("an unused reading was accepted")
	}
}

func TestCalculate(t *testing.T) {
	m := Method{Kind: KindNumber, Decimals: 2, LOQ: 0.05, Formula: "(m1-m2)/(m1-m0)*100", Inputs: []Input{{"m0", "a"}, {"m1", "b"}, {"m2", "c"}}}
	r := Result{Readings: [][]float64{{25.1034, 27.1050, 27.0231}, {24.9871, 26.9903, 26.9079}}}
	if err := calculate(m, &r); err != nil {
		t.Fatal(err)
	}
	if r.Text != "4.10" || math.Abs(r.Spread-0.5288) > 0.001 {
		t.Errorf("got %s, spread %v", r.Text, r.Spread)
	}
	low := Result{Readings: [][]float64{{0.01}}}
	if err := calculate(Method{Decimals: 2, LOQ: 0.05}, &low); err != nil || low.Text != "< 0.05" || !low.Below {
		t.Errorf("got %+v %v", low, err)
	}
	if !meets(Limits{HasMax: true, Max: 0.1}, low, 0.05) || meets(Limits{HasMin: true, Min: 0.05}, low, 0.05) {
		t.Error("a value below the limit of quantification is judged wrongly")
	}
}

func TestRounding(t *testing.T) {
	for _, c := range []struct {
		v    float64
		d    int64
		want float64
	}{{2.675, 2, 2.68}, {-2.675, 2, -2.68}, {5.05, 1, 5.1}, {5.0499, 1, 5}, {0, 2, 0}} {
		if got := roundTo(c.v, c.d); got != c.want {
			t.Errorf("roundTo(%v, %d) = %v, want %v", c.v, c.d, got, c.want)
		}
	}
}

func TestJudge(t *testing.T) {
	for _, c := range []struct {
		z    []float64
		rule string
	}{
		{[]float64{0.5}, ""},
		{[]float64{2.5}, ""},
		{[]float64{-3.1}, "1-3s"},
		{[]float64{2.1, 2.2}, "2-2s"},
		{[]float64{2.1, -2.2}, "R-4s"},
		{[]float64{1.1, 1.2, 1.3, 1.4}, "4-1s"},
		{[]float64{1.1, -1.2, 1.3, 1.4}, ""},
		{[]float64{.1, .2, .1, .3, .1, .2, .1, .4, .1, .2}, "10x"},
	} {
		if got, _ := judge(c.z); !strings.HasPrefix(got, c.rule) || (c.rule == "") != (got == "") {
			t.Errorf("%v gave %q, want %q", c.z, got, c.rule)
		}
	}
}
