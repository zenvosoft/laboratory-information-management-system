package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/platform/audit"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/fault"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/store"
)

// Register adds a sample with the tests of the released specification. With
// extra methods or without a product the tests have no limits.
func (s *Service) Register(actor string, x Sample, extra []int64, received bool) (int64, error) {
	now := time.Now()
	if x.TakenAt.After(now.Add(5 * time.Minute)) {
		return 0, fault.Invalid("taken_at", "The sample cannot have been taken in the future.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		var rows []SpecRow
		if x.ProductID != 0 {
			p, err := s.products.Get(tx, x.ProductID)
			if err != nil || !p.Active {
				return fault.Invalid("product_id", "Choose an active product.")
			}
			row := s.productRow(tx, p)
			if row.Released.ID == 0 {
				return fault.Invalid("product_id", "%s has no released specification.", p.Code)
			}
			v, err := s.specView(tx, row.Released)
			if err != nil {
				return err
			}
			x.SpecID, rows = row.Released.ID, v.Rows
		} else if x.Description == "" {
			return fault.Invalid("description", "Describe the sample, or choose a product.")
		}
		x.Status = SampleExpected
		if err := s.samples.Insert(tx, &x); err != nil {
			return err
		}
		have := map[int64]bool{}
		for _, r := range rows {
			have[r.Method.ID] = true
			if err := s.tests.Insert(tx, &Test{SampleID: x.ID, MethodID: r.Method.ID, Limits: r.Line.Limits, Status: TestOpen}); err != nil {
				return err
			}
		}
		for _, id := range extra {
			m, err := s.methods.Get(tx, id)
			if err != nil || !m.Active {
				return fault.Invalid("", "Choose active methods.")
			}
			if have[id] {
				continue
			}
			have[id] = true
			if err := s.tests.Insert(tx, &Test{SampleID: x.ID, MethodID: id, Extra: true, Status: TestOpen}); err != nil {
				return err
			}
		}
		if len(have) == 0 {
			return fault.Invalid("", "Choose a product or at least one test.")
		}
		if err := s.log.Add(tx, actor, "registered", "sample", x.ID, strings.TrimSpace(fmt.Sprintf("%s %s, %d tests", x.Lot, x.Description, len(have)))); err != nil {
			return err
		}
		if received {
			return s.receive(tx, actor, &x, "Good", x.Location)
		}
		return nil
	})
	return x.ID, err
}

// receive starts the clock of the laboratory.
//
//	due = time of receipt + longest turnaround of its tests
//	an urgent sample is due after the urgent hours, if that is earlier
func (s *Service) receive(tx *store.Tx, actor string, x *Sample, condition, location string) error {
	if x.Status != SampleExpected {
		return fault.Invalid("", "%s was already received.", x.Number())
	}
	now := time.Now().UTC()
	hours := int64(0)
	for _, t := range s.tests.List(tx, func(t Test) bool { return t.SampleID == x.ID }) {
		m, err := s.methods.Get(tx, t.MethodID)
		if err != nil {
			return err
		}
		hours = max(hours, m.Hours)
	}
	if u := s.rules(tx).UrgentHours; x.Urgent && (hours == 0 || u < hours) {
		hours = u
	}
	x.Status, x.ReceivedAt, x.ReceivedBy, x.Condition, x.Location = SampleReceived, now, actor, condition, location
	x.DueAt = now.Add(time.Duration(hours) * time.Hour)
	if err := s.samples.Update(tx, x); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "received", "sample", x.ID, strings.TrimSpace(condition+". "+location))
}

// Receive takes an expected sample into the laboratory.
func (s *Service) Receive(actor string, id int64, condition, location string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.samples.Get(tx, id)
		if err != nil {
			return err
		}
		return s.receive(tx, actor, &x, condition, location)
	})
}

// Move records where a sample is stored.
func (s *Service) Move(actor string, id int64, location string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.samples.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Status == SampleExpected || !x.DisposedAt.IsZero() {
			return fault.Invalid("", "%s is not in the laboratory.", x.Number())
		}
		old := x.Location
		x.Location = location
		if err := s.samples.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "moved", "sample", id, old+" to "+location)
	})
}

// Cancel ends a sample that will not be reported.
func (s *Service) Cancel(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.samples.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Status == SampleReported || x.Status == SampleCancelled {
			return fault.Invalid("", "%s is already %s.", x.Number(), strings.ToLower(x.StateText()))
		}
		// A bad result must not disappear with its sample.
		if s.investigations.Count(tx, func(i Investigation) bool { return i.SampleID == id && (i.Open() || i.Decision == DecisionConfirmed) }) > 0 {
			return fault.Invalid("", "%s has a result out of specification and must be reported.", x.Number())
		}
		x.Status, x.CancelReason = SampleCancelled, reason
		x.RetainUntil = time.Now().UTC()
		if err := s.samples.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "cancelled", "sample", id, reason)
	})
}

// Dispose records that a retained sample was thrown away.
func (s *Service) Dispose(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.samples.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Status != SampleReported && x.Status != SampleCancelled {
			return fault.Invalid("", "%s is still in work.", x.Number())
		}
		if !x.DisposedAt.IsZero() {
			return fault.Invalid("", "%s was already disposed of.", x.Number())
		}
		if time.Now().Before(x.RetainUntil) && reason == "" {
			return fault.Invalid("reason", "%s must be kept until %s. Enter a reason to dispose of it earlier.", x.Number(), x.RetainUntil.Local().Format("2 Jan 2006"))
		}
		x.DisposedBy, x.DisposedAt = actor, time.Now().UTC()
		if err := s.samples.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "disposed of", "sample", id, reason)
	})
}

// working loads a sample that is in the laboratory and not reported.
func (s *Service) working(tx *store.Tx, id int64) (Sample, error) {
	x, err := s.samples.Get(tx, id)
	if err != nil {
		return x, err
	}
	if x.Status == SampleExpected {
		return x, fault.Invalid("", "%s has not been received yet.", x.Number())
	}
	if !x.Active() {
		return x, fault.Invalid("", "%s is %s.", x.Number(), strings.ToLower(x.StateText()))
	}
	return x, nil
}

// advance sets the state of a sample from the states of its tests.
func (s *Service) advance(tx *store.Tx, x Sample) error {
	next, all := SampleReceived, true
	for _, t := range s.tests.List(tx, func(t Test) bool { return t.SampleID == x.ID }) {
		if t.Status != TestOpen {
			next = SampleTesting
		}
		if t.Status == TestOpen || t.Status == TestOOS {
			all = false
		}
	}
	if x.Status != SampleReceived && next == SampleReceived {
		next = SampleTesting // work had started before the result was voided
	}
	if all {
		next = SampleReview
	}
	if next == x.Status {
		return nil
	}
	x.Status = next
	return s.samples.Update(tx, &x)
}

// AddTest orders another test on a sample, without limits.
func (s *Service) AddTest(actor string, sampleID, methodID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.samples.Get(tx, sampleID)
		if err != nil {
			return err
		}
		if x.Status != SampleExpected {
			if x, err = s.working(tx, sampleID); err != nil {
				return err
			}
		}
		m, err := s.methods.Get(tx, methodID)
		if err != nil || !m.Active {
			return fault.Invalid("method_id", "Choose an active method.")
		}
		old, exists := s.tests.First(tx, func(t Test) bool { return t.SampleID == sampleID && t.MethodID == methodID })
		switch {
		case exists && old.Status != TestSkipped:
			return fault.Invalid("method_id", "%s is already ordered for this sample.", m.Code)
		case exists: // left out before, now it is done after all
			old.Status, old.SkipReason = TestOpen, ""
			err = s.tests.Update(tx, &old)
		default:
			err = s.tests.Insert(tx, &Test{SampleID: sampleID, MethodID: methodID, Extra: true, Status: TestOpen})
		}
		if err != nil {
			return err
		}
		if x.Status != SampleExpected {
			if err := s.advance(tx, x); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, "added test", "sample", sampleID, m.Code)
	})
}

// SkipTest leaves out a test that has no valid result.
func (s *Service) SkipTest(actor string, id int64, reason string) (int64, error) {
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
		if t.Status != TestOpen {
			return fault.Invalid("", "Only a test without a result can be left out.")
		}
		m, err := s.methods.Get(tx, t.MethodID)
		if err != nil {
			return err
		}
		t.Status, t.SkipReason = TestSkipped, reason
		if err := s.tests.Update(tx, &t); err != nil {
			return err
		}
		if err := s.advance(tx, x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "left out test", "sample", sampleID, m.Code+": "+reason)
	})
	return sampleID, err
}

// Assign gives an open test to an analyst; an empty name frees it.
func (s *Service) Assign(actor string, id int64, name string) (int64, error) {
	var sampleID int64
	err := s.db.Update(func(tx *store.Tx) error {
		t, err := s.tests.Get(tx, id)
		if err != nil {
			return err
		}
		sampleID = t.SampleID
		if t.Status != TestOpen {
			return fault.Invalid("", "This test already has a result.")
		}
		t.AssignedTo = name
		if err := s.tests.Update(tx, &t); err != nil {
			return err
		}
		m, err := s.methods.Get(tx, t.MethodID)
		if err != nil {
			return err
		}
		if name == "" {
			name = "nobody"
		}
		return s.log.Add(tx, actor, "assigned", "sample", sampleID, m.Code+" to "+name)
	})
	return sampleID, err
}

// Report closes a sample with a certificate. All tests must be checked.
func (s *Service) Report(actor string, id int64, comment string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.working(tx, id)
		if err != nil {
			return err
		}
		verdict, done := VerdictConforms, 0
		for _, t := range s.tests.List(tx, func(t Test) bool { return t.SampleID == id }) {
			switch t.Status {
			case TestAccepted:
				done++
				r, err := s.results.Get(tx, t.ResultID)
				if err != nil {
					return err
				}
				if !r.Pass {
					verdict = VerdictFails
				}
			case TestSkipped:
				if !t.Extra && verdict == VerdictConforms {
					verdict = VerdictIncomplete
				}
			default:
				m, err := s.methods.Get(tx, t.MethodID)
				if err != nil {
					return err
				}
				return fault.Invalid("", "%s is not finished. Every result must be checked by a second person first.", m.Code)
			}
		}
		if done == 0 {
			return fault.Invalid("", "No test was done. Cancel the sample instead.")
		}
		x.Status, x.Verdict, x.ReportedBy, x.ReportedAt, x.Comment = SampleReported, verdict, actor, time.Now().UTC(), comment
		x.CertRev++
		x.RetainUntil = x.ReportedAt.AddDate(0, 0, int(s.rules(tx).RetainDays))
		if err := s.samples.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "reported", "sample", id, strings.TrimSpace(fmt.Sprintf("%s, certificate revision %d. %s", x.VerdictText(), x.CertRev, comment)))
	})
}

// Reopen takes a report back. The next certificate gets a new revision.
func (s *Service) Reopen(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.samples.Get(tx, id)
		if err != nil {
			return err
		}
		if x.Status != SampleReported {
			return fault.Invalid("", "Only a reported sample can be reopened.")
		}
		if !x.DisposedAt.IsZero() {
			return fault.Invalid("", "%s was disposed of.", x.Number())
		}
		x.Status, x.Verdict = SampleReview, ""
		if err := s.samples.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "reopened", "sample", id, reason)
	})
}

// Attempt is a result with its devices.
type Attempt struct {
	Result     Result
	Instrument Instrument
	Reagent    Reagent
}

// TestRow is a test with its method and all attempts.
type TestRow struct {
	Test          Test
	Method        Method
	Sample        Sample
	Product       Product
	Attempts      []Attempt // oldest first
	Current       Attempt   // the result that counts, ID 0 when none
	Investigation Investigation
}

// Verdict is pass, fail, report (no limits) or "" while there is no result.
func (r TestRow) Verdict() string {
	switch {
	case r.Current.Result.ID == 0:
		return ""
	case !r.Current.Result.Pass:
		return "fail"
	case r.Test.Limits == Limits{}:
		return "report"
	}
	return "pass"
}

// LimitText prints the limits with the unit.
func (r TestRow) LimitText() string {
	if r.Test.Limits == (Limits{}) {
		return "no limits"
	}
	return strings.TrimSpace(r.Test.Limits.Text() + " " + r.Method.Unit)
}

func (s *Service) testRow(tx *store.Tx, t Test) (TestRow, error) {
	r := TestRow{Test: t}
	var err error
	if r.Method, err = s.methods.Get(tx, t.MethodID); err != nil {
		return r, err
	}
	if r.Sample, err = s.samples.Get(tx, t.SampleID); err != nil {
		return r, err
	}
	if r.Sample.ProductID != 0 {
		if r.Product, err = s.products.Get(tx, r.Sample.ProductID); err != nil {
			return r, err
		}
	}
	for _, x := range s.results.List(tx, func(x Result) bool { return x.TestID == t.ID }) {
		a := Attempt{Result: x}
		if x.InstrumentID != 0 {
			if a.Instrument, err = s.instruments.Get(tx, x.InstrumentID); err != nil {
				return r, err
			}
		}
		if x.ReagentID != 0 {
			if a.Reagent, err = s.reagents.Get(tx, x.ReagentID); err != nil {
				return r, err
			}
		}
		r.Attempts = append(r.Attempts, a)
		if x.ID == t.ResultID {
			r.Current = a
		}
	}
	for _, i := range s.investigations.List(tx, func(i Investigation) bool { return i.TestID == t.ID }) {
		r.Investigation = i // the latest
	}
	return r, nil
}

// SampleView is everything shown on a sample page and its certificate.
type SampleView struct {
	Sample   Sample
	Product  Product
	Spec     Spec
	Tests    []TestRow
	Missing  int // tests without an accepted result
	Settings Settings
	History  []audit.Entry
}

// Ready reports whether the sample can be reported.
func (v SampleView) Ready() bool { return v.Sample.Status == SampleReview && v.Missing == 0 }

// SampleDetail loads a sample page.
func (s *Service) SampleDetail(id int64) (SampleView, error) {
	var v SampleView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Sample, err = s.samples.Get(tx, id); err != nil {
			return err
		}
		if v.Sample.ProductID != 0 {
			if v.Product, err = s.products.Get(tx, v.Sample.ProductID); err != nil {
				return err
			}
			if v.Spec, err = s.specs.Get(tx, v.Sample.SpecID); err != nil {
				return err
			}
		}
		for _, t := range s.tests.List(tx, func(t Test) bool { return t.SampleID == id }) {
			r, err := s.testRow(tx, t)
			if err != nil {
				return err
			}
			if t.Status != TestAccepted && t.Status != TestSkipped {
				v.Missing++
			}
			v.Tests = append(v.Tests, r)
		}
		v.Settings = s.rules(tx)
		v.History = s.log.For(tx, "sample", id)
		return nil
	})
	return v, err
}

// SampleRow is a sample in a list.
type SampleRow struct {
	Sample  Sample
	Product Product
	Done    int // tests accepted or left out
	Tests   int
	OOS     bool // an open investigation
}

// Samples lists samples, newest first. state can also be "overdue", "urgent"
// or "active".
func (s *Service) Samples(search, state string) ([]SampleRow, error) {
	search = strings.ToLower(strings.TrimSpace(search))
	var out []SampleRow
	err := s.db.View(func(tx *store.Tx) error {
		list := s.samples.List(tx, func(x Sample) bool {
			switch state {
			case "":
				return true
			case "overdue":
				return x.Overdue()
			case "urgent":
				return x.Urgent && (x.Active() || x.Status == SampleExpected)
			case "active":
				return x.Active()
			}
			return x.Status == state
		})
		done, count, oos := map[int64]int{}, map[int64]int{}, map[int64]bool{}
		for _, t := range s.tests.List(tx, nil) {
			count[t.SampleID]++
			if t.Status == TestAccepted || t.Status == TestSkipped {
				done[t.SampleID]++
			}
			if t.Status == TestOOS {
				oos[t.SampleID] = true
			}
		}
		products := map[int64]Product{}
		for _, p := range s.products.List(tx, nil) {
			products[p.ID] = p
		}
		for i := len(list) - 1; i >= 0; i-- {
			x := list[i]
			p := products[x.ProductID]
			text := strings.ToLower(strings.Join([]string{x.Number(), x.Lot, x.Point, x.Reference, x.Description, x.Type, p.Label()}, " "))
			if strings.Contains(text, search) {
				out = append(out, SampleRow{x, p, done[x.ID], count[x.ID], oos[x.ID]})
			}
		}
		return nil
	})
	return out, err
}

// Worklist lists open tests of received samples: urgent first, then by due time.
func (s *Service) Worklist(methodID int64, person string) ([]TestRow, error) {
	var out []TestRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, t := range s.tests.List(tx, func(t Test) bool {
			return (t.Status == TestOpen || t.Status == TestOOS) && (methodID == 0 || t.MethodID == methodID) && (person == "" || t.AssignedTo == person)
		}) {
			r, err := s.testRow(tx, t)
			if err != nil {
				return err
			}
			if !r.Sample.Active() || t.Status == TestOOS && !r.canRetest() {
				continue
			}
			out = append(out, r)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Sample, out[j].Sample
		if a.Urgent != b.Urgent {
			return a.Urgent
		}
		return a.DueAt.Before(b.DueAt)
	})
	return out, err
}
