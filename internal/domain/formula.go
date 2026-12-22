package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// evaluate calculates a formula such as (m1-m2)/(m1-m0)*100. It knows numbers,
// variables, + - * / ^, brackets and the functions sqrt, ln, log and abs.
func evaluate(formula string, vars map[string]float64) (float64, error) {
	p := &parser{text: formula, vars: vars}
	v, err := p.sum()
	if err != nil {
		return 0, err
	}
	if p.space(); p.at < len(p.text) {
		return 0, fmt.Errorf("unexpected %q at position %d", p.text[p.at:p.at+1], p.at+1)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("the result is not a number, check for a division by zero")
	}
	return v, nil
}

type parser struct {
	text  string
	at    int
	depth int
	vars  map[string]float64
}

func (p *parser) space() {
	for p.at < len(p.text) && (p.text[p.at] == ' ' || p.text[p.at] == '\t') {
		p.at++
	}
}

func (p *parser) take(c byte) bool {
	p.space()
	if p.at < len(p.text) && p.text[p.at] == c {
		p.at++
		return true
	}
	return false
}

func (p *parser) sum() (float64, error) {
	if p.depth++; p.depth > 50 {
		return 0, fmt.Errorf("too many brackets")
	}
	defer func() { p.depth-- }()
	v, err := p.product()
	for err == nil {
		var w float64
		switch {
		case p.take('+'):
			w, err = p.product()
			v += w
		case p.take('-'):
			w, err = p.product()
			v -= w
		default:
			return v, nil
		}
	}
	return 0, err
}

func (p *parser) product() (float64, error) {
	v, err := p.unary()
	for err == nil {
		var w float64
		switch {
		case p.take('*'):
			w, err = p.unary()
			v *= w
		case p.take('/'):
			if w, err = p.unary(); err == nil && w == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			v /= w
		default:
			return v, nil
		}
	}
	return 0, err
}

// unary binds weaker than ^, so -2^2 is -4.
func (p *parser) unary() (float64, error) {
	if p.take('-') {
		if p.depth++; p.depth > 50 {
			return 0, fmt.Errorf("too many signs")
		}
		defer func() { p.depth-- }()
		v, err := p.unary()
		return -v, err
	}
	v, err := p.atom()
	if err == nil && p.take('^') {
		if p.depth++; p.depth > 50 {
			return 0, fmt.Errorf("too many powers")
		}
		defer func() { p.depth-- }()
		var w float64
		w, err = p.unary()
		v = math.Pow(v, w)
	}
	return v, err
}

func letter(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func digit(c byte) bool  { return c >= '0' && c <= '9' }

func (p *parser) atom() (float64, error) {
	if p.take('(') {
		v, err := p.sum()
		if err == nil && !p.take(')') {
			err = fmt.Errorf("a closing bracket is missing")
		}
		return v, err
	}
	p.space()
	start := p.at
	for p.at < len(p.text) && (digit(p.text[p.at]) || p.text[p.at] == '.') {
		p.at++
	}
	if p.at > start {
		v, err := strconv.ParseFloat(p.text[start:p.at], 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not a number", p.text[start:p.at])
		}
		return v, nil
	}
	for p.at < len(p.text) && (letter(p.text[p.at]) || p.at > start && digit(p.text[p.at])) {
		p.at++
	}
	name := p.text[start:p.at]
	if name == "" {
		return 0, fmt.Errorf("a number or a reading is missing at position %d", start+1)
	}
	if f, ok := functions[name]; ok {
		if !p.take('(') {
			return 0, fmt.Errorf("%s needs brackets", name)
		}
		v, err := p.sum()
		if err != nil {
			return 0, err
		}
		if !p.take(')') {
			return 0, fmt.Errorf("a closing bracket is missing")
		}
		return f(v), nil
	}
	v, ok := p.vars[name]
	if !ok {
		return 0, fmt.Errorf("the reading %q is not defined", name)
	}
	return v, nil
}

var functions = map[string]func(float64) float64{"sqrt": math.Sqrt, "ln": math.Log, "log": math.Log10, "abs": math.Abs}

// ParseInputs reads lines such as "m1 = Weight wet, g".
func ParseInputs(text string) ([]Input, error) {
	var out []Input
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, label, ok := strings.Cut(line, "=")
		name, label = strings.TrimSpace(name), strings.TrimSpace(label)
		if !ok || label == "" {
			return nil, fmt.Errorf("write each reading as name = description, for example m1 = Weight wet, g")
		}
		for i := 0; i < len(name); i++ {
			if !letter(name[i]) && (i == 0 || !digit(name[i])) {
				return nil, fmt.Errorf("the name %q may have letters, digits and _ only, and starts with a letter", name)
			}
		}
		if name == "" || len(name) > 20 || len([]rune(label)) > 60 {
			return nil, fmt.Errorf("a reading needs a name of 1 to 20 and a description of at most 60 characters")
		}
		if _, taken := functions[name]; taken {
			return nil, fmt.Errorf("%s is the name of a function", name)
		}
		for _, x := range out {
			if x.Name == name {
				return nil, fmt.Errorf("the reading %s is there twice", name)
			}
		}
		if out = append(out, Input{name, label}); len(out) > 12 {
			return nil, fmt.Errorf("a method can have 12 readings")
		}
	}
	return out, nil
}

// checkFormula tries a formula with different numbers, because a single set
// could hit a division by zero by chance.
func checkFormula(formula string, inputs []Input) error {
	var last error
	for try := 1; try <= 3; try++ {
		vars := map[string]float64{}
		for i, in := range inputs {
			vars[in.Name] = float64((i+1)*(i+2)*try) + 0.37
		}
		if _, last = evaluate(formula, vars); last == nil {
			break
		}
	}
	if last != nil {
		return last
	}
	for _, in := range inputs {
		vars := map[string]float64{}
		for _, other := range inputs {
			if other.Name != in.Name {
				vars[other.Name] = 1.37
			}
		}
		if _, err := evaluate(formula, vars); err == nil {
			return fmt.Errorf("the reading %s is not used in the formula", in.Name)
		}
	}
	return nil
}
