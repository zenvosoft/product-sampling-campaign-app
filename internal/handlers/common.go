package handlers

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"zenvosoft.com/product-sampling-campaign-app/internal/domain"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/fault"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/store"
	"zenvosoft.com/product-sampling-campaign-app/internal/platform/web"
)

const maxRows = 20_000 // lines of one import

// formFault turns the errors of a small form without its own page into one
// message, which is shown on the page the form came from.
func formFault(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", messages[0])
}

// act is the handler of a button or a small form: read the fields, change the
// record in the address, go back to a page and say what was done. In back, %d
// stands for the ID.
func act(back, done string, do func(c *web.Ctx, id int64, f *web.Form) error) web.Handler {
	return func(c *web.Ctx) error {
		id, err := c.PathID()
		if err != nil {
			return err
		}
		f := c.Form()
		if err := do(c, id, f); err != nil {
			return err
		}
		if strings.Contains(back, "%d") {
			back := fmt.Sprintf(back, id)
			return c.Redirect(back, "ok", done)
		}
		return c.Redirect(back, "ok", done)
	}
}

// pathID reads another ID from the address, such as {stop}.
func pathID(c *web.Ctx, name string) (int64, error) {
	id, err := strconv.ParseInt(c.R.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

func queryID(c *web.Ctx, name string) int64 {
	id, err := strconv.ParseInt(c.Query(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func queryDay(c *web.Ctx, name string) domain.Day {
	d, _ := domain.ParseDay(c.Query(name))
	return d
}

// period reads from and to; the default is the last days up to today.
func period(c *web.Ctx, days int) (from, to domain.Day) {
	if to = queryDay(c, "to"); to == "" {
		to = domain.Today()
	}
	if from = queryDay(c, "from"); from == "" || from > to {
		from = to.Add(1 - days)
	}
	return from, to
}

// day reads a date field as text, so that no time zone can shift it.
func day(f *web.Form, name, label string, required bool) domain.Day {
	f.Date(name, label, required)
	d, ok := domain.ParseDay(f.Get(name))
	if ok && (d < "1990-01-01" || d > "2199-12-31") {
		f.Fail(name, label+" is not a usable year.")
	}
	return d
}

func exportLink(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// options makes the choices of a select box from plain texts.
func options(values []string) []web.Option {
	out := make([]web.Option, 0, len(values))
	for _, v := range values {
		out = append(out, web.Option{Value: v, Label: v})
	}
	return out
}

func ids(values []string) []int64 {
	var out []int64
	for _, v := range values {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func fixed(v float64, places int) string { return strconv.FormatFloat(v, 'f', places, 64) }

// importText returns the uploaded file, or the pasted text when there is no
// file.
func importText(c *web.Ctx) (string, error) {
	raw, err := c.Upload("file")
	if err != nil {
		if _, ok := fault.As(err); !ok {
			return "", err
		}
		raw = nil
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte(c.Form().Get("data"))
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", fault.Invalid("data", "Choose a CSV file or paste the lines.")
	}
	if !utf8.Valid(raw) {
		return "", fault.Invalid("data", "The file is not UTF-8 text. In Excel choose “CSV UTF-8” when you save it.")
	}
	return string(raw), nil
}

// table is a CSV text with a header line.
type table struct {
	at   map[string]int
	rows [][]string
	line []int
}

// readTable splits CSV text with commas, semicolons or tabs. Every column of
// the file must be known and every needed column must be there.
func readTable(text string, needed, known []string) (table, error) {
	t := table{at: map[string]int{}}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimLeft(text, "\n ")
	head, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	for _, sep := range []rune{';', '\t'} {
		if strings.Count(head, string(sep)) > strings.Count(head, string(r.Comma)) {
			r.Comma = sep
		}
	}
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return t, fault.Invalid("data", "The text cannot be read as CSV: %v", err)
		}
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
		}
		if len(t.at) == 0 {
			for i, name := range row {
				name = strings.ReplaceAll(strings.ToLower(name), " ", "_")
				ok := false
				for _, k := range known {
					ok = ok || k == name
				}
				if _, dup := t.at[name]; !ok || dup {
					return t, fault.Invalid("data", "The header line has the column “%s”. Possible columns, each once: %s.", name, strings.Join(known, ", "))
				}
				t.at[name] = i
			}
			for _, n := range needed {
				if _, ok := t.at[n]; !ok {
					return t, fault.Invalid("data", "The column “%s” is missing in the header line.", n)
				}
			}
			continue
		}
		if len(t.rows) == maxRows {
			return t, fault.Invalid("data", "One import can have at most %d lines. Split the file.", maxRows)
		}
		n, _ := r.FieldPos(0)
		t.rows, t.line = append(t.rows, row), append(t.line, n)
	}
	if len(t.rows) == 0 {
		return t, fault.Invalid("data", "There are no lines below the header line.")
	}
	return t, nil
}

// form returns a line as a form, so that imports and pages use the same
// checks.
func (t table) form(i int) *web.Form {
	v := map[string]string{}
	for name, at := range t.at {
		v[name] = t.rows[i][at]
	}
	return web.NewForm(v)
}

// fault names the line of the first problem.
func (t table) fault(i int, f *web.Form) error {
	if err := formFault(f); err != nil {
		return fault.Invalid("data", "Line %d: %s", t.line[i], err.Error())
	}
	return nil
}
