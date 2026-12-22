package domain

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/product-sampling-campaign-app/internal/platform/audit"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
)

// The audit trail outlives personal data. Entries about people therefore name
// only record numbers, never a name, an address or a card code.

// letters leaves out signs that look alike: 0 and O, 1, I and L.
const letters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// NewCode returns a random card code, one of about 850,000 million.
func NewCode() string {
	b := make([]byte, 8)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			panic(err) // the system has no random numbers
		}
		b[i] = letters[n.Int64()]
	}
	return string(b)
}

func checkCode(code string) error {
	if len(code) < 6 || len(code) > 20 {
		return fault.Invalid("code", "A code has 6 to 20 letters and digits.")
	}
	for _, r := range code {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return fault.Invalid("code", "A code has 6 to 20 letters and digits.")
		}
	}
	return nil
}

// mail and phone bring contacts into one form, so that the same person is
// found again.
func mail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func phone(s string) string {
	var b strings.Builder
	for i, r := range strings.TrimSpace(s) {
		if r >= '0' && r <= '9' || r == '+' && i == 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Gift is what a member of the staff reports.
type Gift struct {
	SiteID int64
	LotID  int64
	LotNo  string // in place of LotID
	Qty    int64
	Code   string // from the card; "" and Card = make one
	Card   bool   // the person gets a code
	Known  bool   // the person is recorded
	Person Person
	Agreed bool // the person agreed to the consent text
	Age    bool // the age was checked
}

func (s *Service) samePerson(tx *store.Tx, p Person) (Person, bool) {
	return s.people.First(tx, func(x Person) bool {
		return p.Email != "" && x.Email == p.Email || p.Phone != "" && x.Phone == p.Phone
	})
}

// GiveSamples records samples that were handed out. It returns the code for
// the card, if there is one.
func (s *Service) GiveSamples(actor string, g Gift) (string, error) {
	g.Code, g.Person.Email, g.Person.Phone = upper(g.Code), mail(g.Person.Email), phone(g.Person.Phone)
	err := s.db.Update(func(tx *store.Tx) error {
		x, c, err := s.siteOf(tx, g.SiteID)
		if err != nil {
			return err
		}
		if c.Status != Running || x.Status != SiteOpen {
			return fault.Invalid("", "Samples can be handed out only at an open site of a running campaign.")
		}
		lots := s.siteLots(tx, x.ID)
		i := slices.IndexFunc(lots, func(l SiteLot) bool { return l.ID == g.LotID || g.LotNo != "" && l.Code == upper(g.LotNo) })
		if i < 0 {
			return fault.Invalid("lot", "This lot is not at the site.")
		}
		l := lots[i]
		switch {
		case l.Blocked:
			return fault.Invalid("lot", "Stop: lot %s is blocked. %s", l.Code, l.Why)
		case l.Expired():
			return fault.Invalid("lot", "Lot %s expired on %s.", l.Code, l.Best.Text())
		case g.Qty > l.Here:
			return fault.Invalid("qty", "Only %d of lot %s are left at the site.", l.Here, l.Code)
		case c.MinAge > 0 && !g.Age:
			return fault.Invalid("age", "Samples of this campaign are only for people from %d years. Confirm that the age was checked.", c.MinAge)
		}
		h := Handout{CampaignID: c.ID, SiteID: x.ID, LotID: l.ID, Qty: g.Qty, By: actor}
		if g.Known {
			if h.PersonID, err = s.keepPerson(tx, c, g); err != nil {
				return err
			}
		}
		if g.Code == "" && (g.Card || g.Known) {
			for g.Code = NewCode(); s.codeTaken(tx, g.Code, 0); {
				g.Code = NewCode()
			}
		} else if g.Code != "" {
			if err := checkCode(g.Code); err != nil {
				return err
			}
			if s.codeTaken(tx, g.Code, 0) {
				return fault.Invalid("code", "This card was already used.")
			}
		}
		h.Code = g.Code
		if err := s.handouts.Insert(tx, &h); err != nil {
			return err
		}
		if err := s.move(tx, actor, Movement{LotID: l.ID, SiteID: x.ID, Kind: Give, Qty: g.Qty}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "handed out", "handout", h.ID, fmt.Sprintf("%d of lot %s, %s", g.Qty, l.Code, x.Name))
	})
	return g.Code, err
}

// keepPerson finds or adds the person and checks the limit of the campaign.
func (s *Service) keepPerson(tx *store.Tx, c Campaign, g Gift) (int64, error) {
	p := g.Person
	switch {
	case p.Email == "" && p.Phone == "":
		return 0, fault.Invalid("email", "Enter an e-mail address or a phone number, or count the sample without a person.")
	case p.Email != "" && (!strings.Contains(p.Email[1:], "@") || strings.ContainsAny(p.Email, " ,;") || strings.HasSuffix(p.Email, "@")):
		return 0, fault.Invalid("email", "This is not an e-mail address.")
	case p.Phone != "" && len(p.Phone) < 6:
		return 0, fault.Invalid("phone", "This is not a phone number.")
	case !g.Agreed:
		return 0, fault.Invalid("agreed", "Without the consent of the person, nothing about the person may be recorded. Count the sample instead.")
	}
	old, known := s.samePerson(tx, p)
	if known && c.Limit > 0 {
		had := int64(0)
		for _, h := range s.handouts.List(tx, func(h Handout) bool { return h.CampaignID == c.ID && h.PersonID == old.ID && !h.Void }) {
			had += h.Qty
		}
		if had+g.Qty > c.Limit {
			return 0, fault.Invalid("qty", "This person already has %d samples of this campaign. The limit is %d.", had, c.Limit)
		}
	} else if c.Limit > 0 && g.Qty > c.Limit {
		return 0, fault.Invalid("qty", "The limit is %d per person.", c.Limit)
	}
	p.Consent, p.Agreed = s.current(tx).Version, time.Now().UTC()
	if !known {
		err := s.people.Insert(tx, &p)
		return p.ID, err
	}
	// Fill gaps, but do not overwrite what the person said before.
	if old.Name == "" {
		old.Name = p.Name
	}
	if old.Email == "" {
		old.Email = p.Email
	}
	if old.Phone == "" {
		old.Phone = p.Phone
	}
	old.Contact, old.Consent, old.Agreed = old.Contact || p.Contact, p.Consent, p.Agreed
	return old.ID, s.people.Update(tx, &old)
}

// VoidHandout takes back a wrong entry. The samples are at the site again.
func (s *Service) VoidHandout(actor string, id int64, why string) (siteID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		h, err := s.handouts.Get(tx, id)
		if err != nil {
			return err
		}
		siteID = h.SiteID
		x, err := s.sites.Get(tx, h.SiteID)
		if err != nil {
			return err
		}
		if h.Void || x.Status != SiteOpen {
			return fault.Invalid("", "Only entries of an open site can be taken back.")
		}
		if _, answered := s.responses.First(tx, func(r Response) bool { return r.HandoutID == id }); answered {
			return fault.Invalid("", "There is a response to this card, so the sample was handed out.")
		}
		h.Void, h.Why = true, why
		if err := s.handouts.Update(tx, &h); err != nil {
			return err
		}
		if err := s.move(tx, actor, Movement{LotID: h.LotID, SiteID: h.SiteID, Kind: Give, Qty: -h.Qty, Note: why}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "taken back", "handout", id, fmt.Sprintf("%d, %s", h.Qty, why))
	})
	return siteID, err
}

// HandoutRow is a handout with the names of its parts.
type HandoutRow struct {
	Handout
	Lot      string
	Site     string
	Person   Person
	Answered bool
}

func (s *Service) handoutRows(tx *store.Tx, keep func(Handout) bool) []HandoutRow {
	lots, answered := map[int64]string{}, map[int64]bool{}
	for _, l := range s.lots.List(tx, nil) {
		lots[l.ID] = l.Code
	}
	for _, r := range s.responses.List(tx, nil) {
		answered[r.HandoutID] = true
	}
	names := s.siteNames(tx)
	var out []HandoutRow
	for _, h := range s.handouts.List(tx, keep) {
		r := HandoutRow{Handout: h, Lot: lots[h.LotID], Site: names[h.SiteID], Answered: answered[h.ID]}
		if h.PersonID != 0 {
			r.Person, _ = s.people.Get(tx, h.PersonID)
		}
		out = append(out, r)
	}
	slices.Reverse(out)
	return out
}

// Handouts lists the handouts of a campaign, the newest first.
func (s *Service) Handouts(campaignID, siteID int64) (Campaign, []HandoutRow, error) {
	var c Campaign
	var out []HandoutRow
	err := s.db.View(func(tx *store.Tx) (err error) {
		if c, err = s.campaigns.Get(tx, campaignID); err != nil {
			return err
		}
		out = s.handoutRows(tx, func(h Handout) bool { return h.CampaignID == campaignID && (siteID == 0 || h.SiteID == siteID) })
		return nil
	})
	return c, out, err
}

// PersonRow is a person with the number of samples.
type PersonRow struct {
	Person
	Samples int64
	Last    Day
	Due     bool // the time for keeping the data is over
}

// dueDays returns for each person the day on which the data must be erased,
// "" while a campaign is still running.
func (s *Service) dueDays(tx *store.Tx) map[int64]Day {
	keep := s.current(tx).Retention
	ends := map[int64]Day{}
	for _, c := range s.campaigns.List(tx, nil) {
		if c.Status == Closed {
			ends[c.ID] = c.ClosedOn.Add(keep)
		}
	}
	out, open := map[int64]Day{}, map[int64]bool{}
	for _, h := range s.handouts.List(tx, func(h Handout) bool { return h.PersonID != 0 }) {
		if end := ends[h.CampaignID]; end == "" {
			open[h.PersonID] = true
		} else {
			out[h.PersonID] = max(out[h.PersonID], end)
		}
	}
	for id := range open {
		delete(out, id)
	}
	return out
}

// People searches people by name or contact.
func (s *Service) People(q string) (list []PersonRow, due int, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		days, sum, last := s.dueDays(tx), map[int64]int64{}, map[int64]Day{}
		for _, h := range s.handouts.List(tx, func(h Handout) bool { return h.PersonID != 0 && !h.Void }) {
			sum[h.PersonID] += h.Qty
			last[h.PersonID] = max(last[h.PersonID], DayOf(h.CreatedAt))
		}
		for _, p := range s.people.List(tx, nil) {
			r := PersonRow{Person: p, Samples: sum[p.ID], Last: last[p.ID]}
			r.Due = days[p.ID] != "" && days[p.ID] <= Today()
			if r.Due {
				due++
			}
			if has(p.Name+" "+p.Email+" "+p.Phone, q) {
				list = append(list, r)
			}
		}
		return nil
	})
	sort.SliceStable(list, func(a, b int) bool {
		return strings.ToLower(list[a].Text()) < strings.ToLower(list[b].Text())
	})
	return list, due, err
}

// PersonView is everything that is stored about a person.
type PersonView struct {
	Person
	Text      string // consent text of the version the person agreed to
	EraseOn   Day
	Handouts  []HandoutRow
	Responses []ResponseRow
	Entries   []audit.Entry
}

// ResponseRow is a response with its questions.
type ResponseRow struct {
	Response
	Campaign Campaign
}

// PersonByID returns everything about a person, also as the answer to a
// request for access.
func (s *Service) PersonByID(id int64) (PersonView, error) {
	var v PersonView
	err := s.db.View(func(tx *store.Tx) (err error) {
		if v.Person, err = s.people.Get(tx, id); err != nil {
			return err
		}
		if x, ok := s.consents.First(tx, func(x Consent) bool { return x.Version == v.Consent }); ok {
			v.Text = x.Text
		}
		v.EraseOn = s.dueDays(tx)[id]
		v.Handouts = s.handoutRows(tx, func(h Handout) bool { return h.PersonID == id })
		for _, h := range v.Handouts {
			for _, r := range s.responses.List(tx, func(r Response) bool { return r.HandoutID == h.ID }) {
				c, _ := s.campaigns.Get(tx, r.CampaignID)
				v.Responses = append(v.Responses, ResponseRow{r, c})
			}
		}
		v.Entries = s.log.For(tx, "person", id)
		return nil
	})
	return v, err
}

// UpdatePerson corrects the data of a person, or takes back or gives the
// permission to be contacted.
func (s *Service) UpdatePerson(actor string, in Person) error {
	in.Email, in.Phone = mail(in.Email), phone(in.Phone)
	if in.Email == "" && in.Phone == "" {
		return fault.Invalid("email", "Enter an e-mail address or a phone number.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.people.Get(tx, in.ID)
		if err != nil {
			return err
		}
		if x, dup := s.people.First(tx, func(x Person) bool {
			return x.ID != in.ID && (in.Email != "" && x.Email == in.Email || in.Phone != "" && x.Phone == in.Phone)
		}); dup {
			return fault.Invalid("email", "Person number %d already has this address or phone number.", x.ID)
		}
		detail := "data corrected"
		if p.Contact != in.Contact {
			detail = fmt.Sprintf("may be contacted: %t", in.Contact)
		}
		p.Name, p.Email, p.Phone, p.Contact = in.Name, in.Email, in.Phone, in.Contact
		if err := s.people.Update(tx, &p); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "person", p.ID, detail)
	})
}

// erase removes a person. The handouts stay for the count of samples, but
// nothing leads back to the person: the link and the answers in own words go.
func (s *Service) erase(tx *store.Tx, actor string, id int64) error {
	if _, err := s.people.Get(tx, id); err != nil {
		return err
	}
	for _, h := range s.handouts.List(tx, func(h Handout) bool { return h.PersonID == id }) {
		for _, r := range s.responses.List(tx, func(r Response) bool { return r.HandoutID == h.ID }) {
			c, err := s.campaigns.Get(tx, r.CampaignID)
			if err != nil {
				return err
			}
			answers := map[int]string{}
			for _, q := range c.Questions {
				if a := r.Answers[q.No]; a != "" && q.Kind != Words {
					answers[q.No] = a
				}
			}
			r.Answers = answers
			if err := s.responses.Update(tx, &r); err != nil {
				return err
			}
		}
		h.PersonID, h.Erased = 0, true
		if err := s.handouts.Update(tx, &h); err != nil {
			return err
		}
	}
	if err := s.people.Delete(tx, id); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "erased", "person", id, "")
}

// ErasePerson removes a person for good, also from the files of the database.
func (s *Service) ErasePerson(actor string, id int64) error {
	if err := s.db.Update(func(tx *store.Tx) error { return s.erase(tx, actor, id) }); err != nil {
		return err
	}
	return s.db.Purge()
}

// EraseDue removes everybody whose time is over.
func (s *Service) EraseDue(actor string) (int, error) {
	n := 0
	err := s.db.Update(func(tx *store.Tx) error {
		for id, day := range s.dueDays(tx) {
			if day <= Today() {
				if err := s.erase(tx, actor, id); err != nil {
					return err
				}
				n++
			}
		}
		if n == 0 {
			return fault.Invalid("", "Nobody's data has to be erased today.")
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, s.db.Purge()
}

// EraseByCode lets a person remove the own data with the code on the card and
// the address or phone number that was given. Both must fit; the answer does
// not say which one is wrong.
func (s *Service) EraseByCode(code, contact string) error {
	wrong := fault.Invalid("contact", "Code and address do not belong together. Check both, or write to the contact below.")
	code = upper(code)
	err := s.db.Update(func(tx *store.Tx) error {
		h, ok := s.handouts.First(tx, func(h Handout) bool { return code != "" && h.Code == code && h.PersonID != 0 })
		if !ok {
			return wrong
		}
		p, err := s.people.Get(tx, h.PersonID)
		if err != nil {
			return err
		}
		if m, t := mail(contact), phone(contact); (p.Email == "" || p.Email != m) && (p.Phone == "" || p.Phone != t) {
			return wrong
		}
		return s.erase(tx, "public page", p.ID)
	})
	if err != nil {
		return err
	}
	return s.db.Purge()
}

// Reminder is a person who may be asked for a response.
type Reminder struct {
	Person Person
	Code   string
	Day    Day
}

// Reminders lists people of a campaign who agreed to be contacted, have not
// answered and got the sample long enough ago. The export is recorded.
func (s *Service) Reminders(actor string, campaignID int64) ([]Reminder, error) {
	var out []Reminder
	err := s.db.Update(func(tx *store.Tx) error {
		c, err := s.campaigns.Get(tx, campaignID)
		if err != nil {
			return err
		}
		if c.Status != Running {
			return fault.Invalid("", "Responses are collected only while the campaign is running.")
		}
		out = s.reminders(tx, campaignID)
		if len(out) == 0 {
			return fault.Invalid("", "There is nobody to remind at the moment.")
		}
		return s.log.Add(tx, actor, "contacts exported", "campaign", campaignID, fmt.Sprintf("%d people for a reminder", len(out)))
	})
	return out, err
}

func (s *Service) reminders(tx *store.Tx, campaignID int64) []Reminder {
	var out []Reminder
	latest, seen := Today().Add(-s.current(tx).Reminder), map[int64]bool{}
	rows := s.handoutRows(tx, func(h Handout) bool { return h.CampaignID == campaignID && !h.Void && h.PersonID != 0 })
	for _, h := range rows {
		if h.Answered {
			seen[h.PersonID] = true
		}
	}
	for _, h := range rows {
		if day := DayOf(h.CreatedAt); h.Person.Contact && !seen[h.PersonID] && day <= latest {
			seen[h.PersonID] = true
			out = append(out, Reminder{h.Person, h.Code, day})
		}
	}
	return out
}
