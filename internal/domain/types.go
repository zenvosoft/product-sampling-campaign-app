// Package domain holds the rules of sampling campaigns: products and lots,
// sites, who received samples, consent, responses and their evaluation. It
// knows nothing about HTTP.
package domain

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/product-sampling-campaign-app/internal/platform/audit"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
)

// States of a campaign.
const (
	Draft   = "draft"
	Running = "running"
	Closed  = "closed"
)

// States of a site.
const (
	SitePlanned = "planned"
	SiteOpen    = "open"
	SiteClosed  = "closed"
)

// Kinds of stock movements.
const (
	Receive = "receive" // supplier to store
	Issue   = "issue"   // store to site
	Give    = "give"    // site to people
	Return  = "return"  // site to store
	Waste   = "waste"   // broken, opened, expired
	Missing = "missing" // not there when the site was counted
)

// Kinds of questions.
const (
	Rating    = "rating"    // 1 to 5
	Recommend = "recommend" // 0 to 10
	YesNo     = "yesno"
	Choice    = "choice"
	Words     = "text"
)

// Answers about buying.
const (
	Bought  = "bought"
	Plans   = "plans"
	WontBuy = "no"
)

// Settings are the rules about personal data. There is one record.
type Settings struct {
	store.Meta
	Company   string `json:"company"`   // who is responsible for the data
	Contact   string `json:"contact"`   // where people can ask
	Consent   string `json:"consent"`   // text that people agree to
	Version   int    `json:"version"`   // counts the changes of the text
	Retention int    `json:"retention"` // days after the end of a campaign
	Reminder  int    `json:"reminder"`  // days after which people can be asked for a response
}

func defaults() Settings { return Settings{Retention: 180, Reminder: 7} }

// Consent is one version of the text people agree to.
type Consent struct {
	store.Meta
	Version int    `json:"version"`
	Text    string `json:"text"`
}

// Product is a product that is given away.
type Product struct {
	store.Meta
	Code   string  `json:"code"`
	Name   string  `json:"name"`
	Size   string  `json:"size"`
	Cost   float64 `json:"cost"`   // per sample, with its packaging
	Notice string  `json:"notice"` // allergens and warnings that staff must tell
	Active bool    `json:"active"`
}

// Label is the code and name.
func (p Product) Label() string { return p.Code + " " + p.Name }

// Lot is a production lot of samples.
type Lot struct {
	store.Meta
	ProductID int64  `json:"product_id"`
	Code      string `json:"code"`
	Best      Day    `json:"best"` // last day of use, "" = none
	Blocked   bool   `json:"blocked"`
	Why       string `json:"why"`
}

// Expired reports whether the last day of use is over.
func (l Lot) Expired() bool { return l.Best != "" && l.Best < Today() }

// Usable reports whether samples of the lot may be given away.
func (l Lot) Usable() bool { return !l.Blocked && !l.Expired() }

// Movement changes the stock of a lot. Site 0 is the store.
type Movement struct {
	store.Meta
	LotID  int64  `json:"lot_id"`
	SiteID int64  `json:"site_id"`
	Kind   string `json:"kind"`
	Qty    int64  `json:"qty"`
	Note   string `json:"note"`
	By     string `json:"by"`
}

// KindText is the movement in words.
func (m Movement) KindText() string {
	return map[string]string{Receive: "Received", Issue: "Sent to site", Give: "Handed out", Return: "Back from site", Waste: "Waste", Missing: "Missing"}[m.Kind]
}

// Question is asked after people have tried the sample.
type Question struct {
	No      int      `json:"no"`
	Text    string   `json:"text"`
	Kind    string   `json:"kind"`
	Choices []string `json:"choices"`
}

// Options are the possible answers; nil for free text.
func (q Question) Options() []string {
	switch q.Kind {
	case Rating:
		return []string{"1", "2", "3", "4", "5"}
	case Recommend:
		return []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
	case YesNo:
		return []string{"yes", "no"}
	case Choice:
		return q.Choices
	}
	return nil
}

// KindText is the kind in words.
func (q Question) KindText() string {
	return map[string]string{Rating: "Rating 1 to 5", Recommend: "Recommend 0 to 10", YesNo: "Yes or no", Choice: "Choice", Words: "Own words"}[q.Kind]
}

// Hint explains the ends of a scale.
func (q Question) Hint() string {
	switch q.Kind {
	case Rating:
		return "1 = very bad, 5 = very good"
	case Recommend:
		return "0 = not at all likely, 10 = very likely"
	}
	return ""
}

// Campaign gives samples of one product away.
type Campaign struct {
	store.Meta
	Code      string     `json:"code"`
	Name      string     `json:"name"`
	ProductID int64      `json:"product_id"`
	Start     Day        `json:"start"`
	End       Day        `json:"end"`
	Goal      int64      `json:"goal"`      // samples
	Responses int64      `json:"responses"` // goal
	Cost      float64    `json:"cost"`      // that belongs to no site
	Limit     int64      `json:"limit"`     // samples per person, 0 = no limit
	MinAge    int        `json:"min_age"`
	OpenCode  string     `json:"open_code"` // one code for everybody, "" = none
	Questions []Question `json:"questions"`
	Status    string     `json:"status"`
	ClosedOn  Day        `json:"closed_on"`
	Lessons   string     `json:"lessons"`
}

// Label is the code and name.
func (c Campaign) Label() string { return c.Code + " " + c.Name }

// StatusText is the state in words.
func (c Campaign) StatusText() string {
	return map[string]string{Draft: "Draft", Running: "Running", Closed: "Closed"}[c.Status]
}

// StatusKind is the badge colour.
func (c Campaign) StatusKind() string {
	return map[string]string{Draft: "muted", Running: "good", Closed: "info"}[c.Status]
}

// Site is one place and day on which samples are given away.
type Site struct {
	store.Meta
	CampaignID int64   `json:"campaign_id"`
	Name       string  `json:"name"`
	Place      string  `json:"place"`
	Day        Day     `json:"day"`
	Staff      string  `json:"staff"` // user name
	Planned    int64   `json:"planned"`
	Cost       float64 `json:"cost"` // stand, staff, travel
	Status     string  `json:"status"`
	Note       string  `json:"note"`
}

// StatusText is the state in words.
func (s Site) StatusText() string {
	return map[string]string{SitePlanned: "Planned", SiteOpen: "Open", SiteClosed: "Closed"}[s.Status]
}

// StatusKind is the badge colour.
func (s Site) StatusKind() string {
	return map[string]string{SitePlanned: "muted", SiteOpen: "good", SiteClosed: "info"}[s.Status]
}

// Person received samples and agreed that this is recorded.
type Person struct {
	store.Meta
	Name    string    `json:"name"`
	Email   string    `json:"email"`
	Phone   string    `json:"phone"`
	Contact bool      `json:"contact"` // may be contacted
	Consent int       `json:"consent"` // version of the text
	Agreed  time.Time `json:"agreed"`
}

// Text is the name, or else how the person can be reached.
func (p Person) Text() string {
	for _, x := range []string{p.Name, p.Email, p.Phone} {
		if x != "" {
			return x
		}
	}
	return "–"
}

// Handout is one act of giving samples away.
type Handout struct {
	store.Meta
	CampaignID int64  `json:"campaign_id"`
	SiteID     int64  `json:"site_id"`
	LotID      int64  `json:"lot_id"`
	Qty        int64  `json:"qty"`
	PersonID   int64  `json:"person_id"` // 0 = not known
	Code       string `json:"code"`      // on the card, "" = only counted
	By         string `json:"by"`
	Void       bool   `json:"void"`
	Why        string `json:"why"`
	Erased     bool   `json:"erased"` // there was a person
}

// Response is what somebody said about the sample.
type Response struct {
	store.Meta
	CampaignID int64          `json:"campaign_id"`
	HandoutID  int64          `json:"handout_id"` // 0 = through the open code
	Answers    map[int]string `json:"answers"`
	Buy        string         `json:"buy"`
	Source     string         `json:"source"`
}

// BuyText is the answer about buying in words.
func (r Response) BuyText() string {
	return map[string]string{Bought: "Has bought it", Plans: "Wants to buy it", WontBuy: "Will not buy it"}[r.Buy]
}

// Service holds the tables and applies the rules.
type Service struct {
	db  *store.DB
	log *audit.Log

	settings  *store.Table[Settings, *Settings]
	consents  *store.Table[Consent, *Consent]
	products  *store.Table[Product, *Product]
	lots      *store.Table[Lot, *Lot]
	moves     *store.Table[Movement, *Movement]
	campaigns *store.Table[Campaign, *Campaign]
	sites     *store.Table[Site, *Site]
	people    *store.Table[Person, *Person]
	handouts  *store.Table[Handout, *Handout]
	responses *store.Table[Response, *Response]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:  store.NewTable[Settings](db, "settings"),
		consents:  store.NewTable[Consent](db, "consents"),
		products:  store.NewTable[Product](db, "products"),
		lots:      store.NewTable[Lot](db, "lots"),
		moves:     store.NewTable[Movement](db, "movements"),
		campaigns: store.NewTable[Campaign](db, "campaigns"),
		sites:     store.NewTable[Site](db, "sites"),
		people:    store.NewTable[Person](db, "people"),
		handouts:  store.NewTable[Handout](db, "handouts"),
		responses: store.NewTable[Response](db, "responses"),
	}
}

func has(text, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

func upper(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func share(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// fits checks an answer against its question.
func (q Question) fits(answer string) bool {
	if q.Kind == Words {
		return true
	}
	return slices.Contains(q.Options(), answer)
}

func number(s string) float64 {
	n, _ := strconv.ParseFloat(s, 64)
	return n
}
