package domain

import (
	"math"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/platform/audit"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/store"
)

// Board is the overview.
type Board struct {
	Expected    []SampleRow
	Overdue     []SampleRow
	Review      []SampleRow
	Active      int
	Urgent      int
	OpenTests   int
	OOS         []InvestigationRow
	Instruments []Instrument // calibration due within 14 days or expired
	Reagents    []Reagent    // expiring within 14 days or expired
	Controls    []ControlRow // last measurement rejected
}

// Board loads the overview.
func (s *Service) Board() (Board, error) {
	var b Board
	list, err := s.Samples("", "")
	if err != nil {
		return b, err
	}
	for i := len(list) - 1; i >= 0; i-- { // oldest first
		r := list[i]
		if r.Sample.Active() {
			b.Active++
			b.OpenTests += r.Tests - r.Done
			if r.Sample.Urgent {
				b.Urgent++
			}
		}
		if r.Sample.Status == SampleExpected {
			b.Expected = append(b.Expected, r)
		}
		if r.Sample.Status == SampleReview {
			b.Review = append(b.Review, r)
		}
		if r.Sample.Overdue() {
			b.Overdue = append(b.Overdue, r)
		}
	}
	if b.OOS, err = s.Investigations("open"); err != nil {
		return b, err
	}
	soon := time.Now().AddDate(0, 0, 14)
	instruments, err := s.Instruments()
	if err != nil {
		return b, err
	}
	for _, i := range instruments {
		if i.Active && i.DueAt.Before(soon) {
			b.Instruments = append(b.Instruments, i)
		}
	}
	reagents, err := s.Reagents(true)
	if err != nil {
		return b, err
	}
	for _, r := range reagents {
		if r.Expires.Before(soon) {
			b.Reagents = append(b.Reagents, r)
		}
	}
	controls, err := s.Controls()
	for _, c := range controls {
		if c.Control.Active && c.Last.Rejected != "" {
			b.Controls = append(b.Controls, c)
		}
	}
	return b, err
}

// InvestigationRow is an investigation with its test.
type InvestigationRow struct {
	Investigation Investigation
	Row           TestRow
	First         Result
}

func (s *Service) investigationRow(tx *store.Tx, i Investigation) (InvestigationRow, error) {
	r := InvestigationRow{Investigation: i}
	t, err := s.tests.Get(tx, i.TestID)
	if err != nil {
		return r, err
	}
	if r.Row, err = s.testRow(tx, t); err != nil {
		return r, err
	}
	r.First, err = s.results.Get(tx, i.ResultID)
	return r, err
}

// Investigations lists investigations, newest first. state is "", "open",
// "confirmed" or "error".
func (s *Service) Investigations(state string) ([]InvestigationRow, error) {
	var out []InvestigationRow
	err := s.db.View(func(tx *store.Tx) error {
		list := s.investigations.List(tx, func(i Investigation) bool {
			switch state {
			case "open":
				return i.Open()
			case "confirmed":
				return i.Decision == DecisionConfirmed
			case "error":
				return i.Decision == DecisionError
			}
			return true
		})
		for i := len(list) - 1; i >= 0; i-- {
			r, err := s.investigationRow(tx, list[i])
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// InvestigationView is everything shown on an investigation page.
type InvestigationView struct {
	InvestigationRow
	Retests int
	History []audit.Entry
}

// InvestigationDetail loads an investigation.
func (s *Service) InvestigationDetail(id int64) (InvestigationView, error) {
	var v InvestigationView
	err := s.db.View(func(tx *store.Tx) error {
		i, err := s.investigations.Get(tx, id)
		if err != nil {
			return err
		}
		if v.InvestigationRow, err = s.investigationRow(tx, i); err != nil {
			return err
		}
		for _, a := range v.Row.Attempts {
			if a.Result.Retest && a.Result.Valid() && a.Result.ID > i.ResultID {
				v.Retests++
			}
		}
		v.History = s.log.For(tx, "investigation", id)
		return nil
	})
	return v, err
}

// TrendPoint is one accepted result.
type TrendPoint struct {
	Sample Sample
	Test   Test
	Result Result
}

// Trend shows a method over the lots of a product.
type Trend struct {
	Points []TrendPoint // by sampling time
	Method Method
	Limits Limits // of the last sample
	N      int
	Mean   float64
	SD     float64
	Low    float64
	High   float64
	Ppk    float64
	HasPpk bool
	Failed int
}

// Trend collects accepted results of a product, oldest first.
//
//	Ppk = the smaller of (upper limit - mean) and (mean - lower limit),
//	      divided by 3 x standard deviation (n - 1)
func (s *Service) Trend(productID, methodID int64, from, to time.Time) (Trend, error) {
	var out Trend
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if out.Method, err = s.methods.Get(tx, methodID); err != nil {
			return err
		}
		samples := map[int64]Sample{}
		for _, x := range s.samples.List(tx, func(x Sample) bool {
			return x.ProductID == productID && !x.TakenAt.Before(from) && x.TakenAt.Before(to)
		}) {
			samples[x.ID] = x
		}
		for _, t := range s.tests.List(tx, func(t Test) bool { return t.MethodID == methodID && t.Status == TestAccepted }) {
			x, ok := samples[t.SampleID]
			if !ok {
				continue
			}
			r, err := s.results.Get(tx, t.ResultID)
			if err != nil {
				return err
			}
			out.Points = append(out.Points, TrendPoint{x, t, r})
		}
		return nil
	})
	sort.SliceStable(out.Points, func(i, j int) bool { return out.Points[i].Sample.TakenAt.Before(out.Points[j].Sample.TakenAt) })
	var values []float64
	for i, p := range out.Points {
		values = append(values, p.Result.Value)
		if i == 0 || p.Result.Value < out.Low {
			out.Low = p.Result.Value
		}
		if i == 0 || p.Result.Value > out.High {
			out.High = p.Result.Value
		}
		if !p.Result.Pass {
			out.Failed++
		}
		out.Limits = p.Test.Limits
	}
	out.N, out.Mean, out.SD = statistics(values)
	if out.SD > 0 && (out.Limits.HasMin || out.Limits.HasMax) {
		gap := math.Inf(1)
		if out.Limits.HasMax {
			gap = min(gap, out.Limits.Max-out.Mean)
		}
		if out.Limits.HasMin {
			gap = min(gap, out.Mean-out.Limits.Min)
		}
		out.Ppk, out.HasPpk = gap/(3*out.SD), true
	}
	return out, err
}

// Count is a label with a number.
type Count struct {
	Label string
	N     int
}

// Report covers a period [from, to).
type Report struct {
	Received   int
	Reported   int
	Failed     int
	OnTime     int
	OnTimeRate float64
	Average    time.Duration
	Results    int
	OOS        int
	OOSRate    float64
	LabErrors  int
	Confirmed  int
	Repeats    int // results voided by the program or in a check
	Methods    []Count
	Analysts   []Count
	Failures   []Count
}

// Period calculates the figures of a period.
//
//	on time       = samples reported not later than due / samples reported x 100
//	turnaround    = first report time - time of receipt
//	OOS rate      = investigations opened / valid first results x 100
func (s *Service) Period(from, to time.Time) (Report, error) {
	var r Report
	in := func(t time.Time) bool { return !t.IsZero() && !t.Before(from) && t.Before(to) }
	methods, analysts, failures := map[string]int{}, map[string]int{}, map[string]int{}
	err := s.db.View(func(tx *store.Tx) error {
		var total time.Duration
		for _, x := range s.samples.List(tx, nil) {
			if in(x.ReceivedAt) {
				r.Received++
			}
			if x.Status == SampleReported && in(x.ReportedAt) {
				r.Reported++
				total += x.ReportedAt.Sub(x.ReceivedAt)
				if !x.ReportedAt.After(x.DueAt) {
					r.OnTime++
				}
				if x.Verdict == VerdictFails {
					r.Failed++
				}
			}
		}
		if r.Reported > 0 {
			r.Average = total / time.Duration(r.Reported)
			r.OnTimeRate = float64(r.OnTime) / float64(r.Reported) * 100
		}
		oos := map[int64]bool{}
		for _, i := range s.investigations.List(tx, nil) {
			oos[i.ResultID] = true
			if !in(i.CreatedAt) {
				continue
			}
			r.OOS++
			switch i.Decision {
			case DecisionError:
				r.LabErrors++
			case DecisionConfirmed:
				r.Confirmed++
			}
			row, err := s.investigationRow(tx, i)
			if err != nil {
				return err
			}
			failures[strings.TrimSpace(row.Row.Product.Code+" "+row.Row.Method.Code)]++
		}
		firsts := 0
		for _, x := range s.results.List(tx, func(x Result) bool { return in(x.CreatedAt) }) {
			r.Results++
			t, err := s.tests.Get(tx, x.TestID)
			if err != nil {
				return err
			}
			m, err := s.methods.Get(tx, t.MethodID)
			if err != nil {
				return err
			}
			methods[m.Label()]++
			analysts[x.By]++
			if !x.Valid() && !oos[x.ID] {
				r.Repeats++
			} else if !x.Retest {
				firsts++
			}
		}
		if firsts > 0 {
			r.OOSRate = float64(r.OOS) / float64(firsts) * 100
		}
		return nil
	})
	r.Methods, r.Analysts, r.Failures = counts(methods), counts(analysts), counts(failures)
	return r, err
}

func counts(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for label, n := range m {
		out = append(out, Count{label, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > 15 {
		out = out[:15]
	}
	return out
}

// LotSamples returns the samples of one lot of a product, newest first.
func (s *Service) LotSamples(product, lot string) (Product, []SampleRow, error) {
	var p Product
	err := s.db.View(func(tx *store.Tx) error {
		var ok bool
		if p, ok = s.products.First(tx, func(p Product) bool { return same(p.Code, product) }); !ok {
			return store.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return p, nil, err
	}
	list, err := s.Samples("", "")
	var out []SampleRow
	for _, r := range list {
		if r.Sample.ProductID == p.ID && same(r.Sample.Lot, lot) && r.Sample.Status != SampleCancelled {
			out = append(out, r)
		}
	}
	return p, out, err
}

// ResultRow is one attempt for the export.
type ResultRow struct {
	Row     TestRow
	Attempt Attempt
}

// Export lists all attempts of samples registered in a period.
func (s *Service) Export(from, to time.Time) ([]ResultRow, error) {
	var out []ResultRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, t := range s.tests.List(tx, nil) {
			x, err := s.samples.Get(tx, t.SampleID)
			if err != nil {
				return err
			}
			if x.CreatedAt.Before(from) || !x.CreatedAt.Before(to) {
				continue
			}
			row, err := s.testRow(tx, t)
			if err != nil {
				return err
			}
			for _, a := range row.Attempts {
				out = append(out, ResultRow{row, a})
			}
		}
		return nil
	})
	return out, err
}
