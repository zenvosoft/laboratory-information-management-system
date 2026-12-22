// Package domain holds samples, methods, results and investigations, and the
// rules of the laboratory. It knows nothing about HTTP.
package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/platform/store"
)

// Kinds of result.
const (
	KindNumber = "number" // measured or calculated
	KindCheck  = "check"  // meets the description or not
)

// Input is a reading that the formula of a method uses.
type Input struct {
	Name  string `json:"name"`  // variable, e.g. m1
	Label string `json:"label"` // e.g. Weight wet, g
}

// Method is an analysis.
type Method struct {
	store.Meta
	Code           string  `json:"code"`
	Name           string  `json:"name"`
	Reference      string  `json:"reference"` // standard or internal procedure
	Kind           string  `json:"kind"`
	Unit           string  `json:"unit"`
	Inputs         []Input `json:"inputs"`     // empty: the value itself is entered
	Formula        string  `json:"formula"`    // of the inputs
	Decimals       int64   `json:"decimals"`   // of the reported value
	LOQ            float64 `json:"loq"`        // limit of quantification, 0 = none
	Replicates     int64   `json:"replicates"` // determinations per result
	MaxSpread      float64 `json:"max_spread"` // (max - min) / mean in %, 0 = not checked
	Hours          int64   `json:"hours"`      // turnaround
	InstrumentType string  `json:"instrument_type"`
	NeedsReagent   bool    `json:"needs_reagent"`
	ControlHours   int64   `json:"control_hours"` // a passed control not older than this, 0 = none
	Revision       int     `json:"revision"`
	Active         bool    `json:"active"`
}

// Label is the code and name together.
func (m Method) Label() string { return m.Code + " " + m.Name }

// Numeric reports whether the result is a number.
func (m Method) Numeric() bool { return m.Kind == KindNumber }

// Fields returns the readings to enter for one determination.
func (m Method) Fields() []Input {
	if len(m.Inputs) > 0 {
		return m.Inputs
	}
	return []Input{{Name: "value", Label: strings.TrimSuffix("Value, "+m.Unit, ", ")}}
}

// InputText is the readings as they are typed in the method form.
func (m Method) InputText() string {
	lines := make([]string, 0, len(m.Inputs))
	for _, i := range m.Inputs {
		lines = append(lines, i.Name+" = "+i.Label)
	}
	return strings.Join(lines, "\n")
}

// Instrument is a measuring device.
type Instrument struct {
	store.Meta
	Code   string    `json:"code"`
	Name   string    `json:"name"`
	Type   string    `json:"type"`
	DueAt  time.Time `json:"due_at"` // last valid calibration day
	Active bool      `json:"active"`
	Note   string    `json:"note"`
}

// Label is the code and name together.
func (i Instrument) Label() string {
	if i.ID == 0 {
		return ""
	}
	return i.Code + " " + i.Name
}

// Late reports whether the calibration has expired.
func (i Instrument) Late() bool { return dayOver(i.DueAt) }

// Reagent is one lot of a reagent or standard.
type Reagent struct {
	store.Meta
	Name    string    `json:"name"`
	Lot     string    `json:"lot"`
	Expires time.Time `json:"expires"` // last day it may be used
	Active  bool      `json:"active"`
	Note    string    `json:"note"`
}

// Label is the name and lot together.
func (r Reagent) Label() string {
	if r.ID == 0 {
		return ""
	}
	return r.Name + ", lot " + r.Lot
}

// Late reports whether the reagent has expired.
func (r Reagent) Late() bool { return dayOver(r.Expires) }

func dayOver(last time.Time) bool {
	return !last.IsZero() && !time.Now().Before(last.Local().AddDate(0, 0, 1))
}

// Product is a material or product that is tested against a specification.
type Product struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Label is the code and name together.
func (p Product) Label() string {
	if p.ID == 0 {
		return ""
	}
	return p.Code + " " + p.Name
}

// Specification states.
const (
	SpecDraft      = "draft"
	SpecReleased   = "released"
	SpecSuperseded = "superseded"
)

// Spec is one revision of the specification of a product.
type Spec struct {
	store.Meta
	ProductID  int64     `json:"product_id"`
	Rev        int       `json:"rev"`
	Status     string    `json:"status"`
	Change     string    `json:"change"`
	Editors    []string  `json:"editors"`
	ReleasedBy string    `json:"released_by"`
	ReleasedAt time.Time `json:"released_at"`
}

// Limits is what a result has to meet.
type Limits struct {
	HasMin bool    `json:"has_min"`
	Min    float64 `json:"min"`
	HasMax bool    `json:"has_max"`
	Max    float64 `json:"max"`
	Expect string  `json:"expect"` // for a check: what is accepted
}

// Text prints the limits.
func (l Limits) Text() string {
	switch {
	case l.Expect != "":
		return l.Expect
	case l.HasMin && l.HasMax:
		return Number(l.Min) + " to " + Number(l.Max)
	case l.HasMin:
		return "at least " + Number(l.Min)
	case l.HasMax:
		return "at most " + Number(l.Max)
	}
	return "report"
}

// SpecLine is one test of a specification.
type SpecLine struct {
	store.Meta
	SpecID   int64  `json:"spec_id"`
	MethodID int64  `json:"method_id"`
	Limits   Limits `json:"limits"`
}

// Sample states.
//
//	expected -> received -> testing -> review -> reported -> (reopened) review
//	expected, received, testing -> cancelled
const (
	SampleExpected  = "expected"
	SampleReceived  = "received"
	SampleTesting   = "testing"
	SampleReview    = "review"
	SampleReported  = "reported"
	SampleCancelled = "cancelled"
)

// SampleStates lists them in order.
var SampleStates = []string{SampleExpected, SampleReceived, SampleTesting, SampleReview, SampleReported, SampleCancelled}

// StateLabel is the wording shown to people.
func StateLabel(s string) string {
	switch s {
	case SampleExpected:
		return "Not received"
	case SampleReceived:
		return "Received"
	case SampleTesting:
		return "In testing"
	case SampleReview:
		return "To review"
	case SampleReported:
		return "Reported"
	case SampleCancelled:
		return "Cancelled"
	}
	return s
}

// SampleTypes are the reasons for taking a sample.
var SampleTypes = []string{"Raw material", "In process", "Finished product", "Stability", "Water or environment", "Complaint", "Other"}

// Verdicts of a reported sample.
const (
	VerdictConforms   = "conforms"
	VerdictFails      = "fails"
	VerdictIncomplete = "incomplete" // everything tested conforms, but a test was left out
)

// VerdictLabel is the wording shown to people.
func VerdictLabel(v string) string {
	switch v {
	case VerdictConforms:
		return "Conforms"
	case VerdictFails:
		return "Does not conform"
	case VerdictIncomplete:
		return "Incomplete"
	}
	return v
}

// Sample is one container with material to test.
type Sample struct {
	store.Meta
	ProductID    int64     `json:"product_id"` // 0 = no specification
	SpecID       int64     `json:"spec_id"`
	Type         string    `json:"type"`
	Description  string    `json:"description"`
	Lot          string    `json:"lot"`
	Point        string    `json:"point"`     // sampling point
	Reference    string    `json:"reference"` // order, complaint or customer
	Urgent       bool      `json:"urgent"`
	TakenAt      time.Time `json:"taken_at"`
	TakenBy      string    `json:"taken_by"`
	ReceivedAt   time.Time `json:"received_at"`
	ReceivedBy   string    `json:"received_by"`
	Condition    string    `json:"condition"`
	DueAt        time.Time `json:"due_at"`
	Location     string    `json:"location"`
	Status       string    `json:"status"`
	Verdict      string    `json:"verdict"`
	ReportedBy   string    `json:"reported_by"`
	ReportedAt   time.Time `json:"reported_at"`
	Comment      string    `json:"comment"`
	CertRev      int       `json:"cert_rev"` // 1 = first certificate
	RetainUntil  time.Time `json:"retain_until"`
	DisposedBy   string    `json:"disposed_by"`
	DisposedAt   time.Time `json:"disposed_at"`
	CancelReason string    `json:"cancel_reason"`
}

// Number is the sample number on the label.
func (s Sample) Number() string { return fmt.Sprintf("S%06d", s.ID) }

// StateText is the readable state.
func (s Sample) StateText() string { return StateLabel(s.Status) }

// VerdictText is the readable verdict.
func (s Sample) VerdictText() string { return VerdictLabel(s.Verdict) }

// Active reports whether the laboratory still works on the sample.
func (s Sample) Active() bool {
	return s.Status == SampleReceived || s.Status == SampleTesting || s.Status == SampleReview
}

// Overdue reports whether the promised time has passed without a report.
func (s Sample) Overdue() bool { return s.Active() && time.Now().After(s.DueAt) }

// Test states.
const (
	TestOpen     = "open"
	TestEntered  = "entered"  // a result waits for a second person
	TestOOS      = "oos"      // out of specification, under investigation
	TestAccepted = "accepted" // checked by a second person
	TestSkipped  = "skipped"  // left out with a reason
)

// Test is one method on one sample with the limits that applied when the
// sample was registered.
type Test struct {
	store.Meta
	SampleID   int64     `json:"sample_id"`
	MethodID   int64     `json:"method_id"`
	Limits     Limits    `json:"limits"`
	Extra      bool      `json:"extra"` // added by hand, not in the specification
	Status     string    `json:"status"`
	ResultID   int64     `json:"result_id"` // the result that counts
	AssignedTo string    `json:"assigned_to"`
	AcceptedBy string    `json:"accepted_by"`
	AcceptedAt time.Time `json:"accepted_at"`
	SkipReason string    `json:"skip_reason"`
}

// Result is one attempt at a test. Results are never deleted.
type Result struct {
	store.Meta
	TestID         int64       `json:"test_id"`
	Attempt        int         `json:"attempt"`
	Retest         bool        `json:"retest"`   // ordered by an investigation
	Readings       [][]float64 `json:"readings"` // one row per determination
	Values         []float64   `json:"values"`   // calculated from the readings
	Mean           float64     `json:"mean"`
	Spread         float64     `json:"spread"` // %
	Value          float64     `json:"value"`  // rounded, as reported
	Text           string      `json:"text"`   // as printed
	Below          bool        `json:"below"`  // below the limit of quantification
	Pass           bool        `json:"pass"`
	InstrumentID   int64       `json:"instrument_id"`
	ReagentID      int64       `json:"reagent_id"`
	MethodName     string      `json:"method_name"` // as they were when the result was entered
	Reference      string      `json:"reference"`
	MethodRevision int         `json:"method_revision"`
	Formula        string      `json:"formula"`
	Inputs         []Input     `json:"inputs"`
	Note           string      `json:"note"`
	By             string      `json:"by"`
	VoidedBy       string      `json:"voided_by"`
	VoidReason     string      `json:"void_reason"`
}

// Valid reports whether the attempt was not voided.
func (r Result) Valid() bool { return r.VoidedBy == "" }

// ReadingText lists the readings of every determination.
func (r Result) ReadingText() []string {
	var out []string
	for i, row := range r.Readings {
		var parts []string
		for j, v := range row {
			name := "value"
			if j < len(r.Inputs) {
				name = r.Inputs[j].Name
			}
			parts = append(parts, name+" "+Number(v))
		}
		line := strings.Join(parts, ", ")
		if len(r.Inputs) > 0 && i < len(r.Values) {
			line += " = " + Number(sig(r.Values[i]))
		}
		out = append(out, line)
	}
	return out
}

// Investigation decisions.
const (
	DecisionError     = "laboratory error"
	DecisionConfirmed = "confirmed"
)

// Investigation is opened for every result outside its limits.
type Investigation struct {
	store.Meta
	SampleID  int64     `json:"sample_id"`
	TestID    int64     `json:"test_id"`
	ResultID  int64     `json:"result_id"`
	Findings  string    `json:"findings"`
	Retests   int64     `json:"retests"` // authorised, by another analyst
	RetestBy  string    `json:"retest_by"`
	Decision  string    `json:"decision"`
	Cause     string    `json:"cause"`
	DecidedBy string    `json:"decided_by"`
	DecidedAt time.Time `json:"decided_at"`
}

// Number is the investigation number.
func (i Investigation) Number() string { return fmt.Sprintf("OOS-%06d", i.ID) }

// Open reports whether a decision is still missing.
func (i Investigation) Open() bool { return i.Decision == "" }

// Control is a control material with its target for one method.
type Control struct {
	store.Meta
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Lot      string  `json:"lot"`
	MethodID int64   `json:"method_id"`
	Target   float64 `json:"target"`
	SD       float64 `json:"sd"`
	Active   bool    `json:"active"`
}

// Label is the code, name and lot together.
func (c Control) Label() string { return c.Code + " " + c.Name + ", lot " + c.Lot }

// ControlRun is one measurement of a control material.
type ControlRun struct {
	store.Meta
	ControlID    int64   `json:"control_id"`
	InstrumentID int64   `json:"instrument_id"`
	Value        float64 `json:"value"`
	Z            float64 `json:"z"`        // (value - target) / standard deviation
	Rejected     string  `json:"rejected"` // the rule that was broken
	Warning      bool    `json:"warning"`  // beyond 2 standard deviations
	By           string  `json:"by"`
	Action       string  `json:"action"` // what was done after a rejection
	ActionBy     string  `json:"action_by"`
}

// ZText prints the z-score with its sign.
func (r ControlRun) ZText() string { return fmt.Sprintf("%+.2f", r.Z) }

// Settings are the rules of the laboratory. There is one record.
type Settings struct {
	store.Meta
	Laboratory  string `json:"laboratory"`
	Address     string `json:"address"`
	UrgentHours int64  `json:"urgent_hours"`
	RetainDays  int64  `json:"retain_days"`
	Footer      string `json:"footer"` // on the certificate
}

func defaults() Settings {
	return Settings{UrgentHours: 8, RetainDays: 180, Footer: "The results apply only to the sample that was tested."}
}

// Number prints a value without needless zeros.
func Number(v float64) string {
	r := math.Round(v*1e9) / 1e9
	if math.IsInf(r, 0) || math.IsNaN(r) {
		r = v
	}
	return strconv.FormatFloat(r+0, 'f', -1, 64)
}

// sig keeps six significant digits for the display of intermediate values.
func sig(v float64) float64 {
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 6, 64), 64)
	if err != nil {
		return v
	}
	return r
}

// roundTo rounds half away from zero. The small allowance absorbs binary
// noise, so that 2.675 with two decimals gives 2.68.
func roundTo(v float64, decimals int64) float64 {
	p := math.Pow(10, float64(decimals))
	r := math.Floor(math.Abs(v)*p+0.5+1e-7) / p
	if v < 0 {
		r = -r
	}
	return r + 0
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
