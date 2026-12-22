package handlers

import (
	"fmt"
	"strconv"
	"strings"

	"zenvosoft.com/product-sampling-campaign-app/internal/domain"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/web"
)

var campaignStates = []web.Option{{Value: domain.Draft, Label: "Draft"}, {Value: domain.Running, Label: "Running"}, {Value: domain.Closed, Label: "Closed"}}

func (s *server) campaignList(c *web.Ctx) error {
	list, err := s.svc.Campaigns(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 25)
	return c.Render("campaigns", "Campaigns", struct {
		F      *web.Form
		Rows   []domain.CampaignRow
		Pager  web.Pager
		States []web.Option
	}{web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state")}), rows, pager, campaignStates})
}

func (s *server) campaignPage(f *web.Form, id int64) (formPage, error) {
	d := editPage(f, id, "/campaigns", "campaign")
	if id != 0 {
		d.Back = fmt.Sprintf("/campaigns/%d", id)
	}
	var err error
	if d.Products, err = s.productOptions(true); err != nil || id != 0 {
		return d, err
	}
	list, err := s.svc.Campaigns("", "")
	for _, x := range list {
		if len(x.Questions) > 0 {
			d.Choices = append(d.Choices, web.Option{Value: web.IDString(x.ID), Label: x.Label()})
		}
	}
	return d, err
}

func (s *server) campaignNew(c *web.Ctx) error {
	d, err := s.campaignPage(web.NewForm(map[string]string{"limit": "1"}), 0)
	if err != nil {
		return err
	}
	return c.Render("campaign_form", d.Title, d)
}

func (s *server) campaignEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	d, err := s.campaignPage(web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "product_id": web.IDString(x.ProductID), "start": string(x.Start), "end": string(x.End), "goal": whole(x.Goal), "responses": whole(x.Responses),
		"cost": web.FormatFloat(x.Cost), "limit": whole(x.Limit), "min_age": strconv.Itoa(x.MinAge), "open_code": x.OpenCode}), id)
	if err != nil {
		return err
	}
	return c.Render("campaign_form", d.Title, d)
}

func (s *server) campaignSave(c *web.Ctx) error {
	id, err := editing(c, "id")
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Campaign{Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 120, true), ProductID: f.ID("product_id", "Product", true), Start: day(f, "start", "First day", true), End: day(f, "end", "Last day", true),
		Goal: f.Int("goal", "Samples to give away", 1, maxQty, true), Responses: f.Int("responses", "Responses wanted", 0, maxQty, false), Cost: f.Float("cost", "Other costs", 0, 1e9, false),
		Limit: f.Int("limit", "Limit per person", 0, 1000, false), MinAge: int(f.Int("min_age", "Lowest age", 0, 99, false)), OpenCode: f.Text("open_code", "Open code", 20, false)}
	from := f.ID("from", "Questions", false)
	x.ID = id
	if f.OK() {
		done := "Campaign saved."
		if id == 0 {
			x.ID, err = s.svc.CreateCampaign(c.Actor(), x, from)
			done = "Campaign added. Add questions and sites, then start it."
		} else {
			err = s.svc.UpdateCampaign(c.Actor(), x)
		}
		if err == nil {
			return c.Redirect(fmt.Sprintf("/campaigns/%d", x.ID), "ok", done)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.campaignPage(f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("campaign_form", d.Title, d)
}

func (s *server) campaignView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	return c.Render("campaign", v.Label(), v)
}

// ratio is empty when there is nothing to divide by.
func ratio(v float64, by int64, places int) string {
	if by == 0 {
		return ""
	}
	return fixed(v, places)
}

func (s *server) campaignExport(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range v.Sites {
		rows = append(rows, []string{r.Site.Name, r.Site.Place, string(r.Site.Day), r.Site.StatusText(), whole(r.Planned), whole(r.Sent), whole(r.Given), whole(r.Back), whole(r.Wasted), whole(r.Missing), whole(r.Cards), whole(r.Answers),
			ratio(r.ResponseRate(), r.Cards, 1), whole(r.Bought), fixed(r.Cost, 2), ratio(r.CostPerSample(), r.Given, 2), r.Site.Note})
	}
	return c.CSV("sites.csv", []string{"site", "place", "day", "state", "planned", "sent", "given", "returned", "waste", "missing", "cards", "responses", "response_rate_pct", "bought", "cost", "cost_per_sample", "note"}, rows)
}

func (s *server) responseExport(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := s.svc.Responses(id)
	if err != nil {
		return err
	}
	head := []string{"day", "site", "source", "buying"}
	for _, q := range x.Questions {
		head = append(head, q.Text)
	}
	var rows [][]string
	for _, r := range list {
		row := []string{string(domain.DayOf(r.CreatedAt)), r.Site, r.Source, r.Buy}
		for _, q := range x.Questions {
			row = append(row, r.Answers[q.No])
		}
		rows = append(rows, row)
	}
	return c.CSV("responses.csv", head, rows)
}

// cards makes random codes for the printer. They are not stored: any code that
// was not used yet can be written down with a handout.
func (s *server) cards(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	f := c.Form()
	n := f.Int("n", "Number of cards", 1, 20_000, true)
	if err := formFault(f); err != nil {
		return err
	}
	seen, rows := map[string]bool{}, make([][]string, 0, n)
	for len(rows) < int(n) {
		if code := domain.NewCode(); !seen[code] {
			seen[code] = true
			rows = append(rows, []string{x.Code, code, "/r?code=" + code})
		}
	}
	return c.CSV("cards.csv", []string{"campaign", "code", "address"}, rows)
}

func (s *server) reminders(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	list, err := s.svc.Reminders(c.Actor(), id)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range list {
		rows = append(rows, []string{r.Person.Name, r.Person.Email, r.Person.Phone, string(r.Day), r.Code, "/r?code=" + r.Code})
	}
	return c.CSV("reminders.csv", []string{"name", "email", "phone", "sample_on", "code", "address"}, rows)
}

func (s *server) handoutList(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, list, err := s.svc.Handouts(id, queryID(c, "site"))
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 50)
	return c.Render("handouts", "Handouts", struct {
		Campaign domain.Campaign
		Rows     []domain.HandoutRow
		Pager    web.Pager
	}{x, rows, pager})
}

// Questions.

var questionKinds = []web.Option{
	{Value: domain.Rating, Label: "Rating from 1 to 5"},
	{Value: domain.Recommend, Label: "How likely to recommend, 0 to 10"},
	{Value: domain.YesNo, Label: "Yes or no"},
	{Value: domain.Choice, Label: "Choice of answers"},
	{Value: domain.Words, Label: "Own words"},
}

func questionPage(f *web.Form, id, no int64) formPage {
	d := formPage{F: f, Title: "Add question", Action: fmt.Sprintf("/campaigns/%d/questions/new", id), Back: fmt.Sprintf("/campaigns/%d", id), New: true, Choices: questionKinds}
	if no != 0 {
		d.Title, d.Action, d.New = "Edit question", fmt.Sprintf("/campaigns/%d/questions/%d/edit", id, no), false
	}
	return d
}

func (s *server) questionForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	no, err := editing(c, "no")
	if err != nil {
		return err
	}
	x, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	f, found := web.NewForm(nil), no == 0
	for _, q := range x.Campaign.Questions {
		if q.No == int(no) {
			f, found = web.NewForm(map[string]string{"text": q.Text, "kind": q.Kind, "choices": strings.Join(q.Choices, "\n")}), true
		}
	}
	if !found {
		return store.ErrNotFound
	}
	d := questionPage(f, id, no)
	return c.Render("question_form", d.Title, d)
}

func (s *server) questionSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	no, err := editing(c, "no")
	if err != nil {
		return err
	}
	f := c.Form()
	q := domain.Question{No: int(no), Text: f.Text("text", "Question", 300, true), Kind: f.Choice("kind", "Kind", questionKinds, true)}
	seen := map[string]bool{}
	for _, l := range strings.FieldsFunc(f.Text("choices", "Answers", 1000, false), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			q.Choices = append(q.Choices, l)
		}
	}
	if f.OK() {
		err := s.svc.SaveQuestion(c.Actor(), id, q)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/campaigns/%d", id), "ok", "Question saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := questionPage(f, id, no)
	return c.RenderInvalid("question_form", d.Title, d)
}

// Sites.

func sitePage(f *web.Form, campaign, id int64) formPage {
	if id == 0 {
		return formPage{F: f, Title: "Add site", Action: fmt.Sprintf("/campaigns/%d/sites/new", campaign), Back: fmt.Sprintf("/campaigns/%d", campaign), New: true}
	}
	return formPage{F: f, Title: "Edit site", Action: fmt.Sprintf("/sites/%d/edit", id), Back: fmt.Sprintf("/sites/%d", id)}
}

func readSite(f *web.Form) domain.Site {
	return domain.Site{Name: f.Text("name", "Name", 120, true), Place: f.Text("place", "Place", 200, false), Day: day(f, "day", "Day", true), Staff: f.Text("staff", "Staff", 60, false),
		Planned: f.Int("planned", "Samples planned", 1, maxQty, true), Cost: f.Float("cost", "Cost", 0, 1e9, false)}
}

func (s *server) siteNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	d := sitePage(web.NewForm(map[string]string{"day": string(x.Start)}), id, 0)
	return c.Render("site_form", d.Title, d)
}

func (s *server) siteCreate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	x := readSite(f)
	x.CampaignID = id
	if f.OK() {
		err := s.svc.SaveSite(c.Actor(), x)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/campaigns/%d", id), "ok", "Site added.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := sitePage(f, id, 0)
	return c.RenderInvalid("site_form", d.Title, d)
}

func (s *server) siteEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SiteByID(id)
	if err != nil {
		return err
	}
	x := v.Site
	d := sitePage(web.NewForm(map[string]string{"name": x.Name, "place": x.Place, "day": string(x.Day), "staff": x.Staff, "planned": whole(x.Planned), "cost": web.FormatFloat(x.Cost)}), x.CampaignID, id)
	return c.Render("site_form", d.Title, d)
}

func (s *server) siteUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SiteByID(id)
	if err != nil {
		return err
	}
	f := c.Form()
	x := readSite(f)
	x.ID, x.CampaignID = id, v.CampaignID
	if f.OK() {
		err := s.svc.SaveSite(c.Actor(), x)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/sites/%d", id), "ok", "Site saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := sitePage(f, v.CampaignID, id)
	return c.RenderInvalid("site_form", d.Title, d)
}

func (s *server) siteDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	campaign, err := s.svc.DeleteSite(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/campaigns/%d", campaign), "ok", "The site was deleted.")
}

type sitePageData struct {
	domain.SiteView
	F     *web.Form
	Lots  []web.Option // at the site
	Store []web.Option
}

func hereOptions(v domain.SiteView) []web.Option {
	var out []web.Option
	for _, l := range v.Here {
		if l.Usable() {
			out = append(out, web.Option{Value: web.IDString(l.ID), Label: fmt.Sprintf("%s, %d left", l.Code, l.Here)})
		}
	}
	return out
}

func (s *server) siteView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SiteByID(id)
	if err != nil {
		return err
	}
	d := sitePageData{SiteView: v, Lots: hereOptions(v), F: web.NewForm(map[string]string{"qty": "1"})}
	if len(d.Lots) > 0 {
		d.F.Values.Set("lot", d.Lots[0].Value)
	}
	for _, l := range v.InStore {
		d.Store = append(d.Store, web.Option{Value: web.IDString(l.ID), Label: fmt.Sprintf("%s, %d in the store, until %s", l.Code, l.Store, l.Best.Text())})
	}
	return c.Render("site", v.Name, d)
}

func (s *server) siteClose(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SiteByID(id)
	if err != nil {
		return err
	}
	f, counts := c.Form(), map[int64]domain.Count{}
	for _, l := range v.Here {
		n := web.IDString(l.ID)
		counts[l.ID] = domain.Count{Returned: f.Int("back_"+n, "Lot "+l.Code+", returned", 0, maxQty, true), Waste: f.Int("waste_"+n, "Lot "+l.Code+", waste", 0, maxQty, false)}
	}
	note := f.Text("note", "Note", 1000, false)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.CloseSite(c.Actor(), id, counts, note); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/sites/%d", id), "ok", "The site is closed and the stock is booked.")
}

// giveCount records samples without a person.
func (s *server) giveCount(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	g := domain.Gift{SiteID: id, LotID: f.ID("lot", "Lot", true), Qty: f.Int("qty", "Quantity", 1, 100_000, true), Code: f.Text("code", "Card", 20, false), Age: f.Bool("age")}
	if err := formFault(f); err != nil {
		return err
	}
	if g.Code != "" && g.Qty > 1 {
		return fault.Invalid("", "A card belongs to one person. Enter 1 as the quantity, or leave the card out.")
	}
	if _, err := s.svc.GiveSamples(c.Actor(), g); err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/sites/%d", id), "ok", fmt.Sprintf("Handed out: %d.", g.Qty))
}

type givePage struct {
	domain.SiteView
	F       *web.Form
	Lots    []web.Option
	Consent string
	Company string
	Reach   string
}

func (s *server) givePage(f *web.Form, id int64) (givePage, error) {
	v, err := s.svc.SiteByID(id)
	if err != nil {
		return givePage{}, err
	}
	set, err := s.svc.Settings()
	return givePage{SiteView: v, F: f, Lots: hereOptions(v), Consent: set.Consent, Company: set.Company, Reach: set.Contact}, err
}

func (s *server) personGive(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	d, err := s.givePage(web.NewForm(map[string]string{"qty": "1"}), id)
	if err != nil {
		return err
	}
	if len(d.Lots) > 0 {
		d.F.Values.Set("lot", d.Lots[0].Value)
	}
	return c.Render("give", "Sample for a person", d)
}

func (s *server) personGiveSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	g := domain.Gift{SiteID: id, LotID: f.ID("lot", "Lot", true), Qty: f.Int("qty", "Quantity", 1, 1000, true), Code: f.Text("code", "Card", 20, false), Known: true, Person: readPerson(f), Agreed: f.Bool("agreed"), Age: f.Bool("age")}
	if f.OK() {
		code, err := s.svc.GiveSamples(c.Actor(), g)
		if err == nil {
			return c.Redirect(fmt.Sprintf("/sites/%d", id), "ok", "Handed out. Code for the response: "+code)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.givePage(f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("give", "Sample for a person", d)
}

func (s *server) handoutVoid(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	why := f.Text("why", "Reason", 200, true)
	if err := formFault(f); err != nil {
		return err
	}
	site, err := s.svc.VoidHandout(c.Actor(), id, why)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/sites/%d", site), "ok", "The entry was taken back.")
}
