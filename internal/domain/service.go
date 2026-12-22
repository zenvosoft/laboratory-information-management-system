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

// Service is the entry point to all laboratory operations.
type Service struct {
	db             *store.DB
	log            *audit.Log
	settings       *store.Table[Settings, *Settings]
	methods        *store.Table[Method, *Method]
	instruments    *store.Table[Instrument, *Instrument]
	reagents       *store.Table[Reagent, *Reagent]
	products       *store.Table[Product, *Product]
	specs          *store.Table[Spec, *Spec]
	specLines      *store.Table[SpecLine, *SpecLine]
	samples        *store.Table[Sample, *Sample]
	tests          *store.Table[Test, *Test]
	results        *store.Table[Result, *Result]
	investigations *store.Table[Investigation, *Investigation]
	controls       *store.Table[Control, *Control]
	controlRuns    *store.Table[ControlRun, *ControlRun]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db:             db,
		log:            log,
		settings:       store.NewTable[Settings](db, "settings"),
		methods:        store.NewTable[Method](db, "methods"),
		instruments:    store.NewTable[Instrument](db, "instruments"),
		reagents:       store.NewTable[Reagent](db, "reagents"),
		products:       store.NewTable[Product](db, "products"),
		specs:          store.NewTable[Spec](db, "specs"),
		specLines:      store.NewTable[SpecLine](db, "spec_lines"),
		samples:        store.NewTable[Sample](db, "samples"),
		tests:          store.NewTable[Test](db, "tests"),
		results:        store.NewTable[Result](db, "results"),
		investigations: store.NewTable[Investigation](db, "investigations"),
		controls:       store.NewTable[Control](db, "controls"),
		controlRuns:    store.NewTable[ControlRun](db, "control_runs"),
	}
}

func (s *Service) rules(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return defaults()
}

// Settings returns the rules of the laboratory.
func (s *Service) Settings() (Settings, error) {
	var v Settings
	err := s.db.View(func(tx *store.Tx) error {
		v = s.rules(tx)
		return nil
	})
	return v, err
}

// SaveSettings replaces the rules of the laboratory.
func (s *Service) SaveSettings(actor string, v Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		old, exists := s.settings.First(tx, nil)
		var err error
		if exists {
			v.Meta = old.Meta
			err = s.settings.Update(tx, &v)
		} else {
			err = s.settings.Insert(tx, &v)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "settings", v.ID, "Settings")
	})
}

// SaveMethod adds a method when m.ID is zero. A change gives it the next
// revision; results keep the formula they were calculated with.
func (s *Service) SaveMethod(actor string, m Method) (int64, error) {
	if m.Kind == KindCheck {
		m.Unit, m.Inputs, m.Formula, m.Decimals, m.LOQ, m.Replicates, m.MaxSpread, m.ControlHours = "", nil, "", 0, 0, 1, 0, 0
	} else {
		m.Kind = KindNumber
		if len(m.Inputs) > 0 && m.Formula == "" {
			return 0, fault.Invalid("formula", "Enter the formula that uses the readings.")
		}
		if len(m.Inputs) == 0 && m.Formula != "" {
			return 0, fault.Invalid("inputs", "Name the readings that the formula uses.")
		}
		if m.Formula != "" {
			if err := checkFormula(m.Formula, m.Inputs); err != nil {
				return 0, fault.Invalid("formula", "Formula: %s.", err.Error())
			}
		}
		if m.ControlHours > 0 && m.InstrumentType == "" {
			return 0, fault.Invalid("instrument_type", "A method with a control needs an instrument type.")
		}
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.methods.First(tx, func(x Method) bool { return x.ID != m.ID && same(x.Code, m.Code) }); dup {
			return fault.Invalid("code", "Method %s already exists.", m.Code)
		}
		if m.ID == 0 {
			m.Active, m.Revision = true, 1
			if err := s.methods.Insert(tx, &m); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "created", "method", m.ID, m.Label())
		}
		old, err := s.methods.Get(tx, m.ID)
		if err != nil {
			return err
		}
		// Limits and results are written in the unit of the method.
		if (old.Kind != m.Kind || old.Unit != m.Unit) && s.tests.Count(tx, func(t Test) bool { return t.MethodID == m.ID })+
			s.specLines.Count(tx, func(l SpecLine) bool { return l.MethodID == m.ID }) > 0 {
			return fault.Invalid("unit", "The method is in use, so the kind of result and the unit cannot change. Add a new method.")
		}
		m.Meta, m.Revision = old.Meta, old.Revision+1
		if err := s.methods.Update(tx, &m); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "method", m.ID, fmt.Sprintf("Revision %d. %s", m.Revision, m.Formula))
	})
	return m.ID, err
}

// Methods lists methods by code.
func (s *Service) Methods(search string, activeOnly bool) ([]Method, error) {
	search = strings.ToLower(strings.TrimSpace(search))
	var out []Method
	err := s.db.View(func(tx *store.Tx) error {
		out = s.methods.List(tx, func(m Method) bool {
			return (m.Active || !activeOnly) && strings.Contains(strings.ToLower(m.Label()+" "+m.Reference), search)
		})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// Method returns one method with its history.
func (s *Service) Method(id int64) (Method, []audit.Entry, error) {
	var m Method
	var history []audit.Entry
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		m, err = s.methods.Get(tx, id)
		history = s.log.For(tx, "method", id)
		return err
	})
	return m, history, err
}

// SaveInstrument adds an instrument when i.ID is zero and changes it otherwise.
func (s *Service) SaveInstrument(actor string, i Instrument) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.instruments.First(tx, func(x Instrument) bool { return x.ID != i.ID && same(x.Code, i.Code) }); dup {
			return fault.Invalid("code", "Instrument %s already exists.", i.Code)
		}
		action := "changed"
		var err error
		if i.ID == 0 {
			action, i.Active = "created", true
			err = s.instruments.Insert(tx, &i)
		} else {
			old, gerr := s.instruments.Get(tx, i.ID)
			if gerr != nil {
				return gerr
			}
			i.Meta = old.Meta
			err = s.instruments.Update(tx, &i)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "instrument", i.ID, i.Label()+", calibration valid to "+i.DueAt.Local().Format("2006-01-02"))
	})
}

// Instruments lists instruments by code.
func (s *Service) Instruments() ([]Instrument, error) {
	var out []Instrument
	err := s.db.View(func(tx *store.Tx) error {
		out = s.instruments.List(tx, nil)
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// Instrument returns one instrument.
func (s *Service) Instrument(id int64) (Instrument, error) {
	var i Instrument
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		i, err = s.instruments.Get(tx, id)
		return err
	})
	return i, err
}

// SaveReagent adds a reagent lot when r.ID is zero and changes it otherwise.
func (s *Service) SaveReagent(actor string, r Reagent) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.reagents.First(tx, func(x Reagent) bool { return x.ID != r.ID && same(x.Name, r.Name) && same(x.Lot, r.Lot) }); dup {
			return fault.Invalid("lot", "This lot of %s is already registered.", r.Name)
		}
		action := "changed"
		var err error
		if r.ID == 0 {
			action, r.Active = "created", true
			err = s.reagents.Insert(tx, &r)
		} else {
			old, gerr := s.reagents.Get(tx, r.ID)
			if gerr != nil {
				return gerr
			}
			r.Meta = old.Meta
			err = s.reagents.Update(tx, &r)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "reagent", r.ID, r.Label()+", use until "+r.Expires.Local().Format("2006-01-02"))
	})
}

// Reagents lists reagent lots, the ones that expire first at the top.
func (s *Service) Reagents(activeOnly bool) ([]Reagent, error) {
	var out []Reagent
	err := s.db.View(func(tx *store.Tx) error {
		out = s.reagents.List(tx, func(r Reagent) bool { return r.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Expires.Before(out[j].Expires) })
	return out, err
}

// Reagent returns one reagent lot.
func (s *Service) Reagent(id int64) (Reagent, error) {
	var r Reagent
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		r, err = s.reagents.Get(tx, id)
		return err
	})
	return r, err
}

// SaveProduct adds a product with an empty draft specification when p.ID is
// zero and changes it otherwise.
func (s *Service) SaveProduct(actor string, p Product) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(x Product) bool { return x.ID != p.ID && same(x.Code, p.Code) }); dup {
			return fault.Invalid("code", "Product %s already exists.", p.Code)
		}
		if p.ID == 0 {
			p.Active = true
			if err := s.products.Insert(tx, &p); err != nil {
				return err
			}
			spec := Spec{ProductID: p.ID, Rev: 1, Status: SpecDraft, Change: "First specification", Editors: []string{actor}}
			if err := s.specs.Insert(tx, &spec); err != nil {
				return err
			}
			return s.log.Add(tx, actor, "created", "product", p.ID, p.Label())
		}
		old, err := s.products.Get(tx, p.ID)
		if err != nil {
			return err
		}
		p.Meta = old.Meta
		if err := s.products.Update(tx, &p); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "product", p.ID, p.Label())
	})
	return p.ID, err
}

// ProductRow is a product with its specifications in use.
type ProductRow struct {
	Product  Product
	Released Spec
	Draft    Spec
}

func (s *Service) productRow(tx *store.Tx, p Product) ProductRow {
	r := ProductRow{Product: p}
	r.Released, _ = s.specs.First(tx, func(x Spec) bool { return x.ProductID == p.ID && x.Status == SpecReleased })
	r.Draft, _ = s.specs.First(tx, func(x Spec) bool { return x.ProductID == p.ID && x.Status == SpecDraft })
	return r
}

// Products lists products by code.
func (s *Service) Products(search string, activeOnly bool) ([]ProductRow, error) {
	search = strings.ToLower(strings.TrimSpace(search))
	var out []ProductRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, p := range s.products.List(tx, func(p Product) bool {
			return (p.Active || !activeOnly) && strings.Contains(strings.ToLower(p.Label()), search)
		}) {
			out = append(out, s.productRow(tx, p))
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Product.Code < out[j].Product.Code })
	return out, err
}

// SpecRow is a test of a specification with its method.
type SpecRow struct {
	Line   SpecLine
	Method Method
}

// SpecView is one specification with its tests.
type SpecView struct {
	Spec Spec
	Rows []SpecRow
}

// Editable reports whether the specification is a draft.
func (v SpecView) Editable() bool { return v.Spec.Status == SpecDraft }

func (s *Service) specView(tx *store.Tx, spec Spec) (SpecView, error) {
	v := SpecView{Spec: spec}
	for _, l := range s.specLines.List(tx, func(l SpecLine) bool { return l.SpecID == spec.ID }) {
		m, err := s.methods.Get(tx, l.MethodID)
		if err != nil {
			return v, err
		}
		v.Rows = append(v.Rows, SpecRow{l, m})
	}
	return v, nil
}

// ProductView is everything shown on a product page.
type ProductView struct {
	Product Product
	Specs   []SpecView // newest first
	History []audit.Entry
}

// HasDraft reports whether a specification is being written.
func (v ProductView) HasDraft() bool { return len(v.Specs) > 0 && v.Specs[0].Editable() }

// ProductDetail loads a product page.
func (s *Service) ProductDetail(id int64) (ProductView, error) {
	var v ProductView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Product, err = s.products.Get(tx, id); err != nil {
			return err
		}
		list := s.specs.List(tx, func(x Spec) bool { return x.ProductID == id })
		for i := len(list) - 1; i >= 0; i-- {
			sv, err := s.specView(tx, list[i])
			if err != nil {
				return err
			}
			v.Specs = append(v.Specs, sv)
		}
		v.History = s.log.For(tx, "product", id)
		return nil
	})
	return v, err
}

// NewSpec starts the next revision of a specification with the tests of the
// latest one.
func (s *Service) NewSpec(actor string, productID int64, change string) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.products.Get(tx, productID)
		if err != nil {
			return err
		}
		if !p.Active {
			return fault.Invalid("", "Product %s is not active.", p.Code)
		}
		list := s.specs.List(tx, func(x Spec) bool { return x.ProductID == productID })
		last := list[len(list)-1]
		if last.Status == SpecDraft {
			return fault.Invalid("", "Revision %d is still a draft.", last.Rev)
		}
		next := Spec{ProductID: productID, Rev: last.Rev + 1, Status: SpecDraft, Change: change, Editors: []string{actor}}
		if err := s.specs.Insert(tx, &next); err != nil {
			return err
		}
		for _, l := range s.specLines.List(tx, func(l SpecLine) bool { return l.SpecID == last.ID }) {
			l.SpecID = next.ID
			if err := s.specLines.Insert(tx, &l); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, "started specification", "product", productID, fmt.Sprintf("Revision %d: %s", next.Rev, change))
	})
}

// draftSpec loads a draft and notes who changes it.
func (s *Service) draftSpec(tx *store.Tx, actor string, id int64) (Spec, error) {
	spec, err := s.specs.Get(tx, id)
	if err != nil {
		return spec, err
	}
	if spec.Status != SpecDraft {
		return spec, fault.Invalid("", "Revision %d is %s and can no longer be changed.", spec.Rev, spec.Status)
	}
	if !contains(spec.Editors, actor) {
		spec.Editors = append(append([]string{}, spec.Editors...), actor)
		err = s.specs.Update(tx, &spec)
	}
	return spec, err
}

func checkLimits(m Method, l Limits) (Limits, error) {
	if !m.Numeric() {
		if l.Expect == "" {
			return l, fault.Invalid("expect", "Describe what is accepted, for example clear, colourless.")
		}
		return Limits{Expect: l.Expect}, nil
	}
	l.Expect = ""
	if l.HasMin && l.HasMax && l.Min > l.Max {
		return l, fault.Invalid("max", "The upper limit is below the lower limit.")
	}
	if l.HasMax && m.LOQ > l.Max {
		return l, fault.Invalid("max", "%s cannot measure below %s, so it cannot prove a limit of %s.", m.Code, Number(m.LOQ), Number(l.Max))
	}
	if l.HasMin && roundTo(l.Min, m.Decimals) != l.Min || l.HasMax && roundTo(l.Max, m.Decimals) != l.Max {
		return l, fault.Invalid("min", "%s is reported with %d decimals. A limit cannot have more.", m.Code, m.Decimals)
	}
	return l, nil
}

// SaveSpecLine adds a test to a draft, or replaces its limits when the method
// is already there.
func (s *Service) SaveSpecLine(actor string, specID, methodID int64, limits Limits) (int64, error) {
	var productID int64
	err := s.db.Update(func(tx *store.Tx) error {
		spec, err := s.draftSpec(tx, actor, specID)
		if err != nil {
			return err
		}
		productID = spec.ProductID
		m, err := s.methods.Get(tx, methodID)
		if err != nil || !m.Active {
			return fault.Invalid("method_id", "Choose an active method.")
		}
		if limits, err = checkLimits(m, limits); err != nil {
			return err
		}
		l, exists := s.specLines.First(tx, func(l SpecLine) bool { return l.SpecID == specID && l.MethodID == methodID })
		l.SpecID, l.MethodID, l.Limits = specID, methodID, limits
		if exists {
			err = s.specLines.Update(tx, &l)
		} else {
			err = s.specLines.Insert(tx, &l)
		}
		if err != nil {
			return err
		}
		return s.log.Add(tx, actor, "set test", "product", productID, fmt.Sprintf("Revision %d, %s: %s", spec.Rev, m.Code, limits.Text()))
	})
	return productID, err
}

// DeleteSpecLine removes a test from a draft.
func (s *Service) DeleteSpecLine(actor string, id int64) (int64, error) {
	var productID int64
	err := s.db.Update(func(tx *store.Tx) error {
		l, err := s.specLines.Get(tx, id)
		if err != nil {
			return err
		}
		spec, err := s.draftSpec(tx, actor, l.SpecID)
		if err != nil {
			return err
		}
		productID = spec.ProductID
		m, err := s.methods.Get(tx, l.MethodID)
		if err != nil {
			return err
		}
		if err := s.specLines.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "removed test", "product", productID, fmt.Sprintf("Revision %d, %s", spec.Rev, m.Code))
	})
	return productID, err
}

// ReleaseSpec puts a draft into force. New samples use it; samples that are
// registered keep their limits.
func (s *Service) ReleaseSpec(actor string, id int64) (int64, error) {
	var productID int64
	err := s.db.Update(func(tx *store.Tx) error {
		spec, err := s.specs.Get(tx, id)
		if err != nil {
			return err
		}
		productID = spec.ProductID
		if spec.Status != SpecDraft {
			return fault.Invalid("", "Revision %d is not a draft.", spec.Rev)
		}
		if contains(spec.Editors, actor) {
			return fault.Denied("You worked on this specification, so another laboratory manager must release it.")
		}
		v, err := s.specView(tx, spec)
		if err != nil {
			return err
		}
		if len(v.Rows) == 0 {
			return fault.Invalid("", "Add at least one test.")
		}
		for _, r := range v.Rows {
			if !r.Method.Active {
				return fault.Invalid("", "Method %s is not active any more.", r.Method.Code)
			}
			if _, err := checkLimits(r.Method, r.Line.Limits); err != nil {
				return err
			}
		}
		for _, old := range s.specs.List(tx, func(x Spec) bool { return x.ProductID == productID && x.Status == SpecReleased }) {
			old.Status = SpecSuperseded
			if err := s.specs.Update(tx, &old); err != nil {
				return err
			}
		}
		spec.Status, spec.ReleasedBy, spec.ReleasedAt = SpecReleased, actor, time.Now().UTC()
		if err := s.specs.Update(tx, &spec); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "released specification", "product", productID, fmt.Sprintf("Revision %d", spec.Rev))
	})
	return productID, err
}
