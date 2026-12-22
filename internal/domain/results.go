package domain

import (
	"fmt"
	"slices"
	"sort"

	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
)

// Survey is what the public page needs.
type Survey struct {
	Campaign Campaign
	Product  Product
	Settings Settings
	Known    bool // the code belongs to a person whose data can be erased
	Open     bool // the code is the one for everybody
	Answered bool
}

func (s *Service) findCode(tx *store.Tx, code string) (Campaign, Handout, error) {
	unknown := fault.Invalid("code", "This code is not known. Check the letters and digits on your card.")
	if code == "" {
		return Campaign{}, Handout{}, unknown
	}
	if h, ok := s.handouts.First(tx, func(h Handout) bool { return h.Code == code && !h.Void }); ok {
		c, err := s.campaigns.Get(tx, h.CampaignID)
		return c, h, err
	}
	if c, ok := s.campaigns.First(tx, func(c Campaign) bool { return c.OpenCode == code && c.Status != Draft }); ok {
		return c, Handout{}, nil
	}
	return Campaign{}, Handout{}, unknown
}

func (s *Service) answered(tx *store.Tx, handoutID int64) bool {
	_, ok := s.responses.First(tx, func(r Response) bool { return handoutID != 0 && r.HandoutID == handoutID })
	return ok
}

// SurveyFor finds the questions for a code. It tells nothing about the person.
func (s *Service) SurveyFor(code string) (Survey, error) {
	var v Survey
	err := s.db.View(func(tx *store.Tx) error {
		c, h, err := s.findCode(tx, upper(code))
		v.Settings = s.current(tx)
		if err != nil {
			return err
		}
		v.Campaign, v.Known, v.Open, v.Answered = c, h.PersonID != 0, h.ID == 0, s.answered(tx, h.ID)
		v.Product, err = s.products.Get(tx, c.ProductID)
		return err
	})
	return v, err
}

// Respond records a response. A card can be used once; the open code can be
// used many times, so its responses are counted apart.
func (s *Service) Respond(source, code string, answers map[int]string, buy string) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, h, err := s.findCode(tx, upper(code))
		if err != nil {
			return err
		}
		if c.Status != Running {
			return fault.Invalid("code", "This campaign is over. Thank you for your interest.")
		}
		if s.answered(tx, h.ID) {
			return fault.Invalid("code", "There is already a response with this card.")
		}
		clean := map[int]string{}
		for _, q := range c.Questions {
			a := answers[q.No]
			if a == "" && q.Kind != Words {
				return fault.Invalid(fmt.Sprintf("q%d", q.No), "Please answer: %s", q.Text)
			}
			if !q.fits(a) || len(a) > 1000 {
				return fault.Invalid(fmt.Sprintf("q%d", q.No), "This answer is not possible: %s", q.Text)
			}
			if a != "" {
				clean[q.No] = a
			}
		}
		if !slices.Contains([]string{Bought, Plans, WontBuy}, buy) {
			return fault.Invalid("buy", "Please say whether you have bought the product or want to.")
		}
		r := Response{CampaignID: c.ID, HandoutID: h.ID, Answers: clean, Buy: buy, Source: source}
		if err := s.responses.Insert(tx, &r); err != nil {
			return err
		}
		return s.log.Add(tx, source, "received", "response", r.ID, c.Code)
	})
}

// Totals are the numbers of a campaign or a site.
type Totals struct {
	Planned int64
	Given   int64
	Sent    int64
	Back    int64
	Wasted  int64
	Missing int64
	Cards   int64 // handouts with a code
	Answers int64 // responses to these codes
	Bought  int64 // of these
	Plans   int64
	Cost    float64 // samples used + other costs
}

// ResponseRate is responses ÷ cards × 100.
func (t Totals) ResponseRate() float64 { return share(float64(t.Answers), float64(t.Cards)) * 100 }

// BuyRate is buyers ÷ responses to cards × 100.
func (t Totals) BuyRate() float64 { return share(float64(t.Bought), float64(t.Answers)) * 100 }

// PlanRate is people who want to buy ÷ responses to cards × 100.
func (t Totals) PlanRate() float64 { return share(float64(t.Plans), float64(t.Answers)) * 100 }

// LossRate is waste and missing ÷ samples that left the site or were lost there.
func (t Totals) LossRate() float64 {
	return share(float64(t.Wasted+t.Missing), float64(t.Given+t.Wasted+t.Missing)) * 100
}

// CostPerSample is cost ÷ samples given away.
func (t Totals) CostPerSample() float64 { return share(t.Cost, float64(t.Given)) }

// CostPerAnswer is cost ÷ responses to cards.
func (t Totals) CostPerAnswer() float64 { return share(t.Cost, float64(t.Answers)) }

// CostPerBuyer is cost ÷ people who said that they have bought the product.
func (t Totals) CostPerBuyer() float64 { return share(t.Cost, float64(t.Bought)) }

// SiteResult is the result of a site.
type SiteResult struct {
	Site Site
	Totals
}

// Bar is one possible answer and how often it was given.
type Bar struct {
	Label string
	N     int64
	Share float64
}

// QuestionResult is the evaluation of a question.
type QuestionResult struct {
	Question
	N     int64
	Mean  float64 // of ratings
	Score float64 // recommend: share of 9 and 10 − share of 0 to 6
	Bars  []Bar
	Texts []string // newest first
}

// Result is the evaluation of a campaign.
type Result struct {
	Campaign
	Totals    Totals
	Sites     []SiteResult
	Questions []QuestionResult
	Open      int64 // responses through the open code
	Remind    int   // people who can be reminded now
}

// result evaluates a campaign. Costs are the samples that were given away,
// wasted or are missing × cost per sample, plus the costs of the sites and of
// the campaign.
func (s *Service) result(tx *store.Tx, c Campaign) Result {
	r := Result{Campaign: c}
	product, _ := s.products.Get(tx, c.ProductID)
	sites := map[int64]*Totals{}
	order := s.sites.List(tx, func(x Site) bool { return x.CampaignID == c.ID })
	sort.SliceStable(order, func(a, b int) bool { return order[a].Day < order[b].Day })
	for _, x := range order {
		sites[x.ID] = &Totals{Planned: x.Planned, Cost: x.Cost}
	}
	for _, m := range s.moves.List(tx, nil) {
		t := sites[m.SiteID]
		if t == nil {
			continue
		}
		switch m.Kind {
		case Issue:
			t.Sent += m.Qty
		case Give:
			t.Given += m.Qty
		case Return:
			t.Back += m.Qty
		case Waste:
			t.Wasted += m.Qty
		case Missing:
			t.Missing += m.Qty
		}
	}
	home := map[int64]int64{} // handout to site
	for _, h := range s.handouts.List(tx, func(h Handout) bool { return h.CampaignID == c.ID && h.Code != "" && !h.Void }) {
		home[h.ID] = h.SiteID
		sites[h.SiteID].Cards++
	}
	list := s.responses.List(tx, func(x Response) bool { return x.CampaignID == c.ID })
	for _, x := range list {
		t := sites[home[x.HandoutID]]
		if t == nil {
			r.Open++
			continue
		}
		t.Answers++
		switch x.Buy {
		case Bought:
			t.Bought++
		case Plans:
			t.Plans++
		}
	}
	r.Totals.Cost = c.Cost
	for _, x := range order {
		t := sites[x.ID]
		t.Cost += float64(t.Given+t.Wasted+t.Missing) * product.Cost
		r.Sites = append(r.Sites, SiteResult{x, *t})
		a := &r.Totals
		a.Planned, a.Given, a.Sent, a.Back = a.Planned+t.Planned, a.Given+t.Given, a.Sent+t.Sent, a.Back+t.Back
		a.Wasted, a.Missing, a.Cards, a.Answers = a.Wasted+t.Wasted, a.Missing+t.Missing, a.Cards+t.Cards, a.Answers+t.Answers
		a.Bought, a.Plans, a.Cost = a.Bought+t.Bought, a.Plans+t.Plans, a.Cost+t.Cost
	}
	for _, q := range c.Questions {
		r.Questions = append(r.Questions, evaluate(q, list))
	}
	if c.Status == Running {
		r.Remind = len(s.reminders(tx, c.ID))
	}
	return r
}

// evaluate counts the answers to a question, from cards and the open code.
func evaluate(q Question, list []Response) QuestionResult {
	r := QuestionResult{Question: q}
	count, sum := map[string]int64{}, 0.0
	for _, x := range list {
		a := x.Answers[q.No]
		if a == "" {
			continue
		}
		r.N++
		if q.Kind == Words {
			r.Texts = append(r.Texts, a)
			continue
		}
		count[a]++
		sum += number(a)
	}
	slices.Reverse(r.Texts)
	for _, o := range q.Options() {
		r.Bars = append(r.Bars, Bar{o, count[o], share(float64(count[o]), float64(r.N)) * 100})
	}
	switch q.Kind {
	case Rating:
		r.Mean = share(sum, float64(r.N))
	case Recommend:
		r.Mean = share(sum, float64(r.N))
		fans, critics := count["9"]+count["10"], int64(0)
		for _, o := range q.Options()[:7] {
			critics += count[o]
		}
		r.Score = share(float64(fans-critics), float64(r.N)) * 100
	}
	return r
}

// Responses returns the responses of a campaign with the site of the card, but
// without the person.
func (s *Service) Responses(campaignID int64) (Campaign, []ResponseLine, error) {
	var c Campaign
	var out []ResponseLine
	err := s.db.View(func(tx *store.Tx) (err error) {
		if c, err = s.campaigns.Get(tx, campaignID); err != nil {
			return err
		}
		names := s.siteNames(tx)
		for _, r := range s.responses.List(tx, func(r Response) bool { return r.CampaignID == campaignID }) {
			site := "Open code"
			if h, err := s.handouts.Get(tx, r.HandoutID); err == nil {
				site = names[h.SiteID]
			}
			out = append(out, ResponseLine{r, site})
		}
		return nil
	})
	return c, out, err
}

// ResponseLine is a response with its site.
type ResponseLine struct {
	Response
	Site string
}

// Overview is the data of the dashboard.
type Overview struct {
	Campaigns []CampaignRow // running
	Sites     []SiteDay     // up to one week ahead
	Lots      []LotRow      // blocked, expired or soon, with stock
	Due       int           // people whose data must be erased
	People    int
	NoConsent bool // consent text or contact is missing
}

// Overview collects the dashboard.
func (s *Service) Overview() (Overview, error) {
	var o Overview
	err := s.db.View(func(tx *store.Tx) error {
		set := s.current(tx)
		o.NoConsent = set.Company == "" || set.Contact == "" || set.Consent == ""
		for _, c := range s.campaigns.List(tx, func(c Campaign) bool { return c.Status == Running }) {
			o.Campaigns = append(o.Campaigns, s.campaignRow(tx, c))
		}
		o.Sites = s.siteDays(tx, func(x Site) bool { return x.Day <= Today().Add(7) })
		for _, r := range s.lotRows(tx, nil) {
			if r.Store+r.Sites > 0 && r.State() != "Usable" {
				o.Lots = append(o.Lots, r)
			}
		}
		for _, day := range s.dueDays(tx) {
			if day <= Today() {
				o.Due++
			}
		}
		o.People = s.people.Count(tx, func(Person) bool { return true })
		return nil
	})
	return o, err
}
