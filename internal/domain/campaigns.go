package domain

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"zenvosoft.com/product-sampling-campaign-app/internal/platform/audit"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
)

func (s *Service) editCampaign(actor string, id int64, action string, change func(tx *store.Tx, c *Campaign) (string, error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.campaigns.Get(tx, id)
		if err != nil {
			return err
		}
		detail, err := change(tx, &c)
		if err != nil {
			return err
		}
		if err := s.campaigns.Update(tx, &c); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "campaign", id, detail)
	})
}

// codeTaken reports whether a card or an open code uses this text.
func (s *Service) codeTaken(tx *store.Tx, code string, campaignID int64) bool {
	if _, ok := s.handouts.First(tx, func(h Handout) bool { return h.Code == code }); ok {
		return true
	}
	_, ok := s.campaigns.First(tx, func(c Campaign) bool { return c.OpenCode == code && c.ID != campaignID })
	return ok
}

func (s *Service) checkCampaign(tx *store.Tx, in *Campaign) error {
	in.Code, in.OpenCode = upper(in.Code), upper(in.OpenCode)
	if in.End < in.Start {
		return fault.Invalid("end", "The last day is before the first day.")
	}
	if _, dup := s.campaigns.First(tx, func(c Campaign) bool { return c.Code == in.Code && c.ID != in.ID }); dup {
		return fault.Invalid("code", "There is already a campaign with the code %s.", in.Code)
	}
	if in.OpenCode != "" {
		if err := checkCode(in.OpenCode); err != nil {
			return fault.Invalid("open_code", "%s", err.Error())
		}
		if s.codeTaken(tx, in.OpenCode, in.ID) {
			return fault.Invalid("open_code", "This code is already in use.")
		}
	}
	return nil
}

// CreateCampaign adds a draft. from copies the questions of another campaign.
func (s *Service) CreateCampaign(actor string, in Campaign, from int64) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if err := s.checkCampaign(tx, &in); err != nil {
			return err
		}
		if _, err := s.products.Get(tx, in.ProductID); err != nil {
			return err
		}
		if from != 0 {
			old, err := s.campaigns.Get(tx, from)
			if err != nil {
				return err
			}
			in.Questions = old.Questions
		}
		in.Status = Draft
		if err := s.campaigns.Insert(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "created", "campaign", in.ID, in.Label())
	})
	return in.ID, err
}

// UpdateCampaign changes the plan. The product stays once samples may have
// been given away.
func (s *Service) UpdateCampaign(actor string, in Campaign) error {
	return s.editCampaign(actor, in.ID, "changed", func(tx *store.Tx, c *Campaign) (string, error) {
		if c.Status == Closed {
			return "", fault.Invalid("", "This campaign is closed.")
		}
		if c.Status == Running && in.ProductID != c.ProductID {
			return "", fault.Invalid("product_id", "The product cannot change while the campaign is running.")
		}
		if err := s.checkCampaign(tx, &in); err != nil {
			return "", err
		}
		in.Meta, in.Questions, in.Status = c.Meta, c.Questions, c.Status
		*c = in
		return fmt.Sprintf("%s, %s to %s, goal %d, limit %d, age %d", c.Label(), c.Start, c.End, c.Goal, c.Limit, c.MinAge), nil
	})
}

// SaveQuestion adds a question (number 0) or changes one. Questions are fixed
// once the campaign runs, so that all answers can be compared.
func (s *Service) SaveQuestion(actor string, id int64, q Question) error {
	return s.editCampaign(actor, id, "question saved", func(_ *store.Tx, c *Campaign) (string, error) {
		if c.Status != Draft {
			return "", fault.Invalid("", "Questions are fixed once the campaign is running.")
		}
		if q.Kind == Choice && len(q.Choices) < 2 {
			return "", fault.Invalid("choices", "Enter at least two possible answers.")
		}
		if q.Kind != Choice {
			q.Choices = nil
		}
		list := slices.Clone(c.Questions)
		if q.No == 0 {
			if len(list) >= 20 {
				return "", fault.Invalid("", "Twenty questions are the limit. Few people answer more than five.")
			}
			for _, x := range list {
				q.No = max(q.No, x.No)
			}
			q.No++
			list = append(list, q)
		} else {
			i := slices.IndexFunc(list, func(x Question) bool { return x.No == q.No })
			if i < 0 {
				return "", store.ErrNotFound
			}
			list[i] = q
		}
		c.Questions = list
		return fmt.Sprintf("%d %s", q.No, q.Text), nil
	})
}

// RemoveQuestion takes a question out of a draft.
func (s *Service) RemoveQuestion(actor string, id int64, no int) error {
	return s.editCampaign(actor, id, "question removed", func(_ *store.Tx, c *Campaign) (string, error) {
		if c.Status != Draft {
			return "", fault.Invalid("", "Questions are fixed once the campaign is running.")
		}
		i := slices.IndexFunc(c.Questions, func(x Question) bool { return x.No == no })
		if i < 0 {
			return "", store.ErrNotFound
		}
		text := c.Questions[i].Text
		c.Questions = slices.Delete(slices.Clone(c.Questions), i, i+1)
		return text, nil
	})
}

// StartCampaign opens the campaign for sites and responses.
func (s *Service) StartCampaign(actor string, id int64) error {
	return s.editCampaign(actor, id, "started", func(tx *store.Tx, c *Campaign) (string, error) {
		set := s.current(tx)
		switch {
		case c.Status != Draft:
			return "", fault.Invalid("", "This campaign has already started.")
		case c.End < Today():
			return "", fault.Invalid("", "The last day of the campaign has passed.")
		case len(c.Questions) == 0:
			return "", fault.Invalid("", "Add at least one question. Without responses you only learn how many samples were given away.")
		case set.Company == "" || set.Contact == "" || set.Consent == "":
			return "", fault.Invalid("", "Enter company, contact and consent text under Data protection first. People must know what they agree to.")
		}
		c.Status = Running
		return fmt.Sprintf("%d questions", len(c.Questions)), nil
	})
}

// CloseCampaign ends the campaign. All sites must be counted before.
func (s *Service) CloseCampaign(actor string, id int64, lessons string) error {
	return s.editCampaign(actor, id, "closed", func(tx *store.Tx, c *Campaign) (string, error) {
		if c.Status != Running {
			return "", fault.Invalid("", "Only a running campaign can be closed.")
		}
		for _, x := range s.sites.List(tx, func(x Site) bool { return x.CampaignID == id && x.Status != SiteClosed }) {
			if x.Status == SiteOpen {
				return "", fault.Invalid("", "Count and close the site %s first.", x.Name)
			}
			return "", fault.Invalid("", "The site %s was planned but never opened. Delete it first.", x.Name)
		}
		c.Status, c.ClosedOn, c.Lessons = Closed, Today(), lessons
		return "", nil
	})
}

// DeleteCampaign removes a draft with its planned sites.
func (s *Service) DeleteCampaign(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.campaigns.Get(tx, id)
		if err != nil {
			return err
		}
		if c.Status != Draft {
			return fault.Invalid("", "Only a draft can be deleted. Close the campaign instead.")
		}
		for _, x := range s.sites.List(tx, func(x Site) bool { return x.CampaignID == id }) {
			if err := s.sites.Delete(tx, x.ID); err != nil {
				return err
			}
		}
		if err := s.campaigns.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "deleted", "campaign", id, c.Label())
	})
}

// SaveSite adds a site (ID 0) or changes one that is not closed.
func (s *Service) SaveSite(actor string, in Site) error {
	return s.db.Update(func(tx *store.Tx) error {
		c, err := s.campaigns.Get(tx, in.CampaignID)
		if err != nil {
			return err
		}
		if c.Status == Closed {
			return fault.Invalid("", "This campaign is closed.")
		}
		if in.Day < c.Start || in.Day > c.End {
			return fault.Invalid("day", "The campaign runs from %s to %s.", c.Start.Text(), c.End.Text())
		}
		action, save := "site added", s.sites.Insert
		if in.ID == 0 {
			in.Status = SitePlanned
		} else {
			old, err := s.sites.Get(tx, in.ID)
			if err != nil {
				return err
			}
			if old.CampaignID != in.CampaignID {
				return store.ErrNotFound
			}
			if old.Status == SiteClosed {
				return fault.Invalid("", "This site is closed.")
			}
			in.Meta, in.Status, in.Note = old.Meta, old.Status, old.Note
			action, save = "site changed", s.sites.Update
		}
		if err := save(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "campaign", c.ID, fmt.Sprintf("%s, %s, %d planned", in.Name, in.Day, in.Planned))
	})
}

func (s *Service) siteOf(tx *store.Tx, id int64) (Site, Campaign, error) {
	x, err := s.sites.Get(tx, id)
	if err != nil {
		return x, Campaign{}, err
	}
	c, err := s.campaigns.Get(tx, x.CampaignID)
	return x, c, err
}

// DeleteSite removes a site that was never supplied.
func (s *Service) DeleteSite(actor string, id int64) (campaignID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		x, c, err := s.siteOf(tx, id)
		if err != nil {
			return err
		}
		campaignID = c.ID
		if x.Status != SitePlanned {
			return fault.Invalid("", "Samples were sent to this site, so it stays on record.")
		}
		if err := s.sites.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "site deleted", "campaign", c.ID, x.Name)
	})
	return campaignID, err
}

// SupplySite sends samples from the store to a site. The first supply opens
// the site.
func (s *Service) SupplySite(actor string, id, lotID, qty int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, c, err := s.siteOf(tx, id)
		if err != nil {
			return err
		}
		if c.Status != Running || x.Status == SiteClosed {
			return fault.Invalid("", "Samples can be sent only to open or planned sites of a running campaign.")
		}
		l, err := s.lots.Get(tx, lotID)
		if err != nil {
			return err
		}
		switch have := s.ledger(tx)[where{lotID, 0}]; {
		case l.ProductID != c.ProductID:
			return fault.Invalid("lot", "Lot %s belongs to another product.", l.Code)
		case l.Blocked:
			return fault.Invalid("lot", "Lot %s is blocked: %s", l.Code, l.Why)
		case l.Best != "" && l.Best < x.Day:
			return fault.Invalid("lot", "Lot %s can be used until %s, but the site is on %s.", l.Code, l.Best.Text(), x.Day.Text())
		case qty > have:
			return fault.Invalid("qty", "There are only %d of lot %s in the store.", have, l.Code)
		}
		if x.Status == SitePlanned {
			x.Status = SiteOpen
			if err := s.sites.Update(tx, &x); err != nil {
				return err
			}
		}
		if err := s.move(tx, actor, Movement{LotID: lotID, SiteID: id, Kind: Issue, Qty: qty}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "supplied", "site", id, fmt.Sprintf("%d of lot %s", qty, l.Code))
	})
}

// Count is what was left of a lot when a site was closed.
type Count struct{ Returned, Waste int64 }

// CloseSite books what is left. What is neither returned nor waste is missing
// and needs an explanation.
func (s *Service) CloseSite(actor string, id int64, counts map[int64]Count, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, c, err := s.siteOf(tx, id)
		if err != nil {
			return err
		}
		if x.Status != SiteOpen {
			return fault.Invalid("", "Only an open site can be closed.")
		}
		var back, waste, gone int64
		for _, l := range s.siteLots(tx, id) {
			n := counts[l.ID]
			missing := l.Here - n.Returned - n.Waste
			if missing < 0 {
				return fault.Invalid("", "Lot %s: there should be %d left, but %d were counted. Correct the count or enter the supply that is not booked.", l.Code, l.Here, n.Returned+n.Waste)
			}
			for _, m := range []Movement{{Kind: Return, Qty: n.Returned}, {Kind: Waste, Qty: n.Waste}, {Kind: Missing, Qty: missing}} {
				if m.Qty == 0 {
					continue
				}
				m.LotID, m.SiteID = l.ID, id
				if err := s.move(tx, actor, m); err != nil {
					return err
				}
			}
			back, waste, gone = back+n.Returned, waste+n.Waste, gone+missing
		}
		if gone > 0 && note == "" {
			return fault.Invalid("note", "%d samples are missing. Write down what is known about them, for example given away without counting.", gone)
		}
		x.Status, x.Note = SiteClosed, note
		if err := s.sites.Update(tx, &x); err != nil {
			return err
		}
		if err := s.log.Add(tx, actor, "closed", "site", id, fmt.Sprintf("%d returned, %d waste, %d missing", back, waste, gone)); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "site closed", "campaign", c.ID, x.Name)
	})
}

// SiteLot is a lot at a site.
type SiteLot struct {
	Lot
	Here int64
}

func (s *Service) siteLots(tx *store.Tx, id int64) []SiteLot {
	var out []SiteLot
	stock := s.ledger(tx)
	for _, r := range s.lotRows(tx, nil) {
		if n := stock[where{r.ID, id}]; n > 0 {
			out = append(out, SiteLot{r.Lot, n})
		}
	}
	return out
}

// SiteView is the page of a site.
type SiteView struct {
	Site
	Campaign Campaign
	Product  Product
	Here     []SiteLot
	InStore  []LotRow // usable lots of the product
	Result   Totals
	Recent   []HandoutRow
	Entries  []audit.Entry
}

// Ready reports whether samples can be given away now.
func (v SiteView) Ready() bool { return v.Status == SiteOpen && v.Campaign.Status == Running }

// SiteByID returns a site with its stock.
func (s *Service) SiteByID(id int64) (SiteView, error) {
	var v SiteView
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v.Site, v.Campaign, err = s.siteOf(tx, id); err != nil {
			return err
		}
		v.Product, _ = s.products.Get(tx, v.Campaign.ProductID)
		v.Here = s.siteLots(tx, id)
		for _, r := range s.lotRows(tx, func(l Lot) bool { return l.ProductID == v.Campaign.ProductID && l.Usable() }) {
			if r.Store > 0 {
				v.InStore = append(v.InStore, r)
			}
		}
		res := s.result(tx, v.Campaign)
		for _, r := range res.Sites {
			if r.Site.ID == id {
				v.Result = r.Totals
			}
		}
		v.Recent = s.handoutRows(tx, func(h Handout) bool { return h.SiteID == id })
		v.Recent = v.Recent[:min(len(v.Recent), 10)]
		v.Entries = s.log.For(tx, "site", id)
		return nil
	})
	return v, err
}

// CampaignRow is a campaign with its numbers.
type CampaignRow struct {
	Campaign
	Product Product
	Totals  Totals
}

// Reached is the samples given away in percent of the goal.
func (r CampaignRow) Reached() float64 {
	return share(float64(r.Totals.Given), float64(r.Goal)) * 100
}

// Campaigns lists campaigns, the newest first.
func (s *Service) Campaigns(q, state string) ([]CampaignRow, error) {
	var out []CampaignRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, c := range s.campaigns.List(tx, func(c Campaign) bool { return has(c.Label(), q) && (state == "" || c.Status == state) }) {
			out = append(out, s.campaignRow(tx, c))
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Start > out[b].Start })
	return out, err
}

func (s *Service) campaignRow(tx *store.Tx, c Campaign) CampaignRow {
	r := CampaignRow{Campaign: c, Totals: s.result(tx, c).Totals}
	r.Product, _ = s.products.Get(tx, c.ProductID)
	return r
}

// CampaignView is the page of a campaign.
type CampaignView struct {
	Result
	Product Product
	Entries []audit.Entry
}

// CampaignByID returns a campaign with its results.
func (s *Service) CampaignByID(id int64) (CampaignView, error) {
	var v CampaignView
	err := s.db.View(func(tx *store.Tx) error {
		c, err := s.campaigns.Get(tx, id)
		if err != nil {
			return err
		}
		v.Result = s.result(tx, c)
		v.Product, _ = s.products.Get(tx, c.ProductID)
		v.Entries = s.log.For(tx, "campaign", id)
		return nil
	})
	return v, err
}

// SitesOf lists open and planned sites of running campaigns for one member of
// the staff, or all with staff "".
func (s *Service) SitesOf(staff string) ([]SiteDay, error) {
	var out []SiteDay
	err := s.db.View(func(tx *store.Tx) error {
		out = s.siteDays(tx, func(x Site) bool { return staff == "" || strings.EqualFold(x.Staff, staff) })
		return nil
	})
	return out, err
}

// SiteDay is a site in a list of work.
type SiteDay struct {
	Site
	Campaign Campaign
	Here     int64
	Given    int64
}

func (s *Service) siteDays(tx *store.Tx, keep func(Site) bool) []SiteDay {
	stock := map[int64]int64{}
	for w, n := range s.ledger(tx) {
		stock[w.site] += n
	}
	given := map[int64]int64{}
	for _, h := range s.handouts.List(tx, func(h Handout) bool { return !h.Void }) {
		given[h.SiteID] += h.Qty
	}
	var out []SiteDay
	for _, x := range s.sites.List(tx, func(x Site) bool { return x.Status != SiteClosed && keep(x) }) {
		c, err := s.campaigns.Get(tx, x.CampaignID)
		if err == nil && c.Status == Running {
			out = append(out, SiteDay{x, c, stock[x.ID], given[x.ID]})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Day < out[b].Day })
	return out
}
