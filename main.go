// Command product-sampling-campaign-app records product samples, who received them
// and what people think of them.
package main

import (
	"log"

	"zenvosoft.com/product-sampling-campaign-app/internal/domain"
	"zenvosoft.com/product-sampling-campaign-app/internal/handlers"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/auth"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/web"
	"zenvosoft.com/product-sampling-campaign-app/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Sampling Campaigns",
		Tagline:   "Record who received samples, what they think of them, and what it cost.",
		Accent:    "#6d28d9",
		Port:      8133,
		RoleNames: map[string]string{auth.Operator: "Promoter", auth.Supervisor: "Campaign manager"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "My sites", Path: "/my", Role: auth.Operator},
			{Label: "Campaigns", Path: "/campaigns", Role: auth.Viewer},
			{Label: "Stock", Path: "/lots", Role: auth.Viewer},
			{Label: "People", Path: "/people", Role: auth.Supervisor},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Data protection", Path: "/settings", Role: auth.Viewer},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
