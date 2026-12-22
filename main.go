// Command laboratory-information-management-system follows samples through a
// quality control laboratory, from the sampling point to the certificate.
package main

import (
	"log"

	"zenvosoft.com/laboratory-information-management-system/internal/domain"
	"zenvosoft.com/laboratory-information-management-system/internal/handlers"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/auth"
	"zenvosoft.com/laboratory-information-management-system/internal/platform/web"
	"zenvosoft.com/laboratory-information-management-system/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Laboratory Information Management System",
		Tagline: "Samples, tests and results, from the sampling point to the certificate",
		Accent:  "#1d4ed8",
		Port:    8053,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Analyst",
			auth.Supervisor: "Laboratory manager",
		},
		Nav: []web.NavItem{
			{Label: "Overview", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Samples", Path: "/samples", Role: auth.Viewer},
			{Label: "Worklist", Path: "/worklist", Role: auth.Viewer},
			{Label: "Out of specification", Path: "/investigations", Role: auth.Viewer},
			{Label: "Control charts", Path: "/controls", Role: auth.Viewer},
			{Label: "Trends", Path: "/trends", Role: auth.Viewer},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Methods", Path: "/methods", Role: auth.Viewer},
			{Label: "Instruments and reagents", Path: "/equipment", Role: auth.Viewer},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
