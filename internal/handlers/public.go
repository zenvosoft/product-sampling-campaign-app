package handlers

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"zenvosoft.com/product-sampling-campaign-app/internal/domain"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/web"
)

// perMinute is how many wrong codes, and how many responses with an open code,
// one network address can send in a minute.
const perMinute = 30

// brake slows down guessing of codes and floods of open responses.
type brake struct {
	mu     sync.Mutex
	minute int64
	hits   map[string]int
}

// allow reports whether the address may go on, and counts the attempt.
func (b *brake) allow(r *http.Request, count bool) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if now := time.Now().Unix() / 60; now != b.minute {
		b.minute, b.hits = now, map[string]int{}
	}
	if b.hits[host] >= perMinute {
		return false
	}
	if count {
		b.hits[host]++
	}
	return true
}

var errSlow = fault.Invalid("code", "Too many attempts from your network. Please try again in a minute.")

var buyOptions = []web.Option{
	{Value: domain.Bought, Label: "Yes, I have bought it"},
	{Value: domain.Plans, Label: "Not yet, but I want to"},
	{Value: domain.WontBuy, Label: "No, and I will not"},
}

type surveyPage struct {
	domain.Survey
	F       *web.Form
	Code    string
	Found   bool
	Thanks  bool
	Deleted bool
	Buying  []web.Option
}

func (s *server) find(c *web.Ctx, code string) (domain.Survey, error) {
	if !s.brake.allow(c.R, false) {
		return domain.Survey{}, errSlow
	}
	v, err := s.svc.SurveyFor(code)
	if _, wrong := fault.As(err); wrong {
		s.brake.allow(c.R, true)
	}
	return v, err
}

// survey asks for the code of the card and then shows the questions.
func (s *server) survey(c *web.Ctx) error {
	d := surveyPage{F: web.NewForm(nil), Code: c.Query("code"), Thanks: c.Query("thanks") != "", Deleted: c.Query("deleted") != "", Buying: buyOptions}
	if d.Code == "" {
		return c.Render("survey", "Your opinion", d)
	}
	var err error
	if d.Survey, err = s.find(c, d.Code); err != nil {
		if !d.F.Absorb(err) {
			return err
		}
		return c.RenderInvalid("survey", "Your opinion", d)
	}
	d.Found = true
	return c.Render("survey", d.Campaign.Name, d)
}

func (s *server) respond(c *web.Ctx) error {
	f := c.Form()
	d := surveyPage{F: f, Code: f.Text("code", "Code", 20, true), Buying: buyOptions}
	var err error
	if d.Survey, err = s.find(c, d.Code); err == nil {
		d.Found = true
		if d.Open && !s.brake.allow(c.R, true) {
			err = errSlow
		} else {
			answers := map[int]string{}
			for _, q := range d.Campaign.Questions {
				answers[q.No] = f.Text(fmt.Sprintf("q%d", q.No), q.Text, 1000, false)
			}
			if err = s.svc.Respond("web", d.Code, answers, f.Get("buy")); err == nil && f.OK() {
				return c.Redirect("/r?thanks=1", "ok", "Thank you, your answers have arrived.")
			}
		}
	}
	if err != nil && !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("survey", "Your opinion", d)
}

type erasePage struct {
	F       *web.Form
	Company string
	Contact string
}

func (s *server) erasePage(f *web.Form) (erasePage, error) {
	set, err := s.svc.Settings()
	return erasePage{f, set.Company, set.Contact}, err
}

func (s *server) eraseForm(c *web.Ctx) error {
	d, err := s.erasePage(web.NewForm(map[string]string{"code": c.Query("code")}))
	if err != nil {
		return err
	}
	return c.Render("erase", "Delete my data", d)
}

func (s *server) eraseOwn(c *web.Ctx) error {
	f := c.Form()
	code, contact := f.Text("code", "Code", 20, true), f.Text("contact", "E-mail or phone", 200, true)
	if f.OK() {
		err := error(errSlow)
		if s.brake.allow(c.R, true) {
			err = s.svc.EraseByCode(code, contact)
		}
		if err == nil {
			return c.Redirect("/r?deleted=1", "ok", "Your data was deleted.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := s.erasePage(f)
	if err != nil {
		return err
	}
	return c.RenderInvalid("erase", "Delete my data", d)
}

// JSON API.

// apiGive records a handout, for example from a vending machine or a shop
// system.
func (s *server) apiGive(c *web.Ctx) error {
	var in struct {
		Site     int64  `json:"site"`
		Lot      string `json:"lot"`
		Quantity int64  `json:"quantity"`
		Code     string `json:"code"`
		Age      bool   `json:"age_checked"`
		Person   *struct {
			Name    string `json:"name"`
			Email   string `json:"email"`
			Phone   string `json:"phone"`
			Contact bool   `json:"may_be_contacted"`
			Agreed  bool   `json:"agreed"`
		} `json:"person"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Quantity < 1 || in.Quantity > 100_000 {
		return fault.Invalid("quantity", "quantity must be 1 or more.")
	}
	if in.Lot == "" {
		return fault.Invalid("lot", "lot is missing.")
	}
	if in.Code != "" && in.Quantity > 1 && in.Person == nil {
		return fault.Invalid("quantity", "A card belongs to one person: quantity must be 1.")
	}
	g := domain.Gift{SiteID: in.Site, LotNo: in.Lot, Qty: in.Quantity, Code: in.Code, Age: in.Age}
	if p := in.Person; p != nil {
		if len(p.Name) > 120 || len(p.Email) > 200 || len(p.Phone) > 40 {
			return fault.Invalid("person", "A value of the person is too long.")
		}
		g.Known, g.Agreed = true, p.Agreed
		g.Person = domain.Person{Name: strings.TrimSpace(p.Name), Email: p.Email, Phone: p.Phone, Contact: p.Contact}
	}
	code, err := s.svc.GiveSamples(c.Actor(), g)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"quantity": in.Quantity, "code": code})
}

// apiRespond records a response that was collected by another survey tool.
func (s *server) apiRespond(c *web.Ctx) error {
	var in struct {
		Code    string            `json:"code"`
		Answers map[string]string `json:"answers"`
		Buying  string            `json:"buying"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	answers := map[int]string{}
	for k, v := range in.Answers {
		n, err := strconv.Atoi(k)
		if err != nil {
			return fault.Invalid("answers", "The names of answers are the numbers of the questions.")
		}
		answers[n] = strings.TrimSpace(v)
	}
	if err := s.svc.Respond("api", in.Code, answers, in.Buying); err != nil {
		return err
	}
	return c.JSON(201, map[string]string{"status": "recorded"})
}

func (s *server) apiResults(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.CampaignByID(id)
	if err != nil {
		return err
	}
	type question struct {
		No     int              `json:"no"`
		Text   string           `json:"text"`
		N      int64            `json:"answers"`
		Mean   float64          `json:"mean,omitempty"`
		Counts map[string]int64 `json:"counts,omitempty"`
	}
	questions := []question{}
	for _, q := range v.Questions {
		x := question{No: q.No, Text: q.Text, N: q.N, Mean: q.Mean, Counts: map[string]int64{}}
		for _, b := range q.Bars {
			x.Counts[b.Label] = b.N
		}
		questions = append(questions, x)
	}
	t := v.Totals
	return c.JSON(200, map[string]any{"campaign": v.Code, "status": v.Status, "goal": v.Goal, "given": t.Given, "waste": t.Wasted, "missing": t.Missing, "cards": t.Cards, "responses": t.Answers,
		"open_responses": v.Open, "bought": t.Bought, "cost": t.Cost, "questions": questions})
}
