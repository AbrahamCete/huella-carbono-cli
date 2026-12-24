package registry

import (
	"cmp"
	"context"
	"slices"
)

// Stats summarizes one workbook, or all of them when dataset is DatasetAll.
func (c *Client) Stats(ctx context.Context, name string) (*StatsResult, error) {
	if err := validateEnum("dataset", name, Datasets); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	res := &StatsResult{Dataset: cmp.Or(name, DatasetFootprints), Warnings: []Warning{}}
	for _, part := range []struct {
		name string
		run  func(context.Context, *StatsResult) error
	}{
		{DatasetFootprints, c.footprintStats},
		{DatasetProjects, c.projectStats},
		{DatasetOffsets, c.offsetStats},
	} {
		if res.Dataset != DatasetAll && res.Dataset != part.name {
			continue
		}
		if err := part.run(ctx, res); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// labelCounter counts labels; a missing label is counted as "(none)".
type labelCounter map[string]int

func (l labelCounter) add(label *string, budget *textBudget) error {
	name := "(none)"
	if label != nil {
		name = *label
	}
	l[name]++
	if l[name] == 1 {
		return budget.keep(len(name))
	}
	return nil
}

func (l labelCounter) sorted() []LabelCount {
	out := make([]LabelCount, 0, len(l))
	for label, n := range l {
		out = append(out, LabelCount{label, n})
	}
	slices.SortFunc(out, func(a, b LabelCount) int {
		return cmp.Or(cmp.Compare(b.Footprints, a.Footprints), cmp.Compare(a.Label, b.Label))
	})
	return out
}

func (c *Client) footprintStats(ctx context.Context, res *StatsResult) error {
	d, err := c.loadFootprints(ctx)
	if err != nil {
		return err
	}
	s := &FootprintStats{ByYear: []YearCount{}}
	seals, sizes, regions, sectors := labelCounter{}, labelCounter{}, labelCounter{}, labelCounter{}
	nifs, byYear := map[string]struct{}{}, map[int]*YearCount{}
	years, budget := yearTracker{last: d.last}, textBudget{}
	info, err := d.read(ctx, footprintSheet, func(r sheetRow) error {
		s.Footprints++
		if nif := r.text("nif"); nif == nil {
			s.WithoutNIF++
		} else {
			nifs[normalizeNIF(*nif)] = struct{}{}
		}
		missing := 0
		if r.number("total") == nil {
			missing = 1
		}
		s.MissingTotals += missing
		if year := r.integer("year"); year != nil {
			years.see(year)
			y := byYear[*year]
			if y == nil {
				y = &YearCount{Year: *year}
				byYear[*year] = y
			}
			y.Footprints++
			y.MissingTotal += missing
		}
		return cmp.Or(
			seals.add(r.text("seal"), &budget),
			sizes.add(r.text("size"), &budget),
			regions.add(r.text("ccaa"), &budget),
			sectors.add(r.text("sector"), &budget),
		)
	})
	if err != nil {
		return err
	}
	s.DistinctNIFs = len(nifs)
	for _, y := range byYear {
		y.Partial = years.partial(y.Year)
		s.ByYear = append(s.ByYear, *y)
	}
	slices.SortFunc(s.ByYear, func(a, b YearCount) int { return cmp.Compare(a.Year, b.Year) })
	s.BySeal, s.BySize, s.ByCCAA, s.BySector = seals.sorted(), sizes.sorted(), regions.sorted(), sectors.sorted()
	res.Footprints = s
	res.Sources = append(res.Sources, d.source)
	res.Warnings = append(res.Warnings, qualityWarnings(info)...)
	if years.partial(years.newest) {
		res.Warnings = append(res.Warnings, years.warning())
	}
	if s.MissingTotals > 0 {
		res.Warnings = append(res.Warnings, warnMissingTotal)
	}
	res.Warnings = append(res.Warnings, warnVoluntary)
	return nil
}

func (c *Client) projectStats(ctx context.Context, res *StatsResult) error {
	groups := map[string]*ProjectGroup{}
	for _, s := range projectSheets {
		groups[s.status] = &ProjectGroup{Status: s.status}
	}
	d, infos, err := c.eachProject(ctx, "", func(p Project) error {
		g := groups[p.Status]
		g.Projects++
		if p.AreaHa != nil {
			g.AreaHa += *p.AreaHa
		}
		if p.AvailableTCO2 != nil {
			if g.AvailableTCO2 == nil {
				g.AvailableTCO2 = new(float64)
			}
			*g.AvailableTCO2 += *p.AvailableTCO2
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, s := range projectSheets {
		g := groups[s.status]
		g.AreaHa = roundCents(g.AreaHa)
		g.UpdatedOn, g.PublishedTotals = infos[s.status].updatedOn, infos[s.status].totals
		res.Projects = append(res.Projects, *g)
	}
	res.Sources = append(res.Sources, d.source)
	res.Warnings = append(res.Warnings, qualityWarnings(infoList(infos)...)...)
	return nil
}

func (c *Client) offsetStats(ctx context.Context, res *StatsResult) error {
	groups := map[string]*MovementGroup{}
	for _, s := range movementSheets {
		groups[s.kind] = &MovementGroup{TypeTotal: TypeTotal{Type: s.kind}}
	}
	d, infos, err := c.eachMovement(ctx, "", func(m Movement) error { groups[m.Type].add(m); return nil })
	if err != nil {
		return err
	}
	for _, s := range movementSheets {
		g := groups[s.kind]
		g.UpdatedOn, g.PublishedTotals = infos[s.kind].updatedOn, infos[s.kind].totals
		res.Offsets = append(res.Offsets, *g)
	}
	res.Sources = append(res.Sources, d.source)
	res.Warnings = append(append(res.Warnings, qualityWarnings(infoList(infos)...)...), warnNotAdditive)
	return nil
}
