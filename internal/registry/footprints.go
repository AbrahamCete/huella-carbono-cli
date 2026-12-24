package registry

import (
	"cmp"
	"container/heap"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// footprintSheet is the clean export of the workbook. The visible LISTADO sheet has a
// preamble, and the hidden DATOS sheet is full of formula errors: neither is ever read.
var footprintSheet = sheetSpec{sheet: "VOLCADO_LISTA", columns: []column{
	{key: "code", header: "codigo"},
	{key: "organization", header: "nombreorganizacion"},
	{key: "nif", header: "nif"},
	{key: "sector", header: "sector"},
	{key: "year", header: "ano"},
	{key: "ccaa", header: "ccaa"},
	{key: "size", header: "tamano"},
	{key: "seal", header: "sello"},
	{key: "scope", header: "alcance", optional: true},
	{key: "verified", header: "verifica", optional: true},
	{key: "total", header: "huellatotal", unit: "tco2"},
	{key: "scope12", header: "huellaalcance1+2", unit: "tco2"},
	{key: "scope3", header: "huellaalcance3", unit: "tco2"},
	{key: "scope1", header: "alcance1", optional: true},
	{key: "scope2", header: "alcance2", optional: true},
	{key: "intensity", header: "huellarelativatotal", optional: true},
	{key: "intensity12", header: "huellarelativa1+2", optional: true},
	{key: "activity", header: "indiceactividad", optional: true},
	{key: "reduction", header: "reduccion", optional: true},
	{key: "compensated", header: "%compensacion", optional: true},
	{key: "registered", header: "fechainscripcion", optional: true},
	{key: "verifier", header: "nombreverificadora", optional: true},
	{key: "compensation", header: "textocompensacion", optional: true},
	{key: "boundaries", header: "textolimites", optional: true},
}}

func newFootprint(r sheetRow) Footprint {
	return Footprint{
		Code:                *r.text("code"),
		Organization:        r.text("organization"),
		NIF:                 r.text("nif"),
		Sector:              r.text("sector"),
		Year:                r.integer("year"),
		CCAA:                r.text("ccaa"),
		Size:                r.text("size"),
		Seal:                r.text("seal"),
		Scope:               r.text("scope"),
		Verified:            r.yesNo("verified"),
		Verifier:            r.text("verifier"),
		TotalTCO2e:          r.number("total"),
		Scope1TCO2e:         r.number("scope1"),
		Scope2TCO2e:         r.number("scope2"),
		Scope12TCO2e:        r.number("scope12"),
		Scope3TCO2e:         r.number("scope3"),
		IntensityTotal:      r.number("intensity"),
		IntensityScope12:    r.number("intensity12"),
		ActivityUnit:        r.text("activity"),
		Reduction:           r.text("reduction"),
		CompensatedFraction: r.number("compensated"),
		Compensation:        r.text("compensation"),
		Boundaries:          r.text("boundaries"),
		RegisteredOn:        r.date("registered"),
	}
}

func (c *Client) loadFootprints(ctx context.Context) (*dataset, error) {
	return c.load(ctx, FootprintsPath, "Registro de huella de carbono: listado de huellas (listadohuelladecarbono.xlsx)", "the carbon footprint workbook", footprintSheet)
}

// recentYears is how long after a footprint year its registrations keep arriving in large
// numbers. In the file of December 2026, two thirds of the footprints for 2024 had been
// registered during 2026.
const recentYears = 2

// yearTracker finds the newest footprint year and decides which years are still partial.
type yearTracker struct {
	newest int
	last   time.Time
}

func (t *yearTracker) see(year *int) {
	if year != nil {
		t.newest = max(t.newest, *year)
	}
}

// partial reports whether many organizations are still registering footprints for year.
func (t *yearTracker) partial(year int) bool {
	return year >= t.last.UTC().Year()-recentYears
}

// justOpened reports whether year is the newest one of a recent file. Organizations
// calculate a year after it ends, so it has too few footprints for a default ranking.
func (t *yearTracker) justOpened(year int) bool {
	return year == t.newest && year >= t.last.UTC().Year()-1
}

func (t *yearTracker) mark(f *Footprint) {
	f.YearPartial = f.Year != nil && t.partial(*f.Year)
}

func (t *yearTracker) warning() Warning {
	return Warning{"partial_year", fmt.Sprintf("Footprints for %d and later are still being registered: organizations register a year during the following years, so its counts and rankings keep growing. A lower count or a missing company does not mean a fall in emissions or participation.", t.last.UTC().Year()-recentYears)}
}

var (
	warnMissingTotal = Warning{"missing_totals", "Some footprints have no published emissions. Their values are null, which does not mean zero emissions."}
	warnVoluntary    = Warning{"partial_coverage", "The registry covers only the organizations and years that were registered. It is not an emissions inventory, and scope 3 values of different organizations overlap."}
	warnNoRows       = Warning{"no_matching_rows", "No row matches the filters."}
)

// footprintFilter compiles the filters shared by the footprint queries.
func footprintFilter(q FootprintsQuery) func(sheetRow) bool {
	name, ccaa, nif := textMatcher(q.Query), placeMatcher(ccaas, q.CCAA), normalizeNIF(q.NIF)
	return func(r sheetRow) bool {
		if nif != "" {
			if v := r.text("nif"); v == nil || normalizeNIF(*v) != nif {
				return false
			}
		}
		if q.Year != 0 {
			if y := r.integer("year"); y == nil || *y != q.Year {
				return false
			}
		}
		if q.Verified != "" {
			if v := r.yesNo("verified"); v == nil || *v != (q.Verified == "yes") {
				return false
			}
		}
		return ccaa(r.text("ccaa")) && matchSector(q.Sector, r.text("sector")) &&
			matchSeal(q.Seal, r.text("seal")) && matchSize(q.Size, r.text("size")) &&
			(q.Query == "" || name(r.text("organization")))
	}
}

// matchSector accepts a CNAE section letter or words of the published label, which looks
// like "C. Industria manufacturera".
func matchSector(query string, label *string) bool {
	if query == "" {
		return true
	}
	if label == nil {
		return false
	}
	if len(query) == 1 {
		return strings.HasPrefix(*label, strings.ToUpper(query)+".")
	}
	return textMatcher(query)(label)
}

// matchSeal compares the published seal, such as "CALCULO, REDUZCO Y COMPENSO".
func matchSeal(query string, label *string) bool {
	if query == "" {
		return true
	}
	if label == nil {
		return false
	}
	folded := foldText(*label)
	switch query {
	case SealAnyReduced:
		return strings.Contains(folded, "reduzco")
	case SealAnyOffset:
		return strings.Contains(folded, "compenso")
	}
	return folded == strings.NewReplacer("calculo-reduzco-compenso", "calculo reduzco y compenso", "-", " y ").Replace(query)
}

func matchSize(query string, label *string) bool {
	return query == "" || (label != nil && foldText(*label) == strings.ReplaceAll(query, "-", " "))
}

// Footprints returns one page of the footprints that match every filter.
func (c *Client) Footprints(ctx context.Context, q FootprintsQuery) (*FootprintsResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	d, err := c.loadFootprints(ctx)
	if err != nil {
		return nil, err
	}
	match := footprintFilter(q)
	years := yearTracker{last: d.last}
	matched, rows, budget := 0, []Footprint{}, textBudget{}
	info, err := d.read(ctx, footprintSheet, func(r sheetRow) error {
		years.see(r.integer("year"))
		if !match(r) {
			return nil
		}
		if matched++; matched > q.Offset && len(rows) < q.Limit {
			rows = append(rows, newFootprint(r))
			return budget.keep(textBytes(rows[len(rows)-1]))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &FootprintsResult{
		Page:     newPage(matched, q.Offset, q.Limit, len(rows)),
		Rows:     rows,
		Warnings: footprintWarnings(rows, &years, q.Year, matched, info),
		Source:   d.source,
	}, nil
}

// footprintWarnings marks partial years in rows and lists the caveats that apply. asked is
// the year of the filter, or 0: a search without matches in a recent year needs the caveat.
func footprintWarnings(rows []Footprint, years *yearTracker, asked, matched int, info *sheetInfo) []Warning {
	out := qualityWarnings(info)
	partial, missing := years.partial(asked), false
	for i := range rows {
		years.mark(&rows[i])
		partial = partial || rows[i].YearPartial
		missing = missing || rows[i].TotalTCO2e == nil
	}
	if matched == 0 {
		out = append(out, warnNoRows)
	}
	if partial {
		out = append(out, years.warning())
	}
	if missing {
		out = append(out, warnMissingTotal)
	}
	return append(out, warnVoluntary)
}

// Company returns every registered footprint of one NIF, sorted by year.
func (c *Client) Company(ctx context.Context, nif string) (*CompanyResult, error) {
	if err := ValidateNIF(nif); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	d, err := c.loadFootprints(ctx)
	if err != nil {
		return nil, err
	}
	res := &CompanyResult{NIF: normalizeNIF(nif), Names: []string{}, Years: []int{}, Source: d.source}
	match := footprintFilter(FootprintsQuery{NIF: nif})
	years, budget := yearTracker{last: d.last}, textBudget{}
	info, err := d.read(ctx, footprintSheet, func(r sheetRow) error {
		years.see(r.integer("year"))
		if match(r) && len(res.Footprints) < MaxLimit {
			f := newFootprint(r)
			res.Footprints = append(res.Footprints, f)
			return budget.keep(textBytes(f))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(res.Footprints) == 0 {
		return nil, &NotFoundError{Message: "the registry has no footprint for NIF " + res.NIF}
	}
	slices.SortStableFunc(res.Footprints, func(a, b Footprint) int {
		return cmp.Or(cmp.Compare(intOr(a.Year), intOr(b.Year)), cmp.Compare(a.Code, b.Code))
	})
	for _, f := range res.Footprints {
		if f.Year != nil && !slices.Contains(res.Years, *f.Year) {
			res.Years = append(res.Years, *f.Year)
		}
		if f.Organization != nil && !slices.Contains(res.Names, *f.Organization) {
			res.Names = append(res.Names, *f.Organization)
		}
	}
	res.Warnings = footprintWarnings(res.Footprints, &years, 0, len(res.Footprints), info)
	return res, nil
}

func intOr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// rankHeap keeps the largest values: its root is the smallest one kept.
type rankHeap []RankedFootprint

// rankBefore orders by value, and by code to make ties deterministic.
func rankBefore(a, b RankedFootprint) int {
	return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(a.Code, b.Code))
}

func (h rankHeap) Len() int           { return len(h) }
func (h rankHeap) Less(i, j int) bool { return rankBefore(h[i], h[j]) > 0 }
func (h rankHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *rankHeap) Push(x any)        { *h = append(*h, x.(RankedFootprint)) }
func (h *rankHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	return last
}

type yearRanking struct {
	matched, missing int
	top              rankHeap
}

// Ranking returns the largest footprints of one year. Rows without the ranked value are
// counted but never ranked.
func (c *Client) Ranking(ctx context.Context, q RankingQuery) (*RankingResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	d, err := c.loadFootprints(ctx)
	if err != nil {
		return nil, err
	}
	by := cmp.Or(q.By, "total")
	match := footprintFilter(FootprintsQuery{Year: q.Year, CCAA: q.CCAA, Sector: q.Sector, Size: q.Size})
	years := yearTracker{last: d.last}
	rankings := map[int]*yearRanking{}
	info, err := d.read(ctx, footprintSheet, func(r sheetRow) error {
		year := r.integer("year")
		years.see(year)
		if year == nil || !match(r) {
			return nil
		}
		ranking := rankings[*year]
		if ranking == nil {
			ranking = &yearRanking{}
			rankings[*year] = ranking
		}
		ranking.matched++
		value := r.number(by)
		if value == nil {
			ranking.missing++
			return nil
		}
		entry := RankedFootprint{Value: *value, Footprint: Footprint{Code: *r.text("code")}}
		if len(ranking.top) == q.Limit {
			if rankBefore(entry, ranking.top[0]) > 0 {
				return nil
			}
			heap.Pop(&ranking.top)
		}
		entry.Footprint = newFootprint(r)
		heap.Push(&ranking.top, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	year := q.Year
	if year == 0 {
		for y := range rankings {
			if !years.justOpened(y) {
				year = max(year, y)
			}
		}
		if year == 0 {
			year = years.newest
		}
	}
	ranking := rankings[year]
	if ranking == nil {
		ranking = &yearRanking{}
	}
	res := &RankingResult{Year: year, By: by, Matched: ranking.matched, ExcludedMissing: ranking.missing, Rows: ranking.top, Source: d.source}
	if res.Rows == nil {
		res.Rows = []RankedFootprint{}
	}
	slices.SortFunc(res.Rows, rankBefore)
	res.Warnings = qualityWarnings(info)
	// The heaps only refer to text of the workbook, so the budget applies to the year
	// that is returned.
	var budget textBudget
	for i := range res.Rows {
		if err := budget.keep(textBytes(res.Rows[i].Footprint)); err != nil {
			return nil, readError(ctx, err, d.label)
		}
		res.Rows[i].Rank = i + 1
		years.mark(&res.Rows[i].Footprint)
	}
	if len(res.Rows) == 0 {
		res.Warnings = append(res.Warnings, warnNoRows)
	}
	if years.partial(year) {
		res.Warnings = append(res.Warnings, years.warning())
	}
	if ranking.missing > 0 {
		res.Warnings = append(res.Warnings, warnMissingTotal)
	}
	res.Warnings = append(res.Warnings, warnVoluntary)
	return res, nil
}
