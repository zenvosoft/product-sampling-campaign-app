package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/product-sampling-campaign-app/internal/platform/audit"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
)

func (s *Service) current(tx *store.Tx) Settings {
	if x, ok := s.settings.First(tx, func(Settings) bool { return true }); ok {
		return x
	}
	return defaults()
}

// Settings returns the rules about personal data.
func (s *Service) Settings() (Settings, error) {
	var out Settings
	err := s.db.View(func(tx *store.Tx) error {
		out = s.current(tx)
		return nil
	})
	return out, err
}

// SaveSettings changes the rules. A changed consent text becomes a new
// version, and older versions are kept as proof of what people agreed to.
func (s *Service) SaveSettings(actor string, in Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		old := s.current(tx)
		in.Meta, in.Version = old.Meta, old.Version
		if in.Consent != old.Consent {
			in.Version++
			if err := s.consents.Insert(tx, &Consent{Version: in.Version, Text: in.Consent}); err != nil {
				return err
			}
		}
		save := s.settings.Update
		if in.ID == 0 {
			save = s.settings.Insert
		}
		if err := save(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "settings", in.ID, fmt.Sprintf("consent text version %d, keep for %d days, remind after %d days", in.Version, in.Retention, in.Reminder))
	})
}

// Products lists products by code.
func (s *Service) Products(activeOnly bool) ([]Product, error) {
	var out []Product
	err := s.db.View(func(tx *store.Tx) error {
		out = s.products.List(tx, func(p Product) bool { return p.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// ProductByID returns one product.
func (s *Service) ProductByID(id int64) (Product, error) {
	var p Product
	err := s.db.View(func(tx *store.Tx) (err error) {
		p, err = s.products.Get(tx, id)
		return err
	})
	return p, err
}

// SaveProduct adds a product (ID 0) or changes one.
func (s *Service) SaveProduct(actor string, in Product) error {
	in.Code = upper(in.Code)
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(p Product) bool { return p.Code == in.Code && p.ID != in.ID }); dup {
			return fault.Invalid("code", "There is already a product with the code %s.", in.Code)
		}
		action, save := "created", s.products.Insert
		if in.ID != 0 {
			old, err := s.products.Get(tx, in.ID)
			if err != nil {
				return err
			}
			in.Meta = old.Meta
			action, save = "changed", s.products.Update
		}
		if err := save(tx, &in); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "product", in.ID, fmt.Sprintf("%s, cost %g, in use %t", in.Label(), in.Cost, in.Active))
	})
}

// where is the place of stock: a lot in the store (site 0) or at a site.
type where struct{ lot, site int64 }

// ledger adds up the movements. Every movement at a site except issue takes
// stock from the site; issue and return also change the store.
func (s *Service) ledger(tx *store.Tx) map[where]int64 {
	out := map[where]int64{}
	for _, m := range s.moves.List(tx, nil) {
		shop, site := where{m.LotID, 0}, where{m.LotID, m.SiteID}
		switch m.Kind {
		case Receive:
			out[shop] += m.Qty
		case Issue:
			out[shop] -= m.Qty
			out[site] += m.Qty
		case Return:
			out[site] -= m.Qty
			out[shop] += m.Qty
		default: // give, waste and missing leave for good, also from the store
			out[site] -= m.Qty
		}
	}
	return out
}

func (s *Service) move(tx *store.Tx, actor string, m Movement) error {
	m.By = actor
	return s.moves.Insert(tx, &m)
}

// LotRow is a lot with its stock.
type LotRow struct {
	Lot
	Product Product
	Store   int64 // in the store
	Sites   int64 // at open sites
	Given   int64
	Lost    int64 // waste and missing
}

// Total is what was received.
func (r LotRow) Total() int64 { return r.Store + r.Sites + r.Given + r.Lost }

// State says whether the lot can be used.
func (r LotRow) State() string {
	switch {
	case r.Blocked:
		return "Blocked"
	case r.Expired():
		return "Expired"
	case r.Best != "" && r.Best <= Today().Add(30):
		return "Expires soon"
	}
	return "Usable"
}

// Kind is the badge colour of the state.
func (r LotRow) Kind() string {
	return map[string]string{"Blocked": "bad", "Expired": "bad", "Expires soon": "warn", "Usable": "good"}[r.State()]
}

func (s *Service) lotRows(tx *store.Tx, keep func(Lot) bool) []LotRow {
	stock := s.ledger(tx)
	given, lost, sites := map[int64]int64{}, map[int64]int64{}, map[int64]int64{}
	for _, m := range s.moves.List(tx, nil) {
		switch m.Kind {
		case Give:
			given[m.LotID] += m.Qty
		case Waste, Missing:
			lost[m.LotID] += m.Qty
		}
	}
	for w, n := range stock {
		if w.site != 0 {
			sites[w.lot] += n
		}
	}
	var out []LotRow
	for _, l := range s.lots.List(tx, keep) {
		r := LotRow{Lot: l, Store: stock[where{l.ID, 0}], Sites: sites[l.ID], Given: given[l.ID], Lost: lost[l.ID]}
		r.Product, _ = s.products.Get(tx, l.ProductID)
		out = append(out, r)
	}
	// The lot that expires first is used first. Lots without a date come last.
	sort.SliceStable(out, func(a, b int) bool {
		x, y := out[a].Best, out[b].Best
		if x == "" || y == "" {
			return x != "" && y == ""
		}
		return x < y
	})
	return out
}

// Lots lists lots. state: "" = with stock, "all" = all.
func (s *Service) Lots(q, state string) ([]LotRow, error) {
	var out []LotRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range s.lotRows(tx, nil) {
			if has(r.Code+" "+r.Product.Label(), q) && (state == "all" || r.Store+r.Sites > 0 || r.Blocked) {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

// ReceiveLot books samples into the store: a new lot, or more of a known one.
func (s *Service) ReceiveLot(actor string, in Lot, qty int64, note string) error {
	in.Code = upper(in.Code)
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.products.Get(tx, in.ProductID)
		if err != nil {
			return err
		}
		l, known := s.lots.First(tx, func(l Lot) bool { return l.ProductID == in.ProductID && l.Code == in.Code })
		if known && l.Best != in.Best {
			return fault.Invalid("best", "Lot %s is known with the last day of use %s.", l.Code, l.Best.Text())
		}
		if !known {
			if in.Expired() {
				return fault.Invalid("best", "This lot has already expired.")
			}
			l = Lot{ProductID: in.ProductID, Code: in.Code, Best: in.Best}
			if err := s.lots.Insert(tx, &l); err != nil {
				return err
			}
		}
		if err := s.move(tx, actor, Movement{LotID: l.ID, Kind: Receive, Qty: qty, Note: note}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "received", "lot", l.ID, fmt.Sprintf("%d of %s, lot %s", qty, p.Code, l.Code))
	})
}

// ScrapLot takes samples out of the store.
func (s *Service) ScrapLot(actor string, id, qty int64, why string) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.lots.Get(tx, id)
		if err != nil {
			return err
		}
		if have := s.ledger(tx)[where{id, 0}]; qty > have {
			return fault.Invalid("qty", "There are only %d in the store.", have)
		}
		if err := s.move(tx, actor, Movement{LotID: id, Kind: Waste, Qty: qty, Note: why}); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "scrapped", "lot", id, fmt.Sprintf("%d of lot %s, %s", qty, l.Code, why))
	})
}

// BlockLot stops the use of a lot at once, or allows it again.
func (s *Service) BlockLot(actor string, id int64, block bool, why string) error {
	return s.db.Update(func(tx *store.Tx) error {
		l, err := s.lots.Get(tx, id)
		if err != nil {
			return err
		}
		if l.Blocked == block {
			return fault.Invalid("", "Nothing to change: the lot is already in this state.")
		}
		action := "released"
		if block {
			action = "blocked"
		}
		l.Blocked, l.Why = block, why
		if err := s.lots.Update(tx, &l); err != nil {
			return err
		}
		return s.log.Add(tx, actor, action, "lot", id, l.Code+", "+why)
	})
}

// Trace is where the samples of a lot went.
type Trace struct {
	LotRow
	Moves   []MoveRow
	People  []Reached // with a way to reach them
	Unknown int64     // samples given to people who are not known
	Entries []audit.Entry
}

// MoveRow is a movement with its site.
type MoveRow struct {
	Movement
	Site string
}

// Reached is a person who received samples.
type Reached struct {
	Handout
	Person Person
	Site   string
}

// TraceLot follows a lot to the sites and people, for a recall.
func (s *Service) TraceLot(id int64) (Trace, error) {
	var t Trace
	err := s.db.View(func(tx *store.Tx) error {
		rows := s.lotRows(tx, func(l Lot) bool { return l.ID == id })
		if len(rows) == 0 {
			return store.ErrNotFound
		}
		t.LotRow = rows[0]
		names := s.siteNames(tx)
		for _, m := range s.moves.List(tx, func(m Movement) bool { return m.LotID == id && m.Kind != Give }) {
			name := "Store"
			if m.SiteID != 0 {
				name = names[m.SiteID]
			}
			t.Moves = append(t.Moves, MoveRow{m, name})
		}
		for _, h := range s.handouts.List(tx, func(h Handout) bool { return h.LotID == id && !h.Void }) {
			if p, err := s.people.Get(tx, h.PersonID); err == nil {
				t.People = append(t.People, Reached{h, p, names[h.SiteID]})
			} else {
				t.Unknown += h.Qty
			}
		}
		t.Entries = s.log.For(tx, "lot", id)
		return nil
	})
	return t, err
}

func (s *Service) siteNames(tx *store.Tx) map[int64]string {
	codes, out := map[int64]string{}, map[int64]string{}
	for _, c := range s.campaigns.List(tx, nil) {
		codes[c.ID] = c.Code
	}
	for _, x := range s.sites.List(tx, nil) {
		out[x.ID] = codes[x.CampaignID] + ", " + x.Name
	}
	return out
}
