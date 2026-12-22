package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/domain"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/auth"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/fault"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/store"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/web"
)

func (h *handler) registerAPI(app *web.App) {
	app.API("POST /api/v1/samples", auth.Operator, h.apiRegister)
	app.API("GET /api/v1/samples/{number}", auth.Viewer, h.apiSample)
	app.API("POST /api/v1/samples/{number}/results", auth.Operator, h.apiResult)
	app.API("GET /api/v1/worklist", auth.Viewer, h.apiWorklist)
	app.API("GET /api/v1/products/{code}/lots/{lot}", auth.Viewer, h.apiLot)
	app.API("POST /api/v1/controls/{code}/runs", auth.Operator, h.apiControl)
}

func (h *handler) apiRegister(c *web.Ctx) error {
	var in struct {
		Product     string    `json:"product"`
		Type        string    `json:"type"`
		Lot         string    `json:"lot"`
		Point       string    `json:"point"`
		Reference   string    `json:"reference"`
		Description string    `json:"description"`
		TakenAt     time.Time `json:"taken_at"`
		TakenBy     string    `json:"taken_by"`
		Urgent      bool      `json:"urgent"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"type": in.Type, "lot": in.Lot, "point": in.Point, "reference": in.Reference, "description": in.Description, "taken_by": in.TakenBy})
	x := domain.Sample{Type: f.Choice("type", "type", typeOptions(), true), Lot: f.Text("lot", "lot", 60, false), Point: f.Text("point", "point", 60, false),
		Reference: f.Text("reference", "reference", 60, false), Description: f.Text("description", "description", 200, false),
		TakenBy: f.Text("taken_by", "taken_by", 60, false), TakenAt: in.TakenAt.UTC(), Urgent: in.Urgent}
	if !f.OK() {
		return formFault(f)
	}
	if in.TakenAt.IsZero() {
		x.TakenAt = time.Now().UTC()
	}
	if x.TakenBy == "" {
		x.TakenBy = c.Actor()
	}
	products, err := h.svc.Products("", true)
	if err != nil {
		return err
	}
	for _, p := range products {
		if strings.EqualFold(p.Product.Code, in.Product) {
			x.ProductID = p.Product.ID
		}
	}
	if x.ProductID == 0 {
		return fault.Invalid("product", "Product %q does not exist or is not active.", in.Product)
	}
	id, err := h.svc.Register(c.Actor(), x, nil, false)
	if err != nil {
		return err
	}
	return h.apiShow(c, http.StatusCreated, id)
}

type apiTest struct {
	Method    string `json:"method"`
	Status    string `json:"status"`
	Limits    string `json:"limits"`
	Result    string `json:"result,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Verdict   string `json:"verdict,omitempty"`
	EnteredBy string `json:"entered_by,omitempty"`
	CheckedBy string `json:"checked_by,omitempty"`
}

type apiSample struct {
	Number     string     `json:"number"`
	Product    string     `json:"product"`
	Lot        string     `json:"lot"`
	Type       string     `json:"type"`
	Status     string     `json:"status"`
	Verdict    string     `json:"verdict"`
	Revision   int        `json:"certificate_revision"`
	DueAt      *time.Time `json:"due_at"`
	ReportedAt *time.Time `json:"reported_at"`
	Tests      []apiTest  `json:"tests"`
}

func moment(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (h *handler) apiShow(c *web.Ctx, status int, id int64) error {
	v, err := h.svc.SampleDetail(id)
	if err != nil {
		return err
	}
	return c.JSON(status, sampleJSON(v))
}

func sampleJSON(v domain.SampleView) apiSample {
	x := v.Sample
	out := apiSample{x.Number(), v.Product.Code, x.Lot, x.Type, x.Status, x.Verdict, x.CertRev, moment(x.DueAt), moment(x.ReportedAt), []apiTest{}}
	for _, t := range v.Tests {
		a := apiTest{Method: t.Method.Code, Status: t.Test.Status, Limits: t.Test.Limits.Text(), CheckedBy: t.Test.AcceptedBy, Unit: t.Method.Unit}
		// A result is not given out before a second person has checked it.
		if t.Test.Status == domain.TestAccepted {
			a.Result, a.Verdict, a.EnteredBy = t.Current.Result.Text, t.Verdict(), t.Current.Result.By
		}
		out.Tests = append(out.Tests, a)
	}
	return out
}

func sampleID(c *web.Ctx) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(c.R.PathValue("number")), "S"), 10, 64)
	if err != nil || id < 1 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

func (h *handler) apiSample(c *web.Ctx) error {
	id, err := sampleID(c)
	if err != nil {
		return err
	}
	return h.apiShow(c, http.StatusOK, id)
}

// apiResult saves the readings of one method. Each determination is an object
// with the names of the readings, or "value".
func (h *handler) apiResult(c *web.Ctx) error {
	var in struct {
		Method         string               `json:"method"`
		Instrument     string               `json:"instrument"`
		Reagent        string               `json:"reagent_lot"`
		Determinations []map[string]float64 `json:"determinations"`
		Note           string               `json:"note"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len([]rune(in.Note)) > 500 {
		return fault.Invalid("note", "The note can have 500 characters.")
	}
	t, m, err := h.svc.ByNumbers(c.R.PathValue("number"), in.Method)
	if err != nil {
		return err
	}
	if !m.Numeric() {
		return fault.Invalid("method", "%s has no number and must be entered by a person.", m.Code)
	}
	e := domain.Entry{TestID: t.ID, Note: in.Note}
	instruments, err := h.svc.Instruments()
	if err != nil {
		return err
	}
	for _, i := range instruments {
		if strings.EqualFold(i.Code, in.Instrument) {
			e.InstrumentID = i.ID
		}
	}
	reagents, err := h.svc.Reagents(true)
	if err != nil {
		return err
	}
	for _, r := range reagents {
		if in.Reagent != "" && strings.EqualFold(r.Lot, in.Reagent) {
			e.ReagentID = r.ID
		}
	}
	for n, d := range in.Determinations {
		var row []float64
		for _, f := range m.Fields() {
			v, ok := d[f.Name]
			if !ok {
				return fault.Invalid("determinations", "Determination %d: %s is missing.", n+1, f.Name)
			}
			row = append(row, v)
		}
		if len(d) != len(row) {
			return fault.Invalid("determinations", "Determination %d has a reading that %s does not know.", n+1, m.Code)
		}
		e.Readings = append(e.Readings, row)
	}
	out, err := h.svc.Enter(c.Actor(), e)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, map[string]any{"sample": strings.ToUpper(c.R.PathValue("number")), "method": m.Code, "accepted": !out.Bad, "message": out.Text})
}

func (h *handler) apiWorklist(c *web.Ctx) error {
	list, err := h.svc.Worklist(0, "")
	if err != nil {
		return err
	}
	type row struct {
		Sample  string    `json:"sample"`
		Method  string    `json:"method"`
		Product string    `json:"product"`
		Lot     string    `json:"lot"`
		Urgent  bool      `json:"urgent"`
		DueAt   time.Time `json:"due_at"`
	}
	out := []row{}
	for _, r := range list {
		if q := c.Query("method"); q == "" || strings.EqualFold(q, r.Method.Code) {
			out = append(out, row{r.Sample.Number(), r.Method.Code, r.Product.Code, r.Sample.Lot, r.Sample.Urgent, r.Sample.DueAt})
		}
	}
	return c.JSON(http.StatusOK, out)
}

// apiLot answers whether every sample of a lot is reported and conforms.
func (h *handler) apiLot(c *web.Ctx) error {
	p, list, err := h.svc.LotSamples(c.R.PathValue("code"), c.R.PathValue("lot"))
	if err != nil {
		return err
	}
	out := struct {
		Product  string      `json:"product"`
		Lot      string      `json:"lot"`
		Conforms bool        `json:"conforms"`
		Reason   string      `json:"reason"`
		Samples  []apiSample `json:"samples"`
	}{p.Code, c.R.PathValue("lot"), len(list) > 0, "", []apiSample{}}
	if len(list) == 0 {
		out.Reason = "There is no sample of this lot."
	}
	for _, r := range list {
		v, err := h.svc.SampleDetail(r.Sample.ID)
		if err != nil {
			return err
		}
		out.Samples = append(out.Samples, sampleJSON(v))
		switch {
		case r.Sample.Status != domain.SampleReported:
			out.Conforms, out.Reason = false, r.Sample.Number()+" is not reported."
		case r.Sample.Verdict != domain.VerdictConforms:
			out.Conforms, out.Reason = false, r.Sample.Number()+": "+r.Sample.VerdictText()+"."
		}
	}
	return c.JSON(http.StatusOK, out)
}

func (h *handler) apiControl(c *web.Ctx) error {
	var in struct {
		Instrument string   `json:"instrument"`
		Value      *float64 `json:"value"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Value == nil {
		return fault.Invalid("value", "Send the measured value.")
	}
	controls, err := h.svc.Controls()
	if err != nil {
		return err
	}
	var controlID, instrumentID int64
	for _, x := range controls {
		if strings.EqualFold(x.Control.Code, c.R.PathValue("code")) {
			controlID = x.Control.ID
		}
	}
	if controlID == 0 {
		return store.ErrNotFound
	}
	instruments, err := h.svc.Instruments()
	if err != nil {
		return err
	}
	for _, i := range instruments {
		if strings.EqualFold(i.Code, in.Instrument) {
			instrumentID = i.ID
		}
	}
	run, err := h.svc.Measure(c.Actor(), controlID, instrumentID, *in.Value)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, map[string]any{"z": run.Z, "passed": run.Rejected == "", "rule": run.Rejected, "warning": run.Warning})
}
