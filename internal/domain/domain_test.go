package domain

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zenvosoft.com/product-sampling-campaign-app/internal/platform/audit"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
)

// field is a running campaign with one open site and 100 samples of one lot.
func field(t *testing.T) (s *Service, dir string) {
	t.Helper()
	dir = t.TempDir()
	db, err := store.Open(dir)
	must(t, err)
	t.Cleanup(func() { _ = db.Close() })
	s = New(db, audit.New(db))
	must(t, db.Load())
	must(t, s.SaveSettings("mia", Settings{Company: "Tea Ltd", Contact: "privacy desk", Consent: "I agree.", Retention: 30, Reminder: 0}))
	must(t, s.SaveProduct("mia", Product{Code: "t1", Name: "Tea", Cost: 0.5, Active: true}))
	must(t, s.ReceiveLot("mia", Lot{ProductID: 1, Code: "a", Best: Today().Add(60)}, 150, ""))
	id, err := s.CreateCampaign("mia", Campaign{Code: "c1", Name: "Spring", ProductID: 1, Start: Today(), End: Today().Add(10), Goal: 100, Cost: 20, Limit: 2, OpenCode: "SPRING"}, 0)
	must(t, err)
	must(t, s.SaveQuestion("mia", id, Question{Text: "How likely will you recommend it?", Kind: Recommend}))
	must(t, s.SaveQuestion("mia", id, Question{Text: "What did you like?", Kind: Words}))
	must(t, s.StartCampaign("mia", id))
	must(t, s.SaveSite("mia", Site{CampaignID: id, Name: "Station", Day: Today(), Planned: 80, Cost: 30}))
	must(t, s.SupplySite("mia", 1, 1, 100))
	return s, dir
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.005 {
		t.Errorf("%s = %.3f, want %.3f", what, got, want)
	}
}

func anna(qty int64, code string) Gift {
	return Gift{SiteID: 1, LotID: 1, Qty: qty, Known: true, Agreed: true, Code: code, Person: Person{Name: "Anna Example", Email: "Anna@Example.org", Contact: true}}
}

func TestResultOfACampaign(t *testing.T) {
	s, _ := field(t)
	give := func(g Gift) {
		t.Helper()
		_, err := s.GiveSamples("ben", g)
		must(t, err)
	}
	give(Gift{SiteID: 1, LotID: 1, Qty: 75})
	give(anna(1, "CARD01"))
	for _, code := range []string{"CARD02", "CARD03", "CARD04"} {
		give(Gift{SiteID: 1, LotID: 1, Qty: 1, Code: code})
	}
	must(t, s.Respond("web", "card01", map[int]string{1: "10", 2: "The smell"}, Bought))
	must(t, s.Respond("web", "CARD02", map[int]string{1: "6"}, Plans))
	must(t, s.Respond("web", "SPRING", map[int]string{1: "9"}, Bought))
	must(t, s.Respond("web", "SPRING", map[int]string{1: "8"}, WontBuy))
	must(t, s.CloseSite("ben", 1, map[int64]Count{1: {Returned: 16, Waste: 3}}, "Two were taken away"))
	v, err := s.CampaignByID(1)
	must(t, err)
	r := v.Totals
	if r.Given != 79 || r.Back != 16 || r.Wasted != 3 || r.Missing != 2 || r.Cards != 4 || r.Answers != 2 || r.Bought != 1 || v.Open != 2 {
		t.Fatalf("totals: %+v, open %d", r, v.Open)
	}
	// (79 + 3 + 2) × 0.50 + 30 site + 20 campaign = 92
	near(t, "cost", r.Cost, 92)
	near(t, "cost per sample", r.CostPerSample(), 92.0/79)
	near(t, "cost per buyer", r.CostPerBuyer(), 92)
	near(t, "response rate", r.ResponseRate(), 50)
	near(t, "buyers", r.BuyRate(), 50)
	near(t, "loss", r.LossRate(), 5.0/84*100)
	// Answers 10, 6, 9, 8: two fans, one critic, four in all.
	near(t, "recommendation", v.Questions[0].Score, 25)
	near(t, "mean", v.Questions[0].Mean, 8.25)
	lots, err := s.Lots("", "all")
	must(t, err)
	if l := lots[0]; l.Store != 66 || l.Sites != 0 || l.Given != 79 || l.Lost != 5 || l.Total() != 150 {
		t.Errorf("lot: %+v", l)
	}
}

func TestLimitHoldsForTheSamePerson(t *testing.T) {
	s, _ := field(t)
	if _, err := s.GiveSamples("ben", anna(3, "")); err == nil {
		t.Error("three samples at once were accepted, the limit is two")
	}
	_, err := s.GiveSamples("ben", anna(1, ""))
	must(t, err)
	_, err = s.GiveSamples("ben", anna(1, ""))
	must(t, err)
	again := anna(1, "")
	again.Person = Person{Name: "A. E.", Email: " anna@example.ORG "}
	if _, err := s.GiveSamples("ben", again); err == nil {
		t.Error("the same address in other letters passed the limit")
	}
	if list, _, _ := s.People(""); len(list) != 1 || list[0].Samples != 2 {
		t.Errorf("people: %+v", list)
	}
}

func TestNobodyIsRecordedWithoutConsent(t *testing.T) {
	s, _ := field(t)
	g := anna(1, "")
	g.Agreed = false
	if _, err := s.GiveSamples("ben", g); err == nil {
		t.Fatal("recorded without consent")
	}
	if list, _, _ := s.People(""); len(list) != 0 {
		t.Error("the person was kept although the handout was refused")
	}
}

func TestBlockedAndExpiredLotsStay(t *testing.T) {
	s, _ := field(t)
	must(t, s.BlockLot("mia", 1, true, "Glass found"))
	if _, err := s.GiveSamples("ben", Gift{SiteID: 1, LotID: 1, Qty: 1}); err == nil {
		t.Error("a blocked lot was handed out")
	}
	if err := s.SupplySite("mia", 1, 1, 1); err == nil {
		t.Error("a blocked lot was sent out")
	}
	must(t, s.BlockLot("mia", 1, false, "Checked"))
	must(t, s.db.Update(func(tx *store.Tx) error {
		l, err := s.lots.Get(tx, 1)
		if err != nil {
			return err
		}
		l.Best = Today().Add(-1)
		return s.lots.Update(tx, &l)
	}))
	if _, err := s.GiveSamples("ben", Gift{SiteID: 1, LotID: 1, Qty: 1}); err == nil {
		t.Error("an expired lot was handed out")
	}
}

// After erasing, no file of the database may contain the person or what the
// person wrote. The numbers of the campaign stay.
func TestErasedDataIsGoneFromTheDisk(t *testing.T) {
	s, dir := field(t)
	_, err := s.GiveSamples("ben", anna(1, "CARD01"))
	must(t, err)
	must(t, s.Respond("web", "CARD01", map[int]string{1: "10", 2: "I am Anna Example"}, Bought))
	if s.EraseByCode("CARD01", "other@example.org") == nil || s.EraseByCode("CARD02", "anna@example.org") == nil {
		t.Fatal("erased with wrong data")
	}
	must(t, s.EraseByCode("card01", "ANNA@example.org"))
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	must(t, err)
	if len(files) == 0 {
		t.Fatal("no files found")
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue // a lock file
		}
		if text := strings.ToLower(string(raw)); strings.Contains(text, "anna") {
			t.Errorf("%s still contains the person", filepath.Base(f))
		}
	}
	v, err := s.CampaignByID(1)
	must(t, err)
	if v.Totals.Given != 1 || v.Totals.Answers != 1 || v.Questions[0].N != 1 || v.Questions[1].N != 0 {
		t.Errorf("result after erasing: %+v", v.Totals)
	}
}

func TestRetentionStartsWhenTheLastCampaignCloses(t *testing.T) {
	s, _ := field(t)
	_, err := s.GiveSamples("ben", anna(1, ""))
	must(t, err)
	if _, err := s.EraseDue("mia"); err == nil {
		t.Fatal("erased while the campaign is running")
	}
	must(t, s.CloseSite("ben", 1, map[int64]Count{1: {Returned: 99}}, ""))
	must(t, s.CloseCampaign("mia", 1, "Fine"))
	if _, err := s.EraseDue("mia"); err == nil {
		t.Fatal("erased 30 days too early")
	}
	must(t, s.db.Update(func(tx *store.Tx) error {
		c, err := s.campaigns.Get(tx, 1)
		if err != nil {
			return err
		}
		c.ClosedOn = Today().Add(-30)
		return s.campaigns.Update(tx, &c)
	}))
	if n, err := s.EraseDue("mia"); n != 1 || err != nil {
		t.Errorf("erased %d, %v", n, err)
	}
}

func TestCodes(t *testing.T) {
	a, b := NewCode(), NewCode()
	if a == b || checkCode(a) != nil || strings.ContainsAny(a, "01OIL") {
		t.Errorf("codes %s and %s", a, b)
	}
	for _, bad := range []string{"SHORT", "WITH SPACE", "ÄÖÜÄÖÜ", "ABCDEFGHIJKLMNOPQRSTU"} {
		if checkCode(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if phone("+49 (69) 12-34") != "+49691234" || phone("069/1234") != "0691234" {
		t.Error("phone numbers are not brought into one form")
	}
}
