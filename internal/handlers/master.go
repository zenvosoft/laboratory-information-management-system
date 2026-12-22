package handlers

import (
	"fmt"
	"strconv"

	"zenvosoft.com/laboratory-information-management-system/internal/domain"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/audit"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/web"
)

func (h *handler) controlList(c *web.Ctx) error {
	list, err := h.svc.Controls()
	if err != nil {
		return err
	}
	return c.Render("controls", "Control charts", list)
}

type controlForm struct {
	F       *web.Form
	New     bool
	Methods []web.Option
}

func (h *handler) controlForm(f *web.Form, isNew bool) (controlForm, error) {
	d := controlForm{F: f, New: isNew}
	methods, err := h.svc.Methods("", true)
	for _, m := range methods {
		if m.Numeric() && m.InstrumentType != "" {
			d.Methods = append(d.Methods, web.Option{Value: web.IDString(m.ID), Label: m.Label()})
		}
	}
	return d, err
}

func (h *handler) controlNew(c *web.Ctx) error {
	d, err := h.controlForm(web.NewForm(nil), true)
	if err != nil {
		return err
	}
	return c.Render("control_form", "Add control", d)
}

func (h *handler) controlEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ControlDetail(id, 0)
	if err != nil {
		return err
	}
	x := v.Control
	d, err := h.controlForm(web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "lot": x.Lot, "method_id": web.IDString(x.MethodID),
		"target": domain.Number(x.Target), "sd": domain.Number(x.SD), "active": web.Checked(x.Active)}), false)
	if err != nil {
		return err
	}
	return c.Render("control_form", "Edit control", d)
}

func (h *handler) controlSave(c *web.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Control{
		Code:     f.Text("code", "Code", 30, true),
		Name:     f.Text("name", "Name", 100, true),
		Lot:      f.Text("lot", "Lot", 60, true),
		MethodID: f.ID("method_id", "Method", true),
		Target:   f.Float("target", "Target", -1e9, 1e9, true),
		SD:       f.Float("sd", "Standard deviation", 0, 1e9, true),
		Active:   f.Bool("active"),
	}
	x.ID = id
	if f.OK() {
		saved, err := h.svc.SaveControl(c.Actor(), x)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/controls/%d", saved), "ok", "Control saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := h.controlForm(f, id == 0)
	if err != nil {
		return err
	}
	return c.RenderInvalid("control_form", "Control", d)
}

func (h *handler) controlShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	chosen, _ := strconv.ParseInt(c.Query("instrument"), 10, 64)
	v, err := h.svc.ControlDetail(id, max(chosen, 0))
	if err != nil {
		return err
	}
	instruments, err := h.svc.Instruments()
	if err != nil {
		return err
	}
	var options []web.Option
	for _, i := range instruments {
		if i.Active && !i.Late() && i.Type == v.Method.InstrumentType {
			options = append(options, web.Option{Value: web.IDString(i.ID), Label: i.Label()})
		}
	}
	shown := v.Runs
	if len(shown) > 40 {
		shown = shown[len(shown)-40:]
	}
	var values []float64
	var classes, titles []string
	for _, r := range shown {
		class := "ok"
		if r.Run.Rejected != "" {
			class = "bad"
		} else if r.Run.Warning {
			class = "warn"
		}
		values, classes = append(values, r.Run.Value), append(classes, class)
		titles = append(titles, fmt.Sprintf("%s, z %s, %s", domain.Number(r.Run.Value), r.Run.ZText(), web.FormatDateTime(r.Run.CreatedAt)))
	}
	t, s := v.Control.Target, v.Control.SD
	drawn := draw(values, classes, titles, []mark{{t + 3*s, "+3 SD", "limit"}, {t + 2*s, "+2 SD", "warnline"}, {t, "target", "middle"}, {t - 2*s, "-2 SD", "warnline"}, {t - 3*s, "-3 SD", "limit"}})
	newest := make([]domain.RunRow, 0, len(shown))
	for i := len(shown) - 1; i >= 0; i-- {
		newest = append(newest, shown[i])
	}
	return c.Render("control", v.Control.Label(), struct {
		domain.ControlView
		F           *web.Form
		Instruments []web.Option
		Chart       chart
		Newest      []domain.RunRow
	}{v, web.NewForm(map[string]string{"instrument_id": web.IDString(v.Chosen)}), options, drawn, newest})
}

func (h *handler) controlRun(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	instrument := f.ID("instrument_id", "Instrument", true)
	value := f.Float("value", "Value", -1e9, 1e9, true)
	if !f.OK() {
		return formFault(f)
	}
	run, err := h.svc.Measure(c.Actor(), id, instrument, value)
	if err != nil {
		return err
	}
	to := fmt.Sprintf("/controls/%d?instrument=%d", id, instrument)
	if run.Rejected != "" {
		return c.Redirect(to, "warn", "Saved and rejected. "+run.Rejected+". The instrument is blocked for this method until a new control passes.")
	}
	return c.Redirect(to, "ok", "Control passed, z "+run.ZText()+".")
}

func (h *handler) runCorrect(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	action := f.Text("action", "Action", 500, true)
	if !f.OK() {
		return formFault(f)
	}
	control, err := h.svc.Correct(c.Actor(), id, action)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/controls/%d", control), "ok", "Saved. Measure the control again.")
}

func (h *handler) productList(c *web.Ctx) error {
	q := c.Query("q")
	list, err := h.svc.Products(q, false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 50)
	return c.Render("products", "Products", struct {
		Q     string
		Rows  []domain.ProductRow
		Pager web.Pager
	}{q, items, pager})
}

type simpleForm struct {
	F  *web.Form
	ID int64
}

func (h *handler) productNew(c *web.Ctx) error {
	return c.Render("product_form", "Add product", simpleForm{F: web.NewForm(nil)})
}

func (h *handler) productEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ProductDetail(id)
	if err != nil {
		return err
	}
	return c.Render("product_form", "Edit product", simpleForm{web.NewForm(map[string]string{"code": v.Product.Code, "name": v.Product.Name, "active": web.Checked(v.Product.Active)}), id})
}

func (h *handler) productSave(c *web.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	p := domain.Product{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), Active: f.Bool("active")}
	p.ID = id
	if f.OK() {
		saved, err := h.svc.SaveProduct(c.Actor(), p)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/products/%d", saved), "ok", "Product saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("product_form", "Product", simpleForm{f, id})
}

func (h *handler) productShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ProductDetail(id)
	if err != nil {
		return err
	}
	methods, err := h.svc.Methods("", true)
	if err != nil {
		return err
	}
	var options []web.Option
	for _, m := range methods {
		label := m.Label()
		if m.Unit != "" {
			label += ", " + m.Unit
		}
		options = append(options, web.Option{Value: web.IDString(m.ID), Label: label})
	}
	return c.Render("product", v.Product.Label(), struct {
		domain.ProductView
		F       *web.Form
		Methods []web.Option
	}{v, web.NewForm(nil), options})
}

// productAct runs an action that returns to the product page.
func (h *handler) productAct(c *web.Ctx, message string, do func(id int64, f *web.Form) (int64, error)) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	product, err := do(id, c.Form())
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/products/%d", product), "ok", message)
}

func (h *handler) specNew(c *web.Ctx) error {
	return h.productAct(c, "Draft started. Samples use the released revision until this one is released.", func(id int64, f *web.Form) (int64, error) {
		change := f.Text("change", "What changes and why", 500, true)
		if !f.OK() {
			return 0, formFault(f)
		}
		return id, h.svc.NewSpec(c.Actor(), id, change)
	})
}

func (h *handler) specLine(c *web.Ctx) error {
	return h.productAct(c, "Test saved.", func(id int64, f *web.Form) (int64, error) {
		method := f.ID("method_id", "Method", true)
		l := domain.Limits{
			HasMin: f.Get("min") != "", Min: f.Float("min", "Lower limit", -1e12, 1e12, false),
			HasMax: f.Get("max") != "", Max: f.Float("max", "Upper limit", -1e12, 1e12, false),
			Expect: f.Text("expect", "Description", 200, false),
		}
		if !f.OK() {
			return 0, formFault(f)
		}
		return h.svc.SaveSpecLine(c.Actor(), id, method, l)
	})
}

func (h *handler) specLineDelete(c *web.Ctx) error {
	return h.productAct(c, "Test removed.", func(id int64, _ *web.Form) (int64, error) { return h.svc.DeleteSpecLine(c.Actor(), id) })
}

func (h *handler) specRelease(c *web.Ctx) error {
	return h.productAct(c, "Released. New samples use this specification.", func(id int64, _ *web.Form) (int64, error) { return h.svc.ReleaseSpec(c.Actor(), id) })
}

func (h *handler) methodList(c *web.Ctx) error {
	q := c.Query("q")
	list, err := h.svc.Methods(q, false)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 50)
	return c.Render("methods", "Methods", struct {
		Q     string
		Items []domain.Method
		Pager web.Pager
	}{q, items, pager})
}

func (h *handler) methodShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	m, history, err := h.svc.Method(id)
	if err != nil {
		return err
	}
	return c.Render("method", m.Label(), struct {
		M       domain.Method
		History []audit.Entry
	}{m, history})
}

var kindOptions = []web.Option{{Value: domain.KindNumber, Label: "Number"}, {Value: domain.KindCheck, Label: "Conforms or not"}}

type methodForm struct {
	F     *web.Form
	ID    int64
	Kinds []web.Option
}

func (h *handler) methodNew(c *web.Ctx) error {
	return c.Render("method_form", "Add method", methodForm{web.NewForm(map[string]string{"kind": domain.KindNumber, "decimals": "2", "replicates": "1", "hours": "24"}), 0, kindOptions})
}

func (h *handler) methodEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	m, _, err := h.svc.Method(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"code": m.Code, "name": m.Name, "reference": m.Reference, "kind": m.Kind, "unit": m.Unit, "inputs": m.InputText(), "formula": m.Formula,
		"decimals": fmt.Sprint(m.Decimals), "loq": number(m.LOQ), "replicates": fmt.Sprint(m.Replicates), "max_spread": number(m.MaxSpread), "hours": fmt.Sprint(m.Hours),
		"instrument_type": m.InstrumentType, "needs_reagent": web.Checked(m.NeedsReagent), "control_hours": fmt.Sprint(m.ControlHours), "active": web.Checked(m.Active)})
	return c.Render("method_form", "Edit method", methodForm{f, id, kindOptions})
}

func (h *handler) methodSave(c *web.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	m := domain.Method{
		Code:           f.Text("code", "Code", 30, true),
		Name:           f.Text("name", "Name", 100, true),
		Reference:      f.Text("reference", "Reference", 100, false),
		Kind:           f.Choice("kind", "Result", kindOptions, true),
		Unit:           f.Text("unit", "Unit", 20, false),
		Formula:        f.Text("formula", "Formula", 300, false),
		Decimals:       f.Int("decimals", "Decimals", 0, 6, false),
		LOQ:            f.Float("loq", "Limit of quantification", 0, 1e9, false),
		Replicates:     max(1, f.Int("replicates", "Determinations", 1, 6, false)),
		MaxSpread:      f.Float("max_spread", "Largest difference", 0, 1000, false),
		Hours:          f.Int("hours", "Turnaround", 0, 10000, true),
		InstrumentType: f.Text("instrument_type", "Instrument type", 40, false),
		NeedsReagent:   f.Bool("needs_reagent"),
		ControlHours:   f.Int("control_hours", "Control", 0, 10000, false),
		Active:         f.Bool("active"),
	}
	m.ID = id
	inputs, err := domain.ParseInputs(f.Text("inputs", "Readings", 2000, false))
	if err != nil {
		f.Fail("inputs", "Readings: "+err.Error()+".")
	}
	m.Inputs = inputs
	if f.OK() {
		saved, err := h.svc.SaveMethod(c.Actor(), m)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/methods/%d", saved), "ok", "Method saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("method_form", "Method", methodForm{f, id, kindOptions})
}

func (h *handler) equipment(c *web.Ctx) error {
	instruments, err := h.svc.Instruments()
	if err != nil {
		return err
	}
	reagents, err := h.svc.Reagents(false)
	if err != nil {
		return err
	}
	return c.Render("equipment", "Instruments and reagents", struct {
		Instruments []domain.Instrument
		Reagents    []domain.Reagent
	}{instruments, reagents})
}

func (h *handler) instrumentNew(c *web.Ctx) error {
	return c.Render("instrument_form", "Add instrument", simpleForm{F: web.NewForm(nil)})
}

func (h *handler) instrumentEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	i, err := h.svc.Instrument(id)
	if err != nil {
		return err
	}
	return c.Render("instrument_form", "Edit instrument", simpleForm{web.NewForm(map[string]string{"code": i.Code, "name": i.Name, "type": i.Type,
		"due_at": web.FormatDate(i.DueAt), "note": i.Note, "active": web.Checked(i.Active)}), id})
}

func (h *handler) instrumentSave(c *web.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	i := domain.Instrument{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), Type: f.Text("type", "Type", 40, true),
		DueAt: f.Date("due_at", "Calibration valid to", true).UTC(), Note: f.Text("note", "Note", 300, false), Active: f.Bool("active")}
	i.ID = id
	if f.OK() {
		err := h.svc.SaveInstrument(c.Actor(), i)
		if err == nil {
			return c.Redirect("/equipment", "ok", "Instrument saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("instrument_form", "Instrument", simpleForm{f, id})
}

func (h *handler) reagentNew(c *web.Ctx) error {
	return c.Render("reagent_form", "Add reagent", simpleForm{F: web.NewForm(nil)})
}

func (h *handler) reagentEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	r, err := h.svc.Reagent(id)
	if err != nil {
		return err
	}
	return c.Render("reagent_form", "Edit reagent", simpleForm{web.NewForm(map[string]string{"name": r.Name, "lot": r.Lot, "expires": web.FormatDate(r.Expires),
		"note": r.Note, "active": web.Checked(r.Active)}), id})
}

func (h *handler) reagentSave(c *web.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	r := domain.Reagent{Name: f.Text("name", "Name", 100, true), Lot: f.Text("lot", "Lot", 60, true), Expires: f.Date("expires", "Use until", true).UTC(),
		Note: f.Text("note", "Note", 300, false), Active: f.Bool("active")}
	r.ID = id
	if f.OK() {
		err := h.svc.SaveReagent(c.Actor(), r)
		if err == nil {
			return c.Redirect("/equipment", "ok", "Reagent saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("reagent_form", "Reagent", simpleForm{f, id})
}
