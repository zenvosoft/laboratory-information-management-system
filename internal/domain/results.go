package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/platform/fault"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/store"
)

// Entry is what an analyst or an instrument reports for one test.
type Entry struct {
	TestID       int64
	InstrumentID int64
	ReagentID    int64
	Readings     [][]float64 // one row per determination, in the order of Fields
	Pass         bool        // for a check
	Note         string
}

// calculate fills the values of a result.
//
//	value of a determination = formula of the method with its readings
//	mean                     = sum of the values / number of determinations
//	spread                   = (largest - smallest) / |mean| x 100
//	reported value           = mean rounded to the decimals of the method
//	below LOQ                = printed as "< LOQ"
func calculate(m Method, r *Result) error {
	lowest, highest, sum := math.Inf(1), math.Inf(-1), 0.0
	for i, row := range r.Readings {
		v := row[0]
		if m.Formula != "" {
			vars := map[string]float64{}
			for j, in := range m.Inputs {
				vars[in.Name] = row[j]
			}
			var err error
			if v, err = evaluate(m.Formula, vars); err != nil {
				return fault.Invalid("", "Determination %d: %s.", i+1, err.Error())
			}
		}
		if math.Abs(v) > 1e15 {
			return fault.Invalid("", "Determination %d: the result is too large. Check the readings.", i+1)
		}
		r.Values = append(r.Values, v)
		lowest, highest, sum = math.Min(lowest, v), math.Max(highest, v), sum+v
	}
	r.Mean = sum / float64(len(r.Values))
	if r.Mean != 0 {
		r.Spread = (highest - lowest) / math.Abs(r.Mean) * 100
	} else if highest > lowest {
		r.Spread = 100
	}
	r.Value = roundTo(r.Mean, m.Decimals)
	r.Text = fmt.Sprintf("%.*f", int(m.Decimals), r.Value)
	if m.LOQ > 0 && r.Value < m.LOQ {
		r.Below = true
		r.Text = "< " + Number(m.LOQ)
	}
	return nil
}

// meets compares the rounded value with the limits. Limits are included. A
// value below the LOQ meets an upper limit, but never a lower limit above 0.
func meets(l Limits, r Result, loq float64) bool {
	if r.Below {
		return !(l.HasMin && l.Min > 0) && !(l.HasMax && l.Max < loq)
	}
	const slack = 1e-9
	return !(l.HasMin && r.Value < l.Min-slack) && !(l.HasMax && r.Value > l.Max+slack)
}

// canRetest reports whether an investigation allows another determination.
func (r TestRow) canRetest() bool {
	return r.Test.Status == TestOOS && r.Investigation.Open() && r.retests() < int(r.Investigation.Retests)
}

// CanEnter reports whether a result can be entered now.
func (r TestRow) CanEnter() bool {
	return r.Sample.Active() && (r.Test.Status == TestOpen || r.canRetest())
}

// Retesting reports whether the next result is a retest of an investigation.
func (r TestRow) Retesting() bool { return r.canRetest() }

func (r TestRow) retests() int {
	n := 0
	for _, a := range r.Attempts {
		if a.Result.Retest && a.Result.Valid() && a.Result.ID > r.Investigation.ResultID {
			n++
		}
	}
	return n
}

// Outcome tells the analyst what happened to an entry.
type Outcome struct {
	SampleID      int64
	Text          string
	Bad           bool
	Investigation int64
}

// enter saves one result inside a transaction.
func (s *Service) enter(tx *store.Tx, actor string, e Entry) (Outcome, error) {
	var out Outcome
	t, err := s.tests.Get(tx, e.TestID)
	if err != nil {
		return out, err
	}
	out.SampleID = t.SampleID
	x, err := s.working(tx, t.SampleID)
	if err != nil {
		return out, err
	}
	row, err := s.testRow(tx, t)
	if err != nil {
		return out, err
	}
	m := row.Method
	label := x.Number() + " " + m.Code
	if !row.CanEnter() {
		if t.Status == TestOOS {
			return out, fault.Invalid("", "%s is out of specification. Another determination needs an order in %s.", label, row.Investigation.Number())
		}
		return out, fault.Invalid("", "%s already has a result.", label)
	}
	retest := row.canRetest()
	if retest && row.Current.Result.By == actor {
		return out, fault.Denied("You did the first determination of %s, so another analyst must do the retest.", label)
	}
	if m.InstrumentType != "" {
		i, err := s.instruments.Get(tx, e.InstrumentID)
		switch {
		case err != nil || !i.Active || !same(i.Type, m.InstrumentType):
			return out, fault.Invalid("instrument_id", "%s: choose an active instrument of the type %s.", label, m.InstrumentType)
		case i.Late():
			return out, fault.Invalid("instrument_id", "The calibration of %s has expired. It cannot be used.", i.Code)
		}
		if why := s.controlBar(tx, m, i); why != "" {
			return out, fault.Invalid("instrument_id", "%s", why)
		}
	} else {
		e.InstrumentID = 0
	}
	if m.NeedsReagent {
		r, err := s.reagents.Get(tx, e.ReagentID)
		switch {
		case err != nil || !r.Active:
			return out, fault.Invalid("reagent_id", "%s: choose the reagent lot.", label)
		case r.Late():
			return out, fault.Invalid("reagent_id", "%s has expired. It cannot be used.", r.Label())
		}
	} else {
		e.ReagentID = 0
	}
	res := Result{TestID: t.ID, Attempt: len(row.Attempts) + 1, Retest: retest, InstrumentID: e.InstrumentID, ReagentID: e.ReagentID, MethodName: m.Name, Reference: m.Reference, MethodRevision: m.Revision, Note: e.Note, By: actor}
	if m.Numeric() {
		if len(e.Readings) != int(m.Replicates) {
			return out, fault.Invalid("", "%s needs %d determinations, not %d.", label, m.Replicates, len(e.Readings))
		}
		for _, r := range e.Readings {
			if len(r) != len(m.Fields()) {
				return out, fault.Invalid("", "%s: a reading is missing.", label)
			}
		}
		res.Readings, res.Formula, res.Inputs = e.Readings, m.Formula, m.Inputs
		if err := calculate(m, &res); err != nil {
			return out, err
		}
		res.Pass = meets(t.Limits, res, m.LOQ)
		if m.MaxSpread > 0 && len(res.Values) > 1 && res.Spread > m.MaxSpread+1e-9 {
			res.VoidedBy = "program"
			res.VoidReason = fmt.Sprintf("The determinations differ by %s %%, more than %s %%.", Number(roundTo(res.Spread, 2)), Number(m.MaxSpread))
		}
	} else {
		res.Pass, res.Text = e.Pass, "Conforms"
		if !e.Pass {
			res.Text = "Does not conform"
		}
	}
	if !res.Pass && res.Note == "" && !m.Numeric() {
		return out, fault.Invalid("note", "Describe what does not conform.")
	}
	if err := s.results.Insert(tx, &res); err != nil {
		return out, err
	}
	detail := fmt.Sprintf("%s: %s %s", m.Code, res.Text, m.Unit)
	switch {
	case !res.Valid():
		out.Bad, out.Text = true, "Saved, but not valid. "+res.VoidReason+" Repeat the test."
		detail += ". Not valid: " + res.VoidReason
	case retest:
		out.Text = "Retest saved. The investigation decides which result counts."
		detail += ", retest"
	case !res.Pass:
		t.Status, t.ResultID = TestOOS, res.ID
		inv := Investigation{SampleID: x.ID, TestID: t.ID, ResultID: res.ID}
		if err := s.investigations.Insert(tx, &inv); err != nil {
			return out, err
		}
		out.Bad, out.Investigation = true, inv.ID
		out.Text = fmt.Sprintf("%s %s is out of specification (%s). %s was opened. Keep the solutions and the sample.", res.Text, m.Unit, t.Limits.Text(), inv.Number())
		detail += ", out of specification, " + inv.Number()
	default:
		t.Status, t.ResultID = TestEntered, res.ID
		out.Text = "Result saved: " + strings.TrimSpace(res.Text+" "+m.Unit) + "."
	}
	if err := s.tests.Update(tx, &t); err != nil {
		return out, err
	}
	if err := s.advance(tx, x); err != nil {
		return out, err
	}
	return out, s.log.Add(tx, actor, "entered result", "sample", x.ID, detail)
}

// Enter saves the result of one test.
func (s *Service) Enter(actor string, e Entry) (Outcome, error) {
	var out Outcome
	err := s.db.Update(func(tx *store.Tx) error {
		var err error
		out, err = s.enter(tx, actor, e)
		return err
	})
	return out, err
}

// FileRow is one determination in an instrument file.
type FileRow struct {
	Row        int
	Sample     string
	Method     string
	Instrument string
	Reagent    string // lot
	Values     map[string]string
}

// ParseNumber reads a number and accepts a decimal comma.
func ParseNumber(t string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(t), ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ImportResults saves the results of an instrument file. Rows with the same
// sample and method are determinations of one result. Nothing is saved when
// any row is wrong.
func (s *Service) ImportResults(actor string, rows []FileRow) ([]Outcome, error) {
	if len(rows) == 0 {
		return nil, fault.Invalid("file", "The file has no results.")
	}
	var out []Outcome
	err := s.db.Update(func(tx *store.Tx) error {
		type group struct {
			entry Entry
			row   int
		}
		groups := map[int64]*group{}
		var order []int64
		for _, r := range rows {
			x, ok := s.samples.First(tx, func(x Sample) bool { return same(x.Number(), r.Sample) })
			if !ok {
				return fault.Invalid("file", "Line %d: sample %q does not exist.", r.Row, r.Sample)
			}
			m, ok := s.methods.First(tx, func(m Method) bool { return same(m.Code, r.Method) })
			if !ok || !m.Numeric() {
				return fault.Invalid("file", "Line %d: %q is not a method with a number.", r.Row, r.Method)
			}
			t, ok := s.tests.First(tx, func(t Test) bool { return t.SampleID == x.ID && t.MethodID == m.ID })
			if !ok {
				return fault.Invalid("file", "Line %d: %s is not ordered for %s.", r.Row, m.Code, x.Number())
			}
			g := groups[t.ID]
			if g == nil {
				g = &group{entry: Entry{TestID: t.ID, Note: "Imported"}, row: r.Row}
				if i, ok := s.instruments.First(tx, func(i Instrument) bool { return same(i.Code, r.Instrument) }); ok {
					g.entry.InstrumentID = i.ID
				}
				if a, ok := s.reagents.First(tx, func(a Reagent) bool { return same(a.Lot, r.Reagent) && a.Active }); ok {
					g.entry.ReagentID = a.ID
				}
				groups[t.ID] = g
				order = append(order, t.ID)
			}
			var row []float64
			for _, in := range m.Fields() {
				v, ok := ParseNumber(r.Values[in.Name])
				if !ok {
					return fault.Invalid("file", "Line %d: column %s has no number.", r.Row, in.Name)
				}
				row = append(row, v)
			}
			g.entry.Readings = append(g.entry.Readings, row)
		}
		for _, id := range order {
			o, err := s.enter(tx, actor, groups[id].entry)
			if err != nil {
				if e, ok := fault.As(err); ok {
					return fault.Invalid("file", "Line %d: %s", groups[id].row, e.Message)
				}
				return err
			}
			out = append(out, o)
		}
		return nil
	})
	return out, err
}

// ByNumbers finds the test of a method on a sample, for the API.
func (s *Service) ByNumbers(sample, method string) (Test, Method, error) {
	var t Test
	var m Method
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.samples.First(tx, func(x Sample) bool { return same(x.Number(), sample) })
		if !ok {
			return store.ErrNotFound
		}
		if m, ok = s.methods.First(tx, func(m Method) bool { return same(m.Code, method) }); !ok {
			return fault.Invalid("method", "Method %s does not exist.", method)
		}
		if t, ok = s.tests.First(tx, func(t Test) bool { return t.SampleID == x.ID && t.MethodID == m.ID }); !ok {
			return fault.Invalid("method", "%s is not ordered for %s.", m.Code, x.Number())
		}
		return nil
	})
	return t, m, err
}

// TestDetail loads one test.
func (s *Service) TestDetail(id int64) (TestRow, error) {
	var r TestRow
	err := s.db.View(func(tx *store.Tx) error {
		t, err := s.tests.Get(tx, id)
		if err != nil {
			return err
		}
		r, err = s.testRow(tx, t)
		return err
	})
	return r, err
}

// Accept confirms a result after a check by a second person.
func (s *Service) Accept(actor string, id int64) (int64, error) {
	var sampleID int64
	err := s.db.Update(func(tx *store.Tx) error {
		t, err := s.tests.Get(tx, id)
		if err != nil {
			return err
		}
		sampleID = t.SampleID
		x, err := s.working(tx, sampleID)
		if err != nil {
			return err
		}
		return s.accept(tx, actor, x, t)
	})
	return sampleID, err
}

func (s *Service) accept(tx *store.Tx, actor string, x Sample, t Test) error {
	if t.Status != TestEntered {
		return fault.Invalid("", "This test has no result that waits for a check.")
	}
	r, err := s.results.Get(tx, t.ResultID)
	if err != nil {
		return err
	}
	if r.By == actor {
		return fault.Denied("You entered this result, so another person must check it.")
	}
	m, err := s.methods.Get(tx, t.MethodID)
	if err != nil {
		return err
	}
	t.Status, t.AcceptedBy, t.AcceptedAt = TestAccepted, actor, time.Now().UTC()
	if err := s.tests.Update(tx, &t); err != nil {
		return err
	}
	if err := s.advance(tx, x); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "checked result", "sample", x.ID, m.Code+": "+r.Text)
}

// AcceptAll checks every waiting result of a sample that somebody else
// entered. It returns how many were accepted.
func (s *Service) AcceptAll(actor string, sampleID int64) (int, error) {
	n := 0
	err := s.db.Update(func(tx *store.Tx) error {
		x, err := s.working(tx, sampleID)
		if err != nil {
			return err
		}
		for _, t := range s.tests.List(tx, func(t Test) bool { return t.SampleID == sampleID && t.Status == TestEntered }) {
			r, err := s.results.Get(tx, t.ResultID)
			if err != nil {
				return err
			}
			if r.By == actor {
				continue
			}
			if x, err = s.samples.Get(tx, sampleID); err != nil { // accept can change its state
				return err
			}
			if err := s.accept(tx, actor, x, t); err != nil {
				return err
			}
			n++
		}
		if n == 0 {
			return fault.Invalid("", "No result waits for a check by you. Another person must check your own results.")
		}
		return nil
	})
	return n, err
}

// Return voids a result inside its limits because the check found a mistake.
// A result out of specification can only be voided by its investigation.
func (s *Service) Return(actor string, id int64, reason string) (int64, error) {
	var sampleID int64
	err := s.db.Update(func(tx *store.Tx) error {
		t, err := s.tests.Get(tx, id)
		if err != nil {
			return err
		}
		sampleID = t.SampleID
		x, err := s.working(tx, sampleID)
		if err != nil {
			return err
		}
		if t.Status != TestEntered && t.Status != TestAccepted {
			return fault.Invalid("", "This test has no result that can be returned.")
		}
		r, err := s.results.Get(tx, t.ResultID)
		if err != nil {
			return err
		}
		if !r.Pass {
			return fault.Invalid("", "This result was confirmed as out of specification and stays.")
		}
		r.VoidedBy, r.VoidReason = actor, reason
		if err := s.results.Update(tx, &r); err != nil {
			return err
		}
		t.Status, t.ResultID, t.AcceptedBy, t.AcceptedAt = TestOpen, 0, "", time.Time{}
		if err := s.tests.Update(tx, &t); err != nil {
			return err
		}
		if err := s.advance(tx, x); err != nil {
			return err
		}
		m, err := s.methods.Get(tx, t.MethodID)
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, "returned result", "sample", sampleID, m.Code+" "+r.Text+": "+reason)
	})
	return sampleID, err
}

// openInvestigation loads an investigation without a decision. The analyst of
// the result cannot lead it.
func (s *Service) openInvestigation(tx *store.Tx, actor string, id int64) (Investigation, Test, Result, error) {
	var t Test
	var r Result
	inv, err := s.investigations.Get(tx, id)
	if err != nil {
		return inv, t, r, err
	}
	if !inv.Open() {
		return inv, t, r, fault.Invalid("", "%s is already decided.", inv.Number())
	}
	if t, err = s.tests.Get(tx, inv.TestID); err != nil {
		return inv, t, r, err
	}
	if r, err = s.results.Get(tx, inv.ResultID); err != nil {
		return inv, t, r, err
	}
	if r.By == actor {
		err = fault.Denied("You entered this result, so another laboratory manager must investigate it.")
	}
	return inv, t, r, err
}

// Investigate records findings and can order retests by another analyst. The
// first result stays valid until the decision.
func (s *Service) Investigate(actor string, id int64, findings string, retests int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		inv, t, _, err := s.openInvestigation(tx, actor, id)
		if err != nil {
			return err
		}
		row, err := s.testRow(tx, t)
		if err != nil {
			return err
		}
		if int(retests) < row.retests() {
			return fault.Invalid("retests", "%d retests were already done.", row.retests())
		}
		detail := findings
		if retests != inv.Retests {
			detail += fmt.Sprintf(" Retests ordered: %d.", retests)
			inv.RetestBy = actor
		}
		inv.Findings, inv.Retests = findings, retests
		if err := s.investigations.Update(tx, &inv); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "investigated", "investigation", id, detail)
	})
}

// Decide closes an investigation. A laboratory error voids the first result:
// the last retest takes its place, or the test starts again when none was
// ordered. Otherwise the result is confirmed and the sample fails.
func (s *Service) Decide(actor string, id int64, labError bool, cause string) error {
	return s.db.Update(func(tx *store.Tx) error {
		inv, t, r, err := s.openInvestigation(tx, actor, id)
		if err != nil {
			return err
		}
		row, err := s.testRow(tx, t)
		if err != nil {
			return err
		}
		if inv.Findings == "" {
			return fault.Invalid("", "Record what was checked before you decide.")
		}
		if row.canRetest() {
			return fault.Invalid("", "%d of %d ordered retests are done. Finish them before you decide.", row.retests(), inv.Retests)
		}
		if labError {
			var last Result
			for _, a := range row.Attempts {
				if a.Result.Retest && a.Result.Valid() && a.Result.ID > inv.ResultID {
					if !a.Result.Pass {
						return fault.Invalid("", "A retest is out of specification as well (%s), so the result is confirmed.", a.Result.Text)
					}
					last = a.Result
				}
			}
			r.VoidedBy, r.VoidReason = actor, inv.Number()+": "+cause
			if err := s.results.Update(tx, &r); err != nil {
				return err
			}
			inv.Decision = DecisionError
			t.Status, t.ResultID = TestOpen, 0
			if last.ID != 0 {
				t.Status, t.ResultID = TestEntered, last.ID
			}
		} else {
			inv.Decision = DecisionConfirmed
			t.Status, t.AcceptedBy, t.AcceptedAt = TestAccepted, actor, time.Now().UTC()
		}
		inv.Cause, inv.DecidedBy, inv.DecidedAt = cause, actor, time.Now().UTC()
		if err := s.investigations.Update(tx, &inv); err != nil {
			return err
		}
		if err := s.tests.Update(tx, &t); err != nil {
			return err
		}
		x, err := s.samples.Get(tx, inv.SampleID)
		if err != nil {
			return err
		}
		if err := s.advance(tx, x); err != nil {
			return err
		}
		if err := s.log.Add(tx, actor, "decided", "investigation", id, inv.Decision+": "+cause); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "decided "+inv.Number(), "sample", inv.SampleID, inv.Decision+": "+cause)
	})
}
