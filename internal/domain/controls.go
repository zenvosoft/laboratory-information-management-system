package domain

import (
	"fmt"
	"math"
	"sort"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/platform/fault"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/store"
)

// SaveControl adds a control material when c.ID is zero and changes it
// otherwise. The target cannot change once it was measured.
func (s *Service) SaveControl(actor string, c Control) (int64, error) {
	if c.SD <= 0 {
		return 0, fault.Invalid("sd", "The standard deviation must be above 0.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.controls.First(tx, func(x Control) bool { return x.ID != c.ID && same(x.Code, c.Code) }); dup {
			return fault.Invalid("code", "Control %s already exists.", c.Code)
		}
		m, err := s.methods.Get(tx, c.MethodID)
		if err != nil || !m.Numeric() || m.InstrumentType == "" {
			return fault.Invalid("method_id", "Choose a method with a number that needs an instrument.")
		}
		if c.ID == 0 {
			c.Active = true
			if err := s.controls.Insert(tx, &c); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "created", "control", c.ID, fmt.Sprintf("%s, %s ± %s", c.Label(), Number(c.Target), Number(c.SD)))
		}
		old, err := s.controls.Get(tx, c.ID)
		if err != nil {
			return err
		}
		if (old.Target != c.Target || old.SD != c.SD || old.MethodID != c.MethodID || old.Lot != c.Lot) &&
			s.controlRuns.Count(tx, func(r ControlRun) bool { return r.ControlID == c.ID }) > 0 {
			return fault.Invalid("target", "This control has been measured. Register a new one for another lot, method or target.")
		}
		c.Meta = old.Meta
		if err := s.controls.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "control", c.ID, c.Label())
	})
	return c.ID, err
}

// judge applies the control rules to z-scores, newest last. The rules look
// only at runs after the last rejection, because the instrument was corrected
// then.
//
//	1-3s  one value beyond 3 standard deviations
//	2-2s  two in a row beyond 2 on the same side
//	R-4s  two in a row beyond 2 on opposite sides
//	4-1s  four in a row beyond 1 on the same side
//	10x   ten in a row on the same side of the target
func judge(z []float64) (rule string, warning bool) {
	run := func(n int, beyond float64) bool {
		if len(z) < n {
			return false
		}
		up, down := true, true
		for _, v := range z[len(z)-n:] {
			up, down = up && v > beyond, down && v < -beyond
		}
		return up || down
	}
	last := z[len(z)-1]
	warning = math.Abs(last) > 2
	switch {
	case math.Abs(last) > 3:
		return "1-3s: beyond 3 standard deviations", warning
	case run(2, 2):
		return "2-2s: two in a row beyond 2 standard deviations", warning
	case len(z) > 1 && warning && math.Abs(z[len(z)-2]) > 2 && last*z[len(z)-2] < 0:
		return "R-4s: two in a row beyond 2 standard deviations on opposite sides", warning
	case run(4, 1):
		return "4-1s: four in a row beyond 1 standard deviation on the same side", warning
	case run(10, 0):
		return "10x: ten in a row on the same side of the target", warning
	}
	return "", warning
}

// Measure records a control measurement and judges it.
func (s *Service) Measure(actor string, controlID, instrumentID int64, value float64) (ControlRun, error) {
	var run ControlRun
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.controls.Get(tx, controlID)
		if err != nil {
			return err
		}
		if !c.Active {
			return fault.Invalid("", "Control %s is not active.", c.Code)
		}
		m, err := s.methods.Get(tx, c.MethodID)
		if err != nil {
			return err
		}
		i, err := s.instruments.Get(tx, instrumentID)
		if err != nil || !i.Active || !same(i.Type, m.InstrumentType) {
			return fault.Invalid("instrument_id", "Choose an active instrument of the type %s.", m.InstrumentType)
		}
		if i.Late() {
			return fault.Invalid("instrument_id", "The calibration of %s has expired.", i.Code)
		}
		var z []float64
		for _, r := range s.controlRuns.List(tx, func(r ControlRun) bool { return r.ControlID == controlID && r.InstrumentID == instrumentID }) {
			if r.Rejected == "" {
				z = append(z, r.Z)
				continue
			}
			if r.Action == "" {
				return fault.Invalid("", "The last control on %s was rejected. Record first what was done about it.", i.Code)
			}
			z = nil
		}
		run = ControlRun{ControlID: controlID, InstrumentID: instrumentID, Value: value, Z: (value - c.Target) / c.SD, By: actor}
		run.Rejected, run.Warning = judge(append(z, run.Z))
		if err := s.controlRuns.Insert(tx, &run); err != nil {
			return err
		}
		detail := fmt.Sprintf("%s: %s, z %s", i.Code, Number(value), run.ZText())
		if run.Rejected != "" {
			detail += ", rejected, " + run.Rejected
		}
		return s.log.Add(tx, actor, "measured", "control", controlID, detail)
	})
	return run, err
}

// Correct records what was done after a rejected control.
func (s *Service) Correct(actor string, runID int64, action string) (int64, error) {
	var controlID int64
	err := s.db.Update(func(tx *store.Tx) error {
		r, err := s.controlRuns.Get(tx, runID)
		if err != nil {
			return err
		}
		controlID = r.ControlID
		if r.Rejected == "" || r.Action != "" {
			return fault.Invalid("", "This measurement needs no action.")
		}
		r.Action, r.ActionBy = action, actor
		if err := s.controlRuns.Update(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "corrected", "control", controlID, action)
	})
	return controlID, err
}

// controlBar explains why an instrument may not be used for a method, or
// returns "". The method decides how old the last passed control may be.
func (s *Service) controlBar(tx *store.Tx, m Method, i Instrument) string {
	if m.ControlHours <= 0 {
		return ""
	}
	var last ControlRun
	for _, c := range s.controls.List(tx, func(c Control) bool { return c.MethodID == m.ID && c.Active }) {
		for _, r := range s.controlRuns.List(tx, func(r ControlRun) bool { return r.ControlID == c.ID && r.InstrumentID == i.ID }) {
			if r.ID > last.ID {
				last = r
			}
		}
	}
	switch {
	case last.ID == 0:
		return fmt.Sprintf("Measure a control for %s on %s first.", m.Code, i.Code)
	case last.Rejected != "":
		return fmt.Sprintf("The last control for %s on %s was rejected (%s). Correct the instrument and measure the control again.", m.Code, i.Code, last.Rejected)
	case time.Since(last.CreatedAt) > time.Duration(m.ControlHours)*time.Hour:
		return fmt.Sprintf("The last control for %s on %s is older than %d hours. Measure it again.", m.Code, i.Code, m.ControlHours)
	}
	return ""
}

// ControlRow is a control with its latest measurement.
type ControlRow struct {
	Control Control
	Method  Method
	Last    ControlRun
	Runs    int
}

// Controls lists control materials by code.
func (s *Service) Controls() ([]ControlRow, error) {
	var out []ControlRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, c := range s.controls.List(tx, nil) {
			r := ControlRow{Control: c}
			var err error
			if r.Method, err = s.methods.Get(tx, c.MethodID); err != nil {
				return err
			}
			for _, x := range s.controlRuns.List(tx, func(x ControlRun) bool { return x.ControlID == c.ID }) {
				r.Last = x
				r.Runs++
			}
			out = append(out, r)
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Control.Code < out[j].Control.Code })
	return out, err
}

// RunRow is a control measurement with its instrument.
type RunRow struct {
	Run        ControlRun
	Instrument Instrument
}

// ControlView is everything shown on a control chart page.
type ControlView struct {
	Control Control
	Method  Method
	Runs    []RunRow // of the chosen instrument, oldest first
	All     []Instrument
	Chosen  int64
	N       int
	Mean    float64
	SD      float64 // of the runs that were not rejected
	Bias    float64 // (mean - target) / target x 100
}

// ControlDetail loads a control chart. instrumentID 0 takes the instrument
// measured last.
func (s *Service) ControlDetail(id, instrumentID int64) (ControlView, error) {
	var v ControlView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Control, err = s.controls.Get(tx, id); err != nil {
			return err
		}
		if v.Method, err = s.methods.Get(tx, v.Control.MethodID); err != nil {
			return err
		}
		runs := s.controlRuns.List(tx, func(r ControlRun) bool { return r.ControlID == id })
		if instrumentID == 0 && len(runs) > 0 {
			instrumentID = runs[len(runs)-1].InstrumentID
		}
		v.Chosen = instrumentID
		seen := map[int64]bool{}
		var values []float64
		for _, r := range runs {
			i, err := s.instruments.Get(tx, r.InstrumentID)
			if err != nil {
				return err
			}
			if !seen[i.ID] {
				seen[i.ID] = true
				v.All = append(v.All, i)
			}
			if r.InstrumentID != instrumentID {
				continue
			}
			v.Runs = append(v.Runs, RunRow{r, i})
			if r.Rejected == "" {
				values = append(values, r.Value)
			}
		}
		v.N, v.Mean, v.SD = statistics(values)
		if v.N > 0 && v.Control.Target != 0 {
			v.Bias = (v.Mean - v.Control.Target) / v.Control.Target * 100
		}
		return nil
	})
	return v, err
}

// statistics returns number, mean and sample standard deviation (n - 1).
func statistics(values []float64) (int, float64, float64) {
	n := len(values)
	if n == 0 {
		return 0, 0, 0
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(n)
	if n == 1 {
		return 1, mean, 0
	}
	q := 0.0
	for _, v := range values {
		q += (v - mean) * (v - mean)
	}
	return n, mean, math.Sqrt(q / float64(n-1))
}
