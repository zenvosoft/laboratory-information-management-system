package handlers

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"zenvosoft.com/laboratory-information-management-system/internal/domain"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/auth"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/web"
)

func stateOptions() []web.Option {
	out := []web.Option{{Value: "active", Label: "In the laboratory"}, {Value: "overdue", Label: "Overdue"}, {Value: "urgent", Label: "Urgent"}}
	for _, s := range domain.SampleStates {
		out = append(out, web.Option{Value: s, Label: domain.StateLabel(s)})
	}
	return out
}

func (h *handler) sampleList(c *web.Ctx) error {
	q, state := c.Query("q"), c.Query("state")
	list, err := h.svc.Samples(q, state)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("samples", "Samples", struct {
		Q, State string
		States   []web.Option
		Rows     []domain.SampleRow
		Pager    web.Pager
		Export   string
	}{q, state, stateOptions(), items, pager, "/samples.csv?" + url.Values{"q": {q}, "state": {state}}.Encode()})
}

func (h *handler) sampleCSV(c *web.Ctx) error {
	list, err := h.svc.Samples(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		x, urgent := r.Sample, ""
		if x.Urgent {
			urgent = "urgent"
		}
		rows = append(rows, []string{x.Number(), x.Type, r.Product.Code, r.Product.Name, x.Description, x.Lot, x.Point, x.Reference, urgent,
			web.FormatDateTime(x.TakenAt), x.TakenBy, web.FormatDateTime(x.ReceivedAt), x.ReceivedBy, web.FormatDateTime(x.DueAt), x.StateText(), x.VerdictText(),
			strconv.Itoa(r.Done), strconv.Itoa(r.Tests), web.FormatDateTime(x.ReportedAt), x.ReportedBy, x.Location})
	}
	return c.CSV("samples.csv", []string{"Sample", "Type", "Product", "Name", "Description", "Lot", "Sampling point", "Reference", "Priority", "Taken at", "Taken by",
		"Received at", "Received by", "Due at", "Status", "Verdict", "Tests finished", "Tests", "Reported at", "Reported by", "Location"}, rows)
}

type methodBox struct {
	Field, Label string
	On           bool
}

type sampleForm struct {
	F        *web.Form
	Products []web.Option
	Types    []web.Option
	Methods  []methodBox
}

func typeOptions() []web.Option {
	var out []web.Option
	for _, t := range domain.SampleTypes {
		out = append(out, web.Option{Value: t, Label: t})
	}
	return out
}

func (h *handler) sampleForm(f *web.Form) (sampleForm, []domain.Method, error) {
	d := sampleForm{F: f, Types: typeOptions()}
	products, err := h.svc.Products("", true)
	if err != nil {
		return d, nil, err
	}
	for _, p := range products {
		if p.Released.ID != 0 {
			d.Products = append(d.Products, web.Option{Value: web.IDString(p.Product.ID), Label: p.Product.Label()})
		}
	}
	methods, err := h.svc.Methods("", true)
	if err != nil {
		return d, nil, err
	}
	for _, m := range methods {
		name := fmt.Sprintf("method_%d", m.ID)
		d.Methods = append(d.Methods, methodBox{name, m.Label(), f.Bool(name)})
	}
	return d, methods, nil
}

func (h *handler) sampleNew(c *web.Ctx) error {
	d, _, err := h.sampleForm(web.NewForm(map[string]string{"product_id": c.Query("product"), "received": "on", "taken_by": c.Actor()}))
	if err != nil {
		return err
	}
	return c.Render("sample_form", "Register a sample", d)
}

func (h *handler) sampleAdd(c *web.Ctx) error {
	f := c.Form()
	d, methods, err := h.sampleForm(f)
	if err != nil {
		return err
	}
	x := domain.Sample{
		ProductID:   f.ID("product_id", "Product", false),
		Type:        f.Choice("type", "Type", d.Types, true),
		Description: f.Text("description", "Description", 200, false),
		Lot:         f.Text("lot", "Lot", 60, false),
		Point:       f.Text("point", "Sampling point", 60, false),
		Reference:   f.Text("reference", "Reference", 60, false),
		TakenAt:     f.DateTime("taken_at", "Taken at", true).UTC(),
		TakenBy:     f.Text("taken_by", "Taken by", 60, true),
		Location:    f.Text("location", "Location", 60, false),
		Urgent:      f.Bool("urgent"),
	}
	var extra []int64
	for _, m := range methods {
		if f.Bool(fmt.Sprintf("method_%d", m.ID)) {
			extra = append(extra, m.ID)
		}
	}
	if f.OK() {
		id, err := h.svc.Register(c.Actor(), x, extra, f.Bool("received"))
		if err == nil {
			return c.Redirect(samplePath(id), "ok", "Sample registered. Print the label and stick it on the container.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("sample_form", "Register a sample", d)
}

func (h *handler) sample(c *web.Ctx) (domain.SampleView, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.SampleView{}, err
	}
	return h.svc.SampleDetail(id)
}

func (h *handler) sampleShow(c *web.Ctx) error {
	v, err := h.sample(c)
	if err != nil {
		return err
	}
	methods, err := h.svc.Methods("", true)
	if err != nil {
		return err
	}
	have := map[int64]bool{}
	waiting := 0
	for _, t := range v.Tests {
		have[t.Method.ID] = t.Test.Status != domain.TestSkipped
		if t.Test.Status == domain.TestEntered && t.Current.Result.By != c.Actor() {
			waiting++
		}
	}
	var more []web.Option
	for _, m := range methods {
		if !have[m.ID] {
			more = append(more, web.Option{Value: web.IDString(m.ID), Label: m.Label()})
		}
	}
	return c.Render("sample", v.Sample.Number(), struct {
		domain.SampleView
		F       *web.Form
		More    []web.Option
		Waiting int // results this user can check
	}{v, web.NewForm(nil), more, waiting})
}

// bars39 encodes a sample number as Code 39: nine elements a character, the
// wide ones three times as wide, bars and gaps in turn, one narrow gap between
// characters.
func bars39(text string) (bars []chartDot, width float64) {
	codes := map[rune]string{'0': "000110100", '1': "100100001", '2': "001100001", '3': "101100000", '4': "000110001", '5': "100110000",
		'6': "001110000", '7': "000100101", '8': "100100100", '9': "001100100", 'S': "001000110", '*': "010010100"}
	x := 10.0 // quiet zone
	for _, ch := range "*" + text + "*" {
		for i, e := range codes[ch] {
			w := 1.0
			if e == '1' {
				w = 3
			}
			if i%2 == 0 {
				bars = append(bars, chartDot{X: x, Y: w}) // Y is the width of the bar
			}
			x += w
		}
		x++
	}
	return bars, x + 9
}

func (h *handler) sampleLabel(c *web.Ctx) error {
	v, err := h.sample(c)
	if err != nil {
		return err
	}
	bars, width := bars39(v.Sample.Number())
	return c.Render("label", "Label "+v.Sample.Number(), struct {
		domain.SampleView
		Bars  []chartDot
		Width float64
	}{v, bars, width})
}

func (h *handler) certificate(c *web.Ctx) error {
	v, err := h.sample(c)
	if err != nil {
		return err
	}
	if v.Sample.Status != domain.SampleReported {
		return c.Redirect(samplePath(v.Sample.ID), "error", "There is no certificate until the sample is reported.")
	}
	return c.Render("certificate", "Certificate "+v.Sample.Number(), v)
}

// act runs a sample action that comes from a small form.
func (h *handler) act(c *web.Ctx, message string, do func(id int64, f *web.Form) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := do(id, c.Form()); err != nil {
		return err
	}
	return c.Redirect(samplePath(id), "ok", message)
}

// reasoned is act with one text field.
func (h *handler) reasoned(c *web.Ctx, message, name, label string, required bool, do func(actor string, id int64, text string) error) error {
	return h.act(c, message, func(id int64, f *web.Form) error {
		text := f.Text(name, label, 500, required)
		if !f.OK() {
			return formFault(f)
		}
		return do(c.Actor(), id, text)
	})
}

func (h *handler) sampleReceive(c *web.Ctx) error {
	return h.act(c, "Received. The time runs from now.", func(id int64, f *web.Form) error {
		condition := f.Text("condition", "Condition", 200, true)
		location := f.Text("location", "Location", 60, false)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.Receive(c.Actor(), id, condition, location)
	})
}

func (h *handler) sampleMove(c *web.Ctx) error {
	return h.act(c, "Location saved.", func(id int64, f *web.Form) error {
		location := f.Text("location", "Location", 60, true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.Move(c.Actor(), id, location)
	})
}

func (h *handler) sampleTest(c *web.Ctx) error {
	return h.act(c, "Test added.", func(id int64, f *web.Form) error {
		method := f.ID("method_id", "Method", true)
		if !f.OK() {
			return formFault(f)
		}
		return h.svc.AddTest(c.Actor(), id, method)
	})
}

func (h *handler) sampleAccept(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	n, err := h.svc.AcceptAll(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(samplePath(id), "ok", fmt.Sprintf("%d results checked.", n))
}

func (h *handler) sampleReport(c *web.Ctx) error {
	return h.reasoned(c, "Reported.", "comment", "Comment", false, h.svc.Report)
}

func (h *handler) sampleReopen(c *web.Ctx) error {
	return h.reasoned(c, "Reopened. The certificate is not valid any more.", "reason", "Reason", true, h.svc.Reopen)
}

func (h *handler) sampleCancel(c *web.Ctx) error {
	return h.reasoned(c, "Sample cancelled.", "reason", "Reason", true, h.svc.Cancel)
}

func (h *handler) sampleDispose(c *web.Ctx) error {
	return h.reasoned(c, "Disposal recorded.", "reason", "Reason", false, h.svc.Dispose)
}

func (h *handler) worklist(c *web.Ctx) error {
	methodID, _ := strconv.ParseInt(c.Query("method"), 10, 64)
	mine := c.Query("mine") == "1"
	person := ""
	if mine {
		person = c.Actor()
	}
	list, err := h.svc.Worklist(max(methodID, 0), person)
	if err != nil {
		return err
	}
	methods, err := h.svc.Methods("", true)
	if err != nil {
		return err
	}
	var options []web.Option
	for _, m := range methods {
		options = append(options, web.Option{Value: web.IDString(m.ID), Label: m.Label()})
	}
	items, pager := web.Paginate(c, list, 50)
	return c.Render("worklist", "Worklist", struct {
		Method  string
		Mine    bool
		Methods []web.Option
		Rows    []domain.TestRow
		Pager   web.Pager
	}{c.Query("method"), mine, options, items, pager})
}

// testAct runs an action on a test and returns to its sample.
func (h *handler) testAct(c *web.Ctx, message string, do func(id int64, f *web.Form) (int64, error)) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	sample, err := do(id, c.Form())
	if err != nil {
		return err
	}
	return c.Redirect(samplePath(sample), "ok", message)
}

func (h *handler) accept(c *web.Ctx) error {
	return h.testAct(c, "Result checked.", func(id int64, _ *web.Form) (int64, error) { return h.svc.Accept(c.Actor(), id) })
}

func (h *handler) returnResult(c *web.Ctx) error {
	return h.testAct(c, "Result voided. The test is open again.", func(id int64, f *web.Form) (int64, error) {
		reason := f.Text("reason", "Reason", 500, true)
		if !f.OK() {
			return 0, formFault(f)
		}
		return h.svc.Return(c.Actor(), id, reason)
	})
}

func (h *handler) skip(c *web.Ctx) error {
	return h.testAct(c, "Test left out.", func(id int64, f *web.Form) (int64, error) {
		reason := f.Text("reason", "Reason", 500, true)
		if !f.OK() {
			return 0, formFault(f)
		}
		return h.svc.SkipTest(c.Actor(), id, reason)
	})
}

// assign lets an analyst take a test. A laboratory manager can give it to
// somebody else.
func (h *handler) assign(c *web.Ctx) error {
	return h.testAct(c, "Assignment saved.", func(id int64, f *web.Form) (int64, error) {
		name := f.Text("name", "Name", 60, false)
		if !f.OK() {
			return 0, formFault(f)
		}
		if !c.User.Can(auth.Supervisor) && !strings.EqualFold(name, c.Actor()) {
			name = c.Actor()
		}
		return h.svc.Assign(c.Actor(), id, name)
	})
}
