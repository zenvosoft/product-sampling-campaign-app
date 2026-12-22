// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"fmt"
	"strconv"

	"zenvosoft.com/product-sampling-campaign-app/internal/domain"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/auth"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/web"
)

const maxQty = 1e9

type server struct {
	svc   *domain.Service
	brake *brake
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc, brake: &brake{hits: map[string]int{}}}

	// Pages for people who received a sample.
	app.Public("GET /r", s.survey)
	app.Public("POST /r", s.respond)
	app.Public("GET /r/erase", s.eraseForm)
	app.Public("POST /r/erase", s.eraseOwn)

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)
	app.Page("GET /my", auth.Operator, s.mySites)

	app.Page("GET /campaigns", auth.Viewer, s.campaignList)
	app.Page("GET /campaigns/new", auth.Supervisor, s.campaignNew)
	app.Page("POST /campaigns/new", auth.Supervisor, s.campaignSave)
	app.Page("GET /campaigns/{id}", auth.Viewer, s.campaignView)
	app.Page("GET /campaigns/{id}/edit", auth.Supervisor, s.campaignEdit)
	app.Page("POST /campaigns/{id}/edit", auth.Supervisor, s.campaignSave)
	app.Page("GET /campaigns/{id}/sites.csv", auth.Viewer, s.campaignExport)
	app.Page("GET /campaigns/{id}/responses.csv", auth.Viewer, s.responseExport)
	app.Page("GET /campaigns/{id}/handouts", auth.Supervisor, s.handoutList)
	app.Page("POST /campaigns/{id}/cards", auth.Supervisor, s.cards)
	app.Page("POST /campaigns/{id}/reminders", auth.Supervisor, s.reminders)
	app.Page("POST /campaigns/{id}/start", auth.Supervisor, act("/campaigns/%d", "The campaign is running. Send samples to the sites.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return svc.StartCampaign(c.Actor(), id)
	}))
	app.Page("POST /campaigns/{id}/close", auth.Supervisor, act("/campaigns/%d", "The campaign is closed.", func(c *web.Ctx, id int64, f *web.Form) error {
		lessons := f.Text("lessons", "Lessons", 4000, true)
		if err := formFault(f); err != nil {
			return err
		}
		return svc.CloseCampaign(c.Actor(), id, lessons)
	}))
	app.Page("POST /campaigns/{id}/delete", auth.Supervisor, act("/campaigns", "The draft was deleted.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return svc.DeleteCampaign(c.Actor(), id)
	}))
	app.Page("GET /campaigns/{id}/questions/new", auth.Supervisor, s.questionForm)
	app.Page("POST /campaigns/{id}/questions/new", auth.Supervisor, s.questionSave)
	app.Page("GET /campaigns/{id}/questions/{no}/edit", auth.Supervisor, s.questionForm)
	app.Page("POST /campaigns/{id}/questions/{no}/edit", auth.Supervisor, s.questionSave)
	app.Page("POST /campaigns/{id}/questions/{no}/remove", auth.Supervisor, act("/campaigns/%d", "The question was removed.", func(c *web.Ctx, id int64, _ *web.Form) error {
		no, err := pathID(c, "no")
		if err != nil {
			return err
		}
		return svc.RemoveQuestion(c.Actor(), id, int(no))
	}))
	app.Page("GET /campaigns/{id}/sites/new", auth.Supervisor, s.siteNew)
	app.Page("POST /campaigns/{id}/sites/new", auth.Supervisor, s.siteCreate)

	app.Page("GET /sites/{id}", auth.Viewer, s.siteView)
	app.Page("GET /sites/{id}/edit", auth.Supervisor, s.siteEdit)
	app.Page("POST /sites/{id}/edit", auth.Supervisor, s.siteUpdate)
	app.Page("POST /sites/{id}/delete", auth.Supervisor, s.siteDelete)
	app.Page("POST /sites/{id}/supply", auth.Operator, act("/sites/%d", "The samples are at the site.", func(c *web.Ctx, id int64, f *web.Form) error {
		lot, qty := f.ID("lot", "Lot", true), f.Int("qty", "Quantity", 1, maxQty, true)
		if err := formFault(f); err != nil {
			return err
		}
		return svc.SupplySite(c.Actor(), id, lot, qty)
	}))
	app.Page("POST /sites/{id}/count", auth.Operator, s.giveCount)
	app.Page("GET /sites/{id}/person", auth.Operator, s.personGive)
	app.Page("POST /sites/{id}/person", auth.Operator, s.personGiveSave)
	app.Page("POST /sites/{id}/close", auth.Operator, s.siteClose)
	app.Page("POST /handouts/{id}/void", auth.Operator, s.handoutVoid)

	app.Page("GET /lots", auth.Viewer, s.lotList)
	app.Page("GET /lots/receive", auth.Supervisor, s.lotReceive)
	app.Page("POST /lots/receive", auth.Supervisor, s.lotReceiveSave)
	app.Page("GET /lots/{id}", auth.Viewer, s.lotView)
	app.Page("GET /lots/{id}/people.csv", auth.Supervisor, s.lotPeople)
	app.Page("POST /lots/{id}/block", auth.Operator, lotAct("The lot is blocked. No more samples of it can be handed out.", func(c *web.Ctx, id int64, why string) error {
		return svc.BlockLot(c.Actor(), id, true, why)
	}))
	app.Page("POST /lots/{id}/unblock", auth.Supervisor, lotAct("The lot can be used again.", func(c *web.Ctx, id int64, why string) error {
		return svc.BlockLot(c.Actor(), id, false, why)
	}))
	app.Page("POST /lots/{id}/scrap", auth.Supervisor, act("/lots/%d", "The samples were taken out of the store.", func(c *web.Ctx, id int64, f *web.Form) error {
		qty, why := f.Int("qty", "Quantity", 1, maxQty, true), f.Text("why", "Reason", 300, true)
		if err := formFault(f); err != nil {
			return err
		}
		return svc.ScrapLot(c.Actor(), id, qty, why)
	}))

	app.Page("GET /products", auth.Viewer, s.productList)
	app.Page("GET /products/new", auth.Supervisor, s.productForm)
	app.Page("POST /products/new", auth.Supervisor, s.productSave)
	app.Page("GET /products/{id}/edit", auth.Supervisor, s.productForm)
	app.Page("POST /products/{id}/edit", auth.Supervisor, s.productSave)

	app.Page("GET /people", auth.Supervisor, s.peopleList)
	app.Page("GET /people/{id}", auth.Supervisor, s.personView)
	app.Page("GET /people/{id}/data.json", auth.Supervisor, s.personData)
	app.Page("GET /people/{id}/edit", auth.Supervisor, s.personEdit)
	app.Page("POST /people/{id}/edit", auth.Supervisor, s.personUpdate)
	app.Page("POST /people/{id}/delete", auth.Supervisor, act("/people", "The person was erased, also from the files of the database.", func(c *web.Ctx, id int64, _ *web.Form) error {
		return svc.ErasePerson(c.Actor(), id)
	}))
	app.Page("POST /people/erase-due", auth.Supervisor, s.eraseDue)
	app.Page("GET /settings", auth.Viewer, s.settings)
	app.Page("POST /settings", auth.Supervisor, s.settingsSave)

	app.API("POST /api/v1/handouts", auth.Operator, s.apiGive)
	app.API("POST /api/v1/responses", auth.Operator, s.apiRespond)
	app.API("GET /api/v1/campaigns/{id}/results", auth.Viewer, s.apiResults)
}

// lotAct is an action on a lot that needs a reason.
func lotAct(done string, do func(c *web.Ctx, id int64, why string) error) web.Handler {
	return act("/lots/%d", done, func(c *web.Ctx, id int64, f *web.Form) error {
		why := f.Text("why", "Reason", 300, true)
		if err := formFault(f); err != nil {
			return err
		}
		return do(c, id, why)
	})
}

func (s *server) dashboard(c *web.Ctx) error {
	o, err := s.svc.Overview()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", o)
}

func (s *server) mySites(c *web.Ctx) error {
	list, err := s.svc.SitesOf(c.Actor())
	if err != nil {
		return err
	}
	return c.Render("my", "My sites", list)
}

type formPage struct {
	F        *web.Form
	Title    string
	Action   string
	Back     string
	New      bool
	Products []web.Option
	Choices  []web.Option
	Hint     string
}

// editing returns the ID in the address, or 0 on a page for a new record.
func editing(c *web.Ctx, name string) (int64, error) {
	if c.R.PathValue(name) == "" {
		return 0, nil
	}
	return pathID(c, name)
}

func editPage(f *web.Form, id int64, base, noun string) formPage {
	if id == 0 {
		return formPage{F: f, Title: "Add " + noun, Action: base + "/new", Back: base, New: true}
	}
	return formPage{F: f, Title: "Edit " + noun, Action: fmt.Sprintf("%s/%d/edit", base, id), Back: base}
}

func (s *server) productOptions(activeOnly bool) ([]web.Option, error) {
	list, err := s.svc.Products(activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, p := range list {
		out = append(out, web.Option{Value: web.IDString(p.ID), Label: p.Label()})
	}
	return out, err
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

// Settings.

func (s *server) settings(c *web.Ctx) error {
	x, err := s.svc.Settings()
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"company": x.Company, "contact": x.Contact, "consent": x.Consent, "retention": strconv.Itoa(x.Retention), "reminder": strconv.Itoa(x.Reminder)})
	return c.Render("settings", "Data protection", struct {
		F       *web.Form
		Version int
	}{f, x.Version})
}

func (s *server) settingsSave(c *web.Ctx) error {
	f := c.Form()
	x := domain.Settings{Company: f.Text("company", "Company", 200, true), Contact: f.Text("contact", "Contact", 300, true), Consent: f.Text("consent", "Consent text", 4000, true),
		Retention: int(f.Int("retention", "Days", 0, 3650, true)), Reminder: int(f.Int("reminder", "Days", 0, 365, true))}
	if f.OK() {
		err := s.svc.SaveSettings(c.Actor(), x)
		if err == nil {
			return c.Redirect("/settings", "ok", "Saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("settings", "Data protection", struct {
		F       *web.Form
		Version int
	}{f, 0})
}

// Products.

func (s *server) productList(c *web.Ctx) error {
	list, err := s.svc.Products(false)
	if err != nil {
		return err
	}
	return c.Render("products", "Products", list)
}

func (s *server) productForm(c *web.Ctx) error {
	id, err := editing(c, "id")
	if err != nil {
		return err
	}
	f := web.NewForm(nil)
	if id != 0 {
		p, err := s.svc.ProductByID(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"code": p.Code, "name": p.Name, "size": p.Size, "cost": web.FormatFloat(p.Cost), "notice": p.Notice, "active": web.Checked(p.Active)})
	}
	d := editPage(f, id, "/products", "product")
	return c.Render("product_form", d.Title, d)
}

func (s *server) productSave(c *web.Ctx) error {
	id, err := editing(c, "id")
	if err != nil {
		return err
	}
	f := c.Form()
	p := domain.Product{Code: f.Text("code", "Code", 40, true), Name: f.Text("name", "Name", 120, true), Size: f.Text("size", "Size", 60, false),
		Cost: f.Float("cost", "Cost", 0, 1e6, true), Notice: f.Text("notice", "Notice", 1000, false), Active: f.Bool("active") || id == 0}
	p.ID = id
	if f.OK() {
		err := s.svc.SaveProduct(c.Actor(), p)
		if err == nil {
			return c.Redirect("/products", "ok", "Product saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := editPage(f, id, "/products", "product")
	return c.RenderInvalid("product_form", d.Title, d)
}

// Lots.

func (s *server) lotList(c *web.Ctx) error {
	list, err := s.svc.Lots(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("lots", "Stock", struct {
		F      *web.Form
		Rows   []domain.LotRow
		Pager  web.Pager
		States []web.Option
	}{web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state")}), rows, pager, []web.Option{{Value: "all", Label: "All lots, also used up"}}})
}

func (s *server) receivePage(f *web.Form) (formPage, error) {
	d := formPage{F: f, Title: "Receive samples", Action: "/lots/receive", Back: "/lots"}
	var err error
	d.Products, err = s.productOptions(true)
	return d, err
}

func (s *server) lotReceive(c *web.Ctx) error {
	d, err := s.receivePage(web.NewForm(map[string]string{"product_id": c.Query("product")}))
	if err != nil {
		return err
	}
	return c.Render("lot_form", d.Title, d)
}

func (s *server) lotReceiveSave(c *web.Ctx) error {
	f := c.Form()
	l := domain.Lot{ProductID: f.ID("product_id", "Product", true), Code: f.Text("code", "Lot", 40, true), Best: day(f, "best", "Last day of use", false)}
	qty, note := f.Int("qty", "Quantity", 1, maxQty, true), f.Text("note", "Note", 200, false)
	if f.OK() {
		err := s.svc.ReceiveLot(c.Actor(), l, qty, note)
		if err == nil {
			return c.Redirect("/lots", "ok", "The samples are in the store.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.receivePage(f)
	if err != nil {
		return err
	}
	return c.RenderInvalid("lot_form", d.Title, d)
}

func (s *server) lotView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	t, err := s.svc.TraceLot(id)
	if err != nil {
		return err
	}
	return c.Render("lot", "Lot "+t.Code, t)
}

func (s *server) lotPeople(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	t, err := s.svc.TraceLot(id)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, p := range t.People {
		rows = append(rows, []string{p.Person.Name, p.Person.Email, p.Person.Phone, whole(p.Qty), string(domain.DayOf(p.CreatedAt)), p.Site})
	}
	return c.CSV("people-of-lot.csv", []string{"name", "email", "phone", "samples", "day", "site"}, rows)
}

// People.

func (s *server) peopleList(c *web.Ctx) error {
	list, due, err := s.svc.People(c.Query("q"))
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("people", "People", struct {
		F     *web.Form
		Rows  []domain.PersonRow
		Pager web.Pager
		Due   int
	}{web.NewForm(map[string]string{"q": c.Query("q")}), rows, pager, due})
}

func (s *server) personView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PersonByID(id)
	if err != nil {
		return err
	}
	return c.Render("person", "Person "+web.IDString(id), v)
}

// personData is the answer to a person who asks what is stored.
func (s *server) personData(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PersonByID(id)
	if err != nil {
		return err
	}
	type sample struct {
		Day     domain.Day `json:"day"`
		Site    string     `json:"site"`
		Lot     string     `json:"lot"`
		Samples int64      `json:"samples"`
		Card    string     `json:"card"`
	}
	type answer struct {
		Campaign string            `json:"campaign"`
		Day      domain.Day        `json:"day"`
		Buying   string            `json:"buying"`
		Answers  map[string]string `json:"answers"`
	}
	samples, answers := []sample{}, []answer{}
	for _, h := range v.Handouts {
		if !h.Void {
			samples = append(samples, sample{domain.DayOf(h.CreatedAt), h.Site, h.Lot, h.Qty, h.Code})
		}
	}
	for _, r := range v.Responses {
		a := answer{r.Campaign.Name, domain.DayOf(r.CreatedAt), r.BuyText(), map[string]string{}}
		for _, q := range r.Campaign.Questions {
			if t := r.Answers[q.No]; t != "" {
				a.Answers[q.Text] = t
			}
		}
		answers = append(answers, a)
	}
	c.W.Header().Set("Content-Disposition", `attachment; filename="personal-data.json"`)
	return c.JSON(200, map[string]any{"name": v.Name, "email": v.Email, "phone": v.Phone, "may_be_contacted": v.Contact, "agreed_at": v.Agreed, "agreed_to": v.Text, "samples": samples, "responses": answers})
}

func personPage(f *web.Form, id int64) formPage {
	return formPage{F: f, Title: "Correct person " + web.IDString(id), Action: fmt.Sprintf("/people/%d/edit", id), Back: fmt.Sprintf("/people/%d", id)}
}

func (s *server) personEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PersonByID(id)
	if err != nil {
		return err
	}
	d := personPage(web.NewForm(map[string]string{"name": v.Name, "email": v.Email, "phone": v.Phone, "contact": web.Checked(v.Contact)}), id)
	return c.Render("person_form", d.Title, d)
}

func readPerson(f *web.Form) domain.Person {
	return domain.Person{Name: f.Text("name", "Name", 120, false), Email: f.Text("email", "E-mail", 200, false), Phone: f.Text("phone", "Phone", 40, false), Contact: f.Bool("contact")}
}

func (s *server) personUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	p := readPerson(f)
	p.ID = id
	if f.OK() {
		err := s.svc.UpdatePerson(c.Actor(), p)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/people/%d", id), "ok", "Saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := personPage(f, id)
	return c.RenderInvalid("person_form", d.Title, d)
}

func (s *server) eraseDue(c *web.Ctx) error {
	n, err := s.svc.EraseDue(c.Actor())
	if err != nil {
		return err
	}
	return c.Redirect("/people", "ok", fmt.Sprintf("People erased: %d. The numbers of the campaigns stay.", n))
}
