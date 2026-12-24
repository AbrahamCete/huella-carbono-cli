package registry

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLive downloads each workbook once. The shared pacer keeps 10 seconds between the
// requests, as robots.txt asks, so the test takes at least 20 seconds.
func TestLive(t *testing.T) {
	if os.Getenv("HUELLA_LIVE") != "1" {
		t.Skip("set HUELLA_LIVE=1 to query MITECO")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var now time.Time // zero means the real clock
	c := NewClient(WithNowFunc(func() time.Time {
		if now.IsZero() {
			return time.Now()
		}
		return now
	}))
	start := time.Now()

	stats, err := c.Stats(ctx, DatasetAll)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 2*crawlDelay {
		t.Errorf("three downloads took only %v", elapsed)
	}
	f := stats.Footprints
	t.Logf("footprints=%d nifs=%d missing_total=%d years=%+v", f.Footprints, f.DistinctNIFs, f.MissingTotals, f.ByYear)
	if f.Footprints < 22_000 || f.MissingTotals < 1_000 || f.MissingTotals > f.Footprints/2 || len(f.ByCCAA) != 19 {
		t.Errorf("footprints = %+v", f)
	}
	if got := codes(stats.Warnings); got["unreadable_cells"] || got["missing_columns"] {
		t.Errorf("the layout changed: %+v", stats.Warnings)
	}
	for _, s := range stats.Sources {
		t.Logf("%s last modified %s", s.URL, text(s.LastModified))
		if s.LastModified == nil || s.Transport != "" {
			t.Errorf("source = %+v", s)
		}
	}

	// The figures that MITECO states above each table must equal the parsed rows.
	stated := func(totals []PublishedTotal, prefix string) float64 {
		for _, p := range totals {
			if strings.HasPrefix(p.Label, prefix) {
				return p.Value
			}
		}
		t.Errorf("no published total %q in %+v", prefix, totals)
		return -1
	}
	registered := stats.Projects[0]
	t.Logf("projects=%+v", stats.Projects)
	if float64(registered.Projects) != stated(registered.PublishedTotals, "Nº PROYECTOS") || *registered.AvailableTCO2 != stated(registered.PublishedTotals, "TOTAL ABS. DISPONIBLES") {
		t.Error("registered projects do not match the published totals")
	}
	for i, prefix := range []string{"Nº COMPENSACIONES", "Nº CANCELACIONES", "Nº TRASPASOS"} {
		g := stats.Offsets[i]
		t.Logf("%s: %d movements, %v t", g.Type, g.Movements, g.TCO2)
		if float64(g.Movements) != stated(g.PublishedTotals, prefix) || g.TCO2 != stated(g.PublishedTotals, "TOTAL ABSORCIONES") {
			t.Errorf("%s does not match the published totals", g.Type)
		}
	}

	company, err := c.Company(ctx, "A78304516")
	if err != nil || len(company.Footprints) < 5 || !company.Source.Cached {
		t.Errorf("company = %+v, %v", company, err)
	}
	project, err := c.Project(ctx, "2015-b005")
	if err != nil || text(project.Project.CCAA) != "Rioja, La" {
		t.Errorf("project = %+v, %v", project, err)
	}
	for _, slug := range Sizes {
		if res, err := c.Footprints(ctx, FootprintsQuery{Size: slug, Limit: 1}); err != nil || res.TotalMatched == 0 {
			t.Errorf("size %s matches nothing: %v", slug, err)
		}
	}
	// Every published place name must be known, or its filter would miss rows.
	for _, l := range f.ByCCAA {
		if ccaas.key(l.Label) == "" {
			t.Errorf("unknown autonomous community %q", l.Label)
		}
	}
	for offset := 0; ; offset += MaxLimit {
		res, err := c.Projects(ctx, ProjectsQuery{Limit: MaxLimit, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Rows {
			if p.Province == nil || provinces.key(*p.Province) == "" {
				t.Errorf("%s: unknown province %q", p.Code, text(p.Province))
			}
		}
		if res.NextOffset == nil {
			break
		}
	}

	// An expired copy is revalidated with HTTP 304 instead of being downloaded again.
	now = time.Now().Add(cacheTTL + time.Minute)
	res, err := c.Offsets(ctx, OffsetsQuery{Limit: 1})
	if err != nil || res.Source.Cached || res.Source.ValidatedAt == res.Source.RetrievedAt {
		t.Errorf("revalidation = %+v, %v", res, err)
	}
}
