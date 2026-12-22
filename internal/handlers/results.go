package handlers

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"zenvosoft.com/laboratory-information-management-system/internal/domain"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/fault"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/web"
)

type cell struct {
	Field, Label, Value, Error string
}

type determination struct {
	N     int
	Cells []cell
}

type enterData struct {
	domain.TestRow
	F           *web.Form
	Rows        []determination
	Instruments []web.Option
	Reagents    []web.Option
	Passes      []web.Option
}

var passOptions = []web.Option{{Value: "yes", Label: "Conforms"}, {Value: "no", Label: "Does not conform"}}

func (h *handler) enterData(c *web.Ctx, f *web.Form) (enterData, error) {
	d := enterData{F: f, Passes: passOptions}
	id, err := c.PathID()
	if err != nil {
		return d, err
	}
	if d.TestRow, err = h.svc.TestDetail(id); err != nil {
		return d, err
	}
	instruments, err := h.svc.Instruments()
	if err != nil {
		return d, err
	}
	for _, i := range instruments {
		if i.Active && !i.Late() && strings.EqualFold(i.Type, d.Method.InstrumentType) {
			d.Instruments = append(d.Instruments, web.Option{Value: web.IDString(i.ID), Label: i.Label()})
		}
	}
	reagents, err := h.svc.Reagents(true)
	if err != nil {
		return d, err
	}
	for _, r := range reagents {
		if !r.Late() {
			d.Reagents = append(d.Reagents, web.Option{Value: web.IDString(r.ID), Label: r.Label()})
		}
	}
	if d.Method.Numeric() {
		for n := 1; n <= int(d.Method.Replicates); n++ {
			var row []cell
			for _, in := range d.Method.Fields() {
				name := fmt.Sprintf("r%d_%s", n, in.Name)
				row = append(row, cell{Field: name, Label: in.Label, Value: f.Get(name)})
			}
			d.Rows = append(d.Rows, determination{n, row})
		}
	}
	return d, nil
}

func (h *handler) enterForm(c *web.Ctx) error {
	d, err := h.enterData(c, web.NewForm(nil))
	if err != nil {
		return err
	}
	if len(d.Instruments) == 1 {
		d.F.Values.Set("instrument_id", d.Instruments[0].Value)
	}
	return c.Render("enter", d.Sample.Number()+" "+d.Method.Code, d)
}

func (h *handler) enter(c *web.Ctx) error {
	f := c.Form()
	d, err := h.enterData(c, f)
	if err != nil {
		return err
	}
	e := domain.Entry{TestID: d.Test.ID, InstrumentID: f.ID("instrument_id", "Instrument", d.Method.InstrumentType != ""),
		ReagentID: f.ID("reagent_id", "Reagent", d.Method.NeedsReagent), Note: f.Text("note", "Note", 500, false)}
	if d.Method.Numeric() {
		for i, row := range d.Rows {
			var values []float64
			for j, x := range row.Cells {
				v, ok := domain.ParseNumber(x.Value)
				if !ok {
					d.Rows[i].Cells[j].Error = "Enter a number."
					f.Fail(x.Field, fmt.Sprintf("Determination %d: %s is not a number.", i+1, x.Label))
				}
				values = append(values, v)
			}
			e.Readings = append(e.Readings, values)
		}
	} else {
		e.Pass = f.Choice("pass", "Result", passOptions, true) == "yes"
	}
	if f.OK() {
		out, err := h.svc.Enter(c.Actor(), e)
		if err == nil {
			kind, to := "ok", samplePath(out.SampleID)
			if out.Bad { // saved, but somebody has to act
				kind = "warn"
			}
			if out.Investigation != 0 {
				to = fmt.Sprintf("/investigations/%d", out.Investigation)
			}
			return c.Redirect(to, kind, out.Text)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("enter", d.Sample.Number()+" "+d.Method.Code, d)
}

// parseResults reads an instrument file with a header line. Commas or
// semicolons separate the columns; with semicolons a decimal comma is
// accepted.
func parseResults(raw []byte) ([]domain.FileRow, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		return nil, fault.Invalid("file", "Save the file as UTF-8 text (CSV).")
	}
	raw = bytes.ReplaceAll(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), []byte("\r"), []byte("\n"))
	first, _, _ := strings.Cut(string(raw), "\n")
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	head, err := r.Read()
	if err != nil {
		return nil, fault.Invalid("file", "The file is empty or not a CSV file.")
	}
	at := map[string]int{}
	for i, name := range head {
		at[strings.TrimSpace(name)] = i
	}
	for _, need := range []string{"sample", "method"} {
		if _, ok := at[need]; !ok {
			return nil, fault.Invalid("file", "The first line must name the columns sample and method. %q is missing.", need)
		}
	}
	var out []domain.FileRow
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fault.Invalid("file", "The file cannot be read: %v", err)
		}
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		line, _ := r.FieldPos(0)
		row := domain.FileRow{Row: line, Values: map[string]string{}}
		for name, i := range at {
			if i >= len(rec) {
				continue
			}
			v := strings.TrimSpace(rec[i])
			switch name {
			case "sample":
				row.Sample = v
			case "method":
				row.Method = v
			case "instrument":
				row.Instrument = v
			case "reagent":
				row.Reagent = v
			default:
				row.Values[name] = v
			}
		}
		if out = append(out, row); len(out) > 5000 {
			return nil, fault.Invalid("file", "The file has more than 5000 lines.")
		}
	}
}

func (h *handler) importForm(c *web.Ctx) error {
	return c.Render("import", "Import results", web.NewForm(nil))
}

func (h *handler) importRun(c *web.Ctx) error {
	f := c.Form()
	raw := []byte(f.Get("text"))
	if up, err := c.Upload("file"); err == nil && len(up) > 0 {
		raw = up
	}
	if len(raw) == 0 {
		f.Fail("file", "Choose a file or paste the lines.")
	}
	if f.OK() {
		rows, err := parseResults(raw)
		var out []domain.Outcome
		if err == nil {
			out, err = h.svc.ImportResults(c.Actor(), rows)
		}
		if err == nil {
			bad := 0
			for _, o := range out {
				if o.Bad {
					bad++
				}
			}
			return c.Redirect("/worklist", "ok", fmt.Sprintf("%d results saved, %d of them out of specification or not valid.", len(out), bad))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("import", "Import results", f)
}

func (h *handler) resultCSV(c *web.Ctx) error {
	p := readPeriod(c, 365)
	if !p.F.OK() {
		return formFault(p.F)
	}
	list, err := h.svc.Export(p.From, p.To)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, x := range list {
		r, verdict := x.Attempt.Result, "conforms"
		switch {
		case !r.Valid():
			verdict = "void: " + r.VoidReason
		case !r.Pass:
			verdict = "out of specification"
		}
		kind := "first"
		if r.Retest {
			kind = "retest"
		}
		rows = append(rows, []string{x.Row.Sample.Number(), x.Row.Product.Code, x.Row.Sample.Lot, x.Row.Method.Code, strconv.Itoa(r.MethodRevision), x.Row.Method.Unit,
			strconv.Itoa(r.Attempt), kind, r.Text, domain.Number(r.Mean), domain.Number(r.Spread), x.Row.Test.Limits.Text(), verdict,
			x.Attempt.Instrument.Code, x.Attempt.Reagent.Lot, r.By, web.FormatDateTime(r.CreatedAt), x.Row.Test.AcceptedBy, strings.Join(r.ReadingText(), " | "), r.Note})
	}
	return c.CSV("results.csv", []string{"Sample", "Product", "Lot", "Method", "Method revision", "Unit", "Attempt", "Kind", "Result", "Mean", "Spread %", "Limits", "Verdict",
		"Instrument", "Reagent lot", "Entered by", "Entered at", "Checked by", "Readings", "Note"}, rows)
}

var investigationStates = []web.Option{{Value: "open", Label: "Open"}, {Value: "confirmed", Label: "Confirmed"}, {Value: "error", Label: "Laboratory error"}}

func (h *handler) investigationList(c *web.Ctx) error {
	state := c.Query("state")
	list, err := h.svc.Investigations(state)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 25)
	return c.Render("investigations", "Out of specification", struct {
		State  string
		States []web.Option
		Rows   []domain.InvestigationRow
		Pager  web.Pager
	}{state, investigationStates, items, pager})
}

func (h *handler) investigationShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.InvestigationDetail(id)
	if err != nil {
		return err
	}
	return c.Render("investigation", v.Investigation.Number(), struct {
		domain.InvestigationView
		F *web.Form
	}{v, web.NewForm(map[string]string{"findings": v.Investigation.Findings, "retests": fmt.Sprint(v.Investigation.Retests)})})
}

func (h *handler) investigate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	findings := f.Text("findings", "Findings", 3000, true)
	retests := f.Int("retests", "Retests", 0, 6, false)
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.Investigate(c.Actor(), id, findings, retests); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/investigations/%d", id), "ok", "Findings saved.")
}

func (h *handler) decide(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	decision := f.Choice("decision", "Decision", []web.Option{{Value: "error"}, {Value: "confirmed"}}, true)
	cause := f.Text("cause", "Cause", 1000, true)
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.Decide(c.Actor(), id, decision == "error", cause); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/investigations/%d", id), "ok", "Decision recorded.")
}
