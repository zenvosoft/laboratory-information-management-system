// Package handlers connects HTTP routes to the laboratory service.
package handlers

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/laboratory-information-management-system/internal/domain"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/auth"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/fault"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.board)
	app.Page("GET /find", auth.Viewer, h.find)

	app.Page("GET /samples", auth.Viewer, h.sampleList)
	app.Page("GET /samples.csv", auth.Viewer, h.sampleCSV)
	app.Page("GET /samples/new", auth.Operator, h.sampleNew)
	app.Page("POST /samples/new", auth.Operator, h.sampleAdd)
	app.Page("GET /samples/{id}", auth.Viewer, h.sampleShow)
	app.Page("GET /samples/{id}/label", auth.Viewer, h.sampleLabel)
	app.Page("GET /samples/{id}/certificate", auth.Viewer, h.certificate)
	app.Page("POST /samples/{id}/receive", auth.Operator, h.sampleReceive)
	app.Page("POST /samples/{id}/move", auth.Operator, h.sampleMove)
	app.Page("POST /samples/{id}/test", auth.Operator, h.sampleTest)
	app.Page("POST /samples/{id}/accept", auth.Operator, h.sampleAccept)
	app.Page("POST /samples/{id}/report", auth.Supervisor, h.sampleReport)
	app.Page("POST /samples/{id}/reopen", auth.Supervisor, h.sampleReopen)
	app.Page("POST /samples/{id}/cancel", auth.Supervisor, h.sampleCancel)
	app.Page("POST /samples/{id}/dispose", auth.Operator, h.sampleDispose)

	app.Page("GET /worklist", auth.Viewer, h.worklist)
	app.Page("GET /tests/{id}/enter", auth.Operator, h.enterForm)
	app.Page("POST /tests/{id}/enter", auth.Operator, h.enter)
	app.Page("POST /tests/{id}/assign", auth.Operator, h.assign)
	app.Page("POST /tests/{id}/accept", auth.Operator, h.accept)
	app.Page("POST /tests/{id}/return", auth.Supervisor, h.returnResult)
	app.Page("POST /tests/{id}/skip", auth.Supervisor, h.skip)
	app.Page("GET /import", auth.Operator, h.importForm)
	app.Page("POST /import", auth.Operator, h.importRun)
	app.Page("GET /results.csv", auth.Viewer, h.resultCSV)

	app.Page("GET /investigations", auth.Viewer, h.investigationList)
	app.Page("GET /investigations/{id}", auth.Viewer, h.investigationShow)
	app.Page("POST /investigations/{id}/findings", auth.Supervisor, h.investigate)
	app.Page("POST /investigations/{id}/decide", auth.Supervisor, h.decide)

	app.Page("GET /controls", auth.Viewer, h.controlList)
	app.Page("GET /controls/new", auth.Supervisor, h.controlNew)
	app.Page("POST /controls/new", auth.Supervisor, h.controlSave)
	app.Page("GET /controls/{id}", auth.Viewer, h.controlShow)
	app.Page("GET /controls/{id}/edit", auth.Supervisor, h.controlEdit)
	app.Page("POST /controls/{id}/edit", auth.Supervisor, h.controlSave)
	app.Page("POST /controls/{id}/run", auth.Operator, h.controlRun)
	app.Page("POST /runs/{id}/correct", auth.Operator, h.runCorrect)
	app.Page("GET /trends", auth.Viewer, h.trends)

	app.Page("GET /products", auth.Viewer, h.productList)
	app.Page("GET /products/new", auth.Supervisor, h.productNew)
	app.Page("POST /products/new", auth.Supervisor, h.productSave)
	app.Page("GET /products/{id}", auth.Viewer, h.productShow)
	app.Page("GET /products/{id}/edit", auth.Supervisor, h.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, h.productSave)
	app.Page("POST /products/{id}/spec", auth.Supervisor, h.specNew)
	app.Page("POST /specs/{id}/line", auth.Supervisor, h.specLine)
	app.Page("POST /specs/{id}/release", auth.Supervisor, h.specRelease)
	app.Page("POST /speclines/{id}/delete", auth.Supervisor, h.specLineDelete)

	app.Page("GET /methods", auth.Viewer, h.methodList)
	app.Page("GET /methods/new", auth.Supervisor, h.methodNew)
	app.Page("POST /methods/new", auth.Supervisor, h.methodSave)
	app.Page("GET /methods/{id}", auth.Viewer, h.methodShow)
	app.Page("GET /methods/{id}/edit", auth.Supervisor, h.methodEdit)
	app.Page("POST /methods/{id}/edit", auth.Supervisor, h.methodSave)

	app.Page("GET /equipment", auth.Viewer, h.equipment)
	app.Page("GET /instruments/new", auth.Supervisor, h.instrumentNew)
	app.Page("POST /instruments/new", auth.Supervisor, h.instrumentSave)
	app.Page("GET /instruments/{id}/edit", auth.Supervisor, h.instrumentEdit)
	app.Page("POST /instruments/{id}/edit", auth.Supervisor, h.instrumentSave)
	app.Page("GET /reagents/new", auth.Operator, h.reagentNew)
	app.Page("POST /reagents/new", auth.Operator, h.reagentSave)
	app.Page("GET /reagents/{id}/edit", auth.Operator, h.reagentEdit)
	app.Page("POST /reagents/{id}/edit", auth.Operator, h.reagentSave)

	app.Page("GET /reports", auth.Viewer, h.reports)
	app.Page("GET /settings", auth.Supervisor, h.settingsForm)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)

	h.registerAPI(app)
}

// formFault turns the errors of a small form into one message.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

func samplePath(id int64) string { return fmt.Sprintf("/samples/%d", id) }

func number(v float64) string {
	if v == 0 {
		return ""
	}
	return domain.Number(v)
}

// pathID reads the ID of an edit page and gives 0 on a page for a new record.
func pathID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

func (h *handler) board(c *web.Ctx) error {
	b, err := h.svc.Board()
	if err != nil {
		return err
	}
	return c.Render("board", "Overview", b)
}

// find opens a sample by the number that a barcode scanner types.
func (h *handler) find(c *web.Ctx) error {
	q := strings.ToUpper(c.Query("q"))
	if id, err := strconv.ParseInt(strings.TrimPrefix(q, "S"), 10, 64); err == nil && id > 0 && strings.HasPrefix(q, "S") {
		if _, err := h.svc.SampleDetail(id); err == nil {
			return c.Redirect(samplePath(id), "", "")
		}
	}
	return h.sampleList(c)
}

// Period fields shared by reports, trends and exports.
type period struct {
	F        *web.Form
	From, To time.Time // To is the day after the last one
}

func readPeriod(c *web.Ctx, days int) period {
	now := time.Now()
	f := web.NewForm(map[string]string{"from": c.Query("from"), "to": c.Query("to")})
	if f.Get("from") == "" {
		f.Values.Set("from", web.FormatDate(now.AddDate(0, 0, 1-days)))
	}
	if f.Get("to") == "" {
		f.Values.Set("to", web.FormatDate(now))
	}
	p := period{F: f, From: f.Date("from", "From", true), To: f.Date("to", "To", true)}
	if f.OK() && p.To.Before(p.From) {
		f.Fail("to", "The end date is before the start date.")
	}
	p.To = p.To.AddDate(0, 0, 1)
	return p
}

// chart is a line chart with limit lines, drawn as SVG by the template.
type chart struct {
	W, H  float64
	Path  string
	Lines []chartLine
	Dots  []chartDot
}

type chartLine struct {
	Y     float64
	Label string
	Class string
}

type chartDot struct {
	X, Y  float64
	Class string
	Title string
}

type mark struct {
	Value float64
	Label string
	Class string
}

// draw scales values and limit lines to a common axis.
func draw(values []float64, classes, titles []string, marks []mark) chart {
	c := chart{W: 960, H: 300}
	if len(values) == 0 {
		return c
	}
	low, high := values[0], values[0]
	for _, v := range values {
		low, high = math.Min(low, v), math.Max(high, v)
	}
	for _, m := range marks {
		low, high = math.Min(low, m.Value), math.Max(high, m.Value)
	}
	if high == low {
		low, high = low-1, high+1
	}
	const left, right, edge = 16.0, 150.0, 18.0
	y := func(v float64) float64 {
		return math.Round((c.H-edge-(v-low)/(high-low)*(c.H-2*edge))*10) / 10
	}
	for _, m := range marks {
		c.Lines = append(c.Lines, chartLine{y(m.Value), m.Label + " " + domain.Number(m.Value), m.Class})
	}
	step := 0.0
	if len(values) > 1 {
		step = (c.W - left - right) / float64(len(values)-1)
	}
	var path strings.Builder
	for i, v := range values {
		x := math.Round((left+step*float64(i))*10) / 10
		fmt.Fprintf(&path, "%.1f,%.1f ", x, y(v))
		c.Dots = append(c.Dots, chartDot{x, y(v), classes[i], titles[i]})
	}
	c.Path = path.String()
	return c
}

func points(counts []domain.Count) []web.Point {
	out := make([]web.Point, 0, len(counts))
	for _, c := range counts {
		out = append(out, web.Point{Label: c.Label, Value: float64(c.N)})
	}
	return out
}

func (h *handler) reports(c *web.Ctx) error {
	p := readPeriod(c, 30)
	type data struct {
		F                           *web.Form
		R                           domain.Report
		Methods, Analysts, Failures []web.Point
	}
	d := data{F: p.F}
	if !p.F.OK() {
		return c.RenderInvalid("reports", "Reports", d)
	}
	r, err := h.svc.Period(p.From, p.To)
	if err != nil {
		return err
	}
	d.R, d.Methods, d.Analysts, d.Failures = r, points(r.Methods), points(r.Analysts), points(r.Failures)
	return c.Render("reports", "Reports", d)
}

func (h *handler) trends(c *web.Ctx) error {
	p := readPeriod(c, 365)
	p.F.Values.Set("product", c.Query("product"))
	p.F.Values.Set("method", c.Query("method"))
	type data struct {
		F        *web.Form
		Products []web.Option
		Methods  []web.Option
		Shown    bool
		T        domain.Trend
		Chart    chart
	}
	d := data{F: p.F}
	products, err := h.svc.Products("", false)
	if err != nil {
		return err
	}
	for _, x := range products {
		d.Products = append(d.Products, web.Option{Value: web.IDString(x.Product.ID), Label: x.Product.Label()})
	}
	methods, err := h.svc.Methods("", false)
	if err != nil {
		return err
	}
	for _, m := range methods {
		if m.Numeric() {
			d.Methods = append(d.Methods, web.Option{Value: web.IDString(m.ID), Label: m.Label()})
		}
	}
	product := p.F.Choice("product", "Product", d.Products, false)
	method := p.F.Choice("method", "Method", d.Methods, false)
	if !p.F.OK() {
		return c.RenderInvalid("trends", "Trends", d)
	}
	if product == "" || method == "" {
		return c.Render("trends", "Trends", d)
	}
	pid, _ := strconv.ParseInt(product, 10, 64)
	mid, _ := strconv.ParseInt(method, 10, 64)
	if d.T, err = h.svc.Trend(pid, mid, p.From, p.To); err != nil {
		return err
	}
	d.Shown = true
	var values []float64
	var classes, titles []string
	for _, x := range d.T.Points {
		values = append(values, x.Result.Value)
		class := "ok"
		if !x.Result.Pass {
			class = "bad"
		}
		classes = append(classes, class)
		titles = append(titles, fmt.Sprintf("%s, lot %s: %s", x.Sample.Number(), x.Sample.Lot, x.Result.Text))
	}
	var marks []mark
	if d.T.Limits.HasMax {
		marks = append(marks, mark{d.T.Limits.Max, "upper limit", "limit"})
	}
	if d.T.N > 0 {
		marks = append(marks, mark{math.Round(d.T.Mean*1e4) / 1e4, "mean", "middle"})
	}
	if d.T.Limits.HasMin {
		marks = append(marks, mark{d.T.Limits.Min, "lower limit", "limit"})
	}
	d.Chart = draw(values, classes, titles, marks)
	return c.Render("trends", "Trends", d)
}

func (h *handler) settingsForm(c *web.Ctx) error {
	v, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("settings", "Settings", web.NewForm(map[string]string{"laboratory": v.Laboratory, "address": v.Address,
		"urgent_hours": fmt.Sprint(v.UrgentHours), "retain_days": fmt.Sprint(v.RetainDays), "footer": v.Footer}))
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{
		Laboratory:  f.Text("laboratory", "Laboratory", 100, false),
		Address:     f.Text("address", "Address", 300, false),
		UrgentHours: f.Int("urgent_hours", "Urgent hours", 1, 1000, true),
		RetainDays:  f.Int("retain_days", "Days to keep", 0, 10000, true),
		Footer:      f.Text("footer", "Text on the certificate", 500, false),
	}
	if f.OK() {
		if err := h.svc.SaveSettings(c.Actor(), v); err != nil {
			return err
		}
		return c.Redirect("/settings", "ok", "Settings saved.")
	}
	return c.RenderInvalid("settings", "Settings", f)
}
