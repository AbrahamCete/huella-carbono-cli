package registry

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	maxPreambleRows = 60
	maxHeaderBytes  = 1 << 10 // longer texts are never compared with the headers
)

// column identifies one table column by its header, never by its letter.
type column struct {
	key      string
	header   string // normalized header without the text in parentheses
	unit     string // text that the parentheses must contain, or ""
	optional bool   // a missing optional column gives nulls and a warning
}

// sheetSpec describes one table. The first column identifies its rows: rows without it
// are blank or decorative and are skipped.
type sheetSpec struct {
	sheet   string
	columns []column
}

// normalizeHeader folds case and accents and removes all whitespace, because the
// published headers contain line breaks and stray spaces.
func normalizeHeader(s string) (name, unit string) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, foldAccents(s))
	name, unit, _ = strings.Cut(s, "(")
	return strings.TrimRight(name, "*"), unit
}

// sheetInfo is what a sheet says besides its rows.
type sheetInfo struct {
	updatedOn  *string
	totals     []PublishedTotal
	labels     textBudget           // text of the labels in totals
	missing    []string             // optional columns that are absent
	unreadable map[cellRef]struct{} // cells that should be numbers or dates but are not
}

type cellRef struct {
	row int
	key string
}

// sheetRow gives typed access to the cells of one row.
type sheetRow struct {
	position int
	cells    []cell
	index    map[string]int
	date1904 bool
	info     *sheetInfo
}

// readSheet streams the rows of a table to visit.
func readSheet(ctx context.Context, wb *workbook, shared []string, spec sheetSpec, visit func(sheetRow) error) (*sheetInfo, error) {
	info := &sheetInfo{totals: []PublishedTotal{}, unreadable: map[cellRef]struct{}{}}
	var index map[string]int
	var previous []cell
	seen, position := 0, 0
	err := wb.rows(ctx, spec.sheet, shared, func(cells []cell) error {
		if index == nil {
			if seen++; seen > maxPreambleRows {
				return formatErrorf("sheet %q has no recognizable header", spec.sheet)
			}
			found, err := spec.findHeader(cells, info)
			if err != nil {
				return err
			}
			if found == nil {
				if err := readPreamble(previous, cells, wb.date1904, info); err != nil {
					return err
				}
				previous = append(previous[:0], cells...)
			}
			index = found
			return nil
		}
		position++
		row := sheetRow{position: position, cells: cells, index: index, date1904: wb.date1904, info: info}
		if row.text(spec.columns[0].key) == nil {
			return nil
		}
		return visit(row)
	})
	if err == nil && index == nil {
		err = formatErrorf("sheet %q has no recognizable header", spec.sheet)
	}
	return info, err
}

// findHeader returns the column index if cells is the header row, which is the row that
// contains the identifying column and at least one more.
func (spec sheetSpec) findHeader(cells []cell, info *sheetInfo) (map[string]int, error) {
	type header struct {
		col  int
		unit string
	}
	headers := map[string]header{}
	duplicated := map[string]bool{}
	for i, c := range cells {
		if c.kind != cellText || len(c.text) > maxHeaderBytes {
			continue
		}
		name, unit := normalizeHeader(c.text)
		if _, dup := headers[name]; dup {
			duplicated[name] = true
		}
		headers[name] = header{i, unit}
	}
	if _, ok := headers[spec.columns[0].header]; !ok {
		return nil, nil
	}
	index := map[string]int{}
	var missing, absent []string
	for _, c := range spec.columns {
		h, ok := headers[c.header]
		switch {
		case ok && (duplicated[c.header] || !strings.Contains(h.unit, c.unit)):
			return nil, formatErrorf("column %q of sheet %q is duplicated or has another unit", c.key, spec.sheet)
		case ok:
			index[c.key] = h.col
		case c.optional:
			absent = append(absent, c.key)
		default:
			missing = append(missing, c.key)
		}
	}
	if len(index) < 2 {
		return nil, nil // a title that happens to equal the first header
	}
	if len(missing) > 0 {
		return nil, formatErrorf("sheet %q lacks the columns: %s", spec.sheet, strings.Join(missing, ", "))
	}
	info.missing = absent
	return index, nil
}

// readPreamble collects the update date and the totals above the table. The label of a
// figure is the nearest text to its left or, in horizontal layouts, the text above it.
func readPreamble(previous, cells []cell, date1904 bool, info *sheetInfo) error {
	for i, c := range cells {
		value, ok := parseNumber(c)
		if !ok {
			continue
		}
		label := ""
		for j := i - 1; j >= 0 && label == ""; j-- {
			if cells[j].kind == cellEmpty {
				continue
			}
			if _, numeric := parseNumber(cells[j]); numeric {
				break
			}
			if err := info.labels.keep(len(cells[j].text)); err != nil {
				return err
			}
			label = cleanLabel(cells[j].text)
		}
		if label == "" && i < len(previous) && previous[i].kind == cellText {
			if err := info.labels.keep(len(previous[i].text)); err != nil {
				return err
			}
			label = cleanLabel(previous[i].text)
		}
		switch folded := foldText(label); {
		case folded == "":
		case strings.HasPrefix(folded, "fecha"):
			info.updatedOn = serialDate(value, date1904)
		default:
			info.totals = append(info.totals, PublishedTotal{Label: label, Value: value})
		}
	}
	return nil
}

func cleanLabel(s string) string { return strings.Join(strings.Fields(s), " ") }

func (r sheetRow) unreadable(key string) {
	r.info.unreadable[cellRef{r.position, key}] = struct{}{}
}

func (r sheetRow) cell(key string) cell {
	if i, ok := r.index[key]; ok && i < len(r.cells) {
		return r.cells[i]
	}
	return cell{}
}

// isMissing reports the markers that the workbooks use for "no value". TrimSpace also
// removes the U+2002 spaces that some empty cells contain.
func isMissing(trimmed string) bool {
	switch trimmed {
	case "", "-", "–", "—":
		return true
	}
	return false
}

// text returns a trimmed text, or nil if it is missing. A numeric 0 in a text column is
// the result of a formula that refers to an empty cell, so it is missing as well.
func (r sheetRow) text(key string) *string {
	c := r.cell(key)
	s := strings.TrimSpace(c.text)
	if c.kind == cellEmpty || c.kind == cellOther || isMissing(s) || (c.kind == cellNumber && s == "0") {
		return nil
	}
	return &s
}

// number returns a finite number, or nil if it is missing or unreadable. It never turns
// an absent value into zero.
func (r sheetRow) number(key string) *float64 {
	c := r.cell(key)
	if v, ok := parseNumber(c); ok {
		return &v
	}
	if c.kind != cellEmpty && !(c.kind == cellText && isMissing(strings.TrimSpace(c.text))) {
		r.unreadable(key)
	}
	return nil
}

func (r sheetRow) integer(key string) *int {
	v := r.number(key)
	if v == nil {
		return nil
	}
	if *v != math.Trunc(*v) || math.Abs(*v) > 1e9 {
		r.unreadable(key)
		return nil
	}
	n := int(*v)
	return &n
}

// date returns an Excel serial date as YYYY-MM-DD.
func (r sheetRow) date(key string) *string {
	v := r.number(key)
	if v == nil {
		return nil
	}
	d := serialDate(*v, r.date1904)
	if d == nil {
		r.unreadable(key)
	}
	return d
}

// yesNo reads the published "Sí"/"No" values.
func (r sheetRow) yesNo(key string) *bool {
	s := r.text(key)
	if s == nil {
		return nil
	}
	var v bool
	switch foldText(*s) {
	case "si":
		v = true
	case "no":
	default:
		r.unreadable(key)
		return nil
	}
	return &v
}

// link returns an absolute https URL, or nil.
func (r sheetRow) link(key string) *string {
	s := r.text(key)
	if s == nil {
		return nil
	}
	u, err := url.Parse(*s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil
	}
	return s
}

// spanishNumber matches preformatted text such as "12.045.591" or "1.234,5". A single
// "1.5" is ambiguous and does not match, and neither does "0.123": no thousands group
// starts with zero.
var spanishNumber = regexp.MustCompile(`^-?([1-9][0-9]{0,2}(\.[0-9]{3})+|[0-9]+)(,[0-9]+)?$`)

func parseNumber(c cell) (float64, bool) {
	s := strings.TrimSpace(c.text)
	switch c.kind {
	case cellNumber:
	case cellText:
		if !spanishNumber.MatchString(s) {
			return 0, false
		}
		s = strings.Replace(strings.ReplaceAll(s, ".", ""), ",", ".", 1)
	default:
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, false
	}
	return v, true
}

// serialDate converts an Excel serial number. In the 1900 system, Excel counts a
// 29 February 1900 that never existed: serial 60 is not a date, and later serials are
// one day ahead. A time of day is dropped.
func serialDate(serial float64, date1904 bool) *string {
	days := int(math.Floor(min(max(serial, -1), 3e6)))
	epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	switch {
	case date1904:
		epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
		if days < 0 {
			return nil
		}
	case days < 1 || days == 60:
		return nil
	case days < 60:
		epoch = epoch.AddDate(0, 0, 1)
	}
	t := epoch.AddDate(0, 0, days)
	if t.Year() > 9999 {
		return nil
	}
	s := t.Format(time.DateOnly)
	return &s
}

// dataset is one opened workbook with its provenance.
type dataset struct {
	wb     *workbook
	shared []string
	source Source
	label  string
	last   time.Time // Last-Modified, or the download time
}

// load fetches a workbook, checks the parts it needs, and reads the shared strings.
func (c *Client) load(ctx context.Context, path, name, label string, specs ...sheetSpec) (*dataset, error) {
	sheets := make([]string, len(specs))
	for i, s := range specs {
		sheets[i] = s.sheet
	}
	p, cached, err := c.fetch(ctx, path, label, func(ctx context.Context, body []byte) error {
		wb, err := openWorkbook(body)
		if err != nil {
			return err
		}
		return wb.verifyParts(ctx, sheets)
	})
	if err != nil {
		return nil, err
	}
	d := &dataset{source: c.source(name, path, p, cached), label: label, last: p.fetchedAt}
	if t, err := http.ParseTime(p.lastModified); err == nil {
		d.last = t
	}
	if d.wb, err = openWorkbook(p.body); err == nil {
		d.shared, err = d.wb.sharedStrings(ctx)
	}
	if err != nil {
		return nil, readError(ctx, err, label)
	}
	return d, nil
}

// read streams one table of the workbook and maps failures to public errors.
func (d *dataset) read(ctx context.Context, spec sheetSpec, visit func(sheetRow) error) (*sheetInfo, error) {
	info, err := readSheet(ctx, d.wb, d.shared, spec, visit)
	if err != nil {
		return nil, readError(ctx, err, d.label)
	}
	return info, nil
}

// qualityWarnings reports structural problems found while reading.
func qualityWarnings(infos ...*sheetInfo) []Warning {
	out := []Warning{}
	unreadable := 0
	var missing []string
	for _, info := range infos {
		unreadable += len(info.unreadable)
		missing = append(missing, info.missing...)
	}
	if unreadable > 0 {
		out = append(out, Warning{"unreadable_cells", strconv.Itoa(unreadable) + " cells of the rows that were read do not contain the expected number, date, or yes/no value. They are null."})
	}
	if len(missing) > 0 {
		out = append(out, Warning{"missing_columns", "The workbook no longer has these columns, which are null: " + strings.Join(missing, ", ") + "."})
	}
	return out
}
