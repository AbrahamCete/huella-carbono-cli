package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registrytest"
)

func footprintCodes(rows []Footprint) string {
	var out []string
	for _, f := range rows {
		out = append(out, f.Code)
	}
	return strings.Join(out, " ")
}

func TestFootprintFilters(t *testing.T) {
	c, srv := newTestClient(t)
	for _, tt := range []struct {
		name string
		q    FootprintsQuery
		want string
	}{
		{"words in any order", FootprintsQuery{Query: "ejemplo melia"}, "2014-a005 2015-a010 2025-a300"},
		{"n with tilde", FootprintsQuery{Query: "ANEJOS"}, "2024-a201"},
		{"decomposed accent", FootprintsQuery{Query: "melia\u0301"}, "2014-a005 2015-a010 2025-a300"},
		{"NIF with typing errors", FootprintsQuery{NIF: "a-11111111"}, "2014-a005 2015-a010 2025-a300"},
		{"year", FootprintsQuery{Year: 2024}, "2024-a200 2024-a201 2024-a202"},
		{"published CCAA", FootprintsQuery{CCAA: "Balears, Illes"}, "2014-a005 2015-a010 2025-a300"},
		{"natural CCAA", FootprintsQuery{CCAA: "illes balears"}, "2014-a005 2015-a010 2025-a300"},
		{"Spanish CCAA", FootprintsQuery{CCAA: "Islas Baleares"}, "2014-a005 2015-a010 2025-a300"},
		{"La Rioja", FootprintsQuery{CCAA: "La Rioja"}, "2023-a100"},
		{"short Madrid", FootprintsQuery{CCAA: "madrid"}, "2024-a200 2024-a201"},
		{"long Madrid", FootprintsQuery{CCAA: "Comunidad de Madrid"}, "2024-a200 2024-a201"},
		{"dash in CCAA", FootprintsQuery{CCAA: "Castilla-La Mancha"}, "2024-a202"},
		{"sector letter", FootprintsQuery{Sector: "c"}, "2023-a100 2024-a200"},
		{"sector words", FootprintsQuery{Sector: "hosteleria"}, "2014-a005 2015-a010 2025-a300"},
		{"exact seal", FootprintsQuery{Seal: "calculo-reduzco"}, "2015-a010"},
		{"triple seal", FootprintsQuery{Seal: "calculo-reduzco-compenso"}, "2024-a201"},
		{"any reduction", FootprintsQuery{Seal: "reduzco"}, "2015-a010 2024-a201"},
		{"any offset", FootprintsQuery{Seal: "compenso"}, "2023-a100 2024-a201"},
		{"size", FootprintsQuery{Size: "gran-empresa"}, "2014-a005 2015-a010 2025-a300"},
		{"verified", FootprintsQuery{Verified: "yes", Year: 2024}, "2024-a201"},
		{"not verified", FootprintsQuery{Verified: "no", Year: 2024}, "2024-a200 2024-a202"},
		{"nothing", FootprintsQuery{Year: 1999}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.q.Limit = 10
			res, err := c.Footprints(context.Background(), tt.q)
			if err != nil {
				t.Fatal(err)
			}
			if got := footprintCodes(res.Rows); got != tt.want || res.TotalMatched != len(res.Rows) {
				t.Errorf("rows = %q, want %q", got, tt.want)
			}
			if codes(res.Warnings)["no_matching_rows"] != (tt.want == "") {
				t.Errorf("warnings = %+v", res.Warnings)
			}
		})
	}
	if srv.Hits.Load() != 1 {
		t.Errorf("hits = %d, want one download", srv.Hits.Load())
	}
}

func TestFootprintValues(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	byCode := map[string]Footprint{}
	for _, f := range res.Rows {
		byCode[f.Code] = f
	}
	full, noTotal, zero, sparse := byCode["2014-a005"], byCode["2024-a200"], byCode["2024-a202"], byCode["2025-a300"]
	if *full.TotalTCO2e != 252216 || *full.Scope3TCO2e != 38093 || *full.IntensityTotal != 0.2393 || text(full.RegisteredOn) != "2014-07-30" || !*full.Verified || text(full.CCAA) != "Balears, Illes" {
		t.Errorf("full row = %+v", full)
	}
	if noTotal.TotalTCO2e != nil || noTotal.Scope1TCO2e != nil || noTotal.Scope3TCO2e != nil || noTotal.NIF != nil {
		t.Errorf("missing values must be nil: %+v", noTotal)
	}
	if zero.TotalTCO2e == nil || *zero.TotalTCO2e != 0 {
		t.Error("a published zero must stay zero")
	}
	if f := byCode["2015-a010"]; f.Verifier != nil || f.Boundaries != nil || text(f.NIF) != "A-11111111" {
		t.Errorf("U+2002, formula zero, and tab: %+v", f)
	}
	if !sparse.YearPartial || !byCode["2024-a201"].YearPartial || byCode["2023-a100"].YearPartial || text(sparse.Sector) != "I. Hostelería" || sparse.Boundaries != nil {
		t.Errorf("sparse row = %+v", sparse)
	}
	got := codes(res.Warnings)
	if !got["partial_year"] || !got["missing_totals"] || got["unreadable_cells"] || got["missing_columns"] {
		t.Errorf("warnings = %+v", res.Warnings)
	}
	raw, _ := json.Marshal(noTotal)
	if !strings.Contains(string(raw), `"total_tco2e":null`) {
		t.Errorf("JSON = %s", raw)
	}
	if res.Source.Provider != AttributionText || res.Source.LegalNotice != LegalNoticeURL || text(res.Source.LastModified) != "2026-12-04T09:26:22Z" {
		t.Errorf("source = %+v", res.Source)
	}
}

func TestPagingCoversEveryRowOnce(t *testing.T) {
	c, _ := newTestClient(t)
	var got []string
	for offset := 0; ; {
		res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 3, Offset: offset})
		if err != nil || res.TotalMatched != 7 {
			t.Fatalf("page = %+v, %v", res, err)
		}
		got = append(got, footprintCodes(res.Rows))
		if res.NextOffset == nil {
			break
		}
		offset = *res.NextOffset
	}
	if strings.Join(got, " ") != "2014-a005 2015-a010 2023-a100 2024-a200 2024-a201 2024-a202 2025-a300" {
		t.Errorf("pages = %q", got)
	}
	if res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 3, Offset: 100}); err != nil || res.NextOffset != nil || res.Returned != 0 {
		t.Errorf("past the end: %+v, %v", res, err)
	}
}

func TestUnreadableCellsAreReportedOnce(t *testing.T) {
	c, srv := newTestClient(t)
	row := registrytest.FootprintRows()[0]
	row[4], row[9], row[10] = "dos mil", "quizá", registrytest.RawCell{Type: "e", XML: "<v>#NUM!</v>"}
	srv.SetBody(registrytest.FootprintsPath, registrytest.Footprints(row))
	res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if f := res.Rows[0]; f.Year != nil || f.Verified != nil || f.TotalTCO2e != nil {
		t.Errorf("row = %+v", f)
	}
	if w := res.Warnings[0]; w.Code != "unreadable_cells" || !strings.HasPrefix(w.Message, "3 cells") {
		t.Errorf("warnings = %+v", res.Warnings)
	}
}

func TestCompany(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Company(context.Background(), "a11111111")
	if err != nil {
		t.Fatal(err)
	}
	if res.NIF != "A11111111" || fmt.Sprint(res.Years) != "[2013 2014 2025]" || len(res.Names) != 2 || footprintCodes(res.Footprints) != "2014-a005 2015-a010 2025-a300" || !codes(res.Warnings)["partial_year"] {
		t.Errorf("company = %+v", res)
	}
	var missing *NotFoundError
	if _, err := c.Company(context.Background(), "Z99999999"); !errors.As(err, &missing) {
		t.Errorf("err = %v", err)
	}
}

func TestRanking(t *testing.T) {
	c, _ := newTestClient(t)
	for _, tt := range []struct {
		name             string
		q                RankingQuery
		year             int
		want             string
		matched, missing int
	}{
		{"default year skips the newest one", RankingQuery{Limit: 10}, 2024, "2024-a201 2024-a202", 3, 1},
		{"limit keeps the largest", RankingQuery{Limit: 1}, 2024, "2024-a201", 3, 1},
		{"partial year on request", RankingQuery{Year: 2025, Limit: 5}, 2025, "2025-a300", 1, 0},
		{"missing scope 3 is not ranked", RankingQuery{Year: 2014, By: "scope3", Limit: 5}, 2014, "", 1, 1},
		{"filter", RankingQuery{CCAA: "Castilla La Mancha", Limit: 5}, 2024, "2024-a202", 1, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := c.Ranking(context.Background(), tt.q)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for i, r := range res.Rows {
				got = append(got, r.Code)
				if r.Rank != i+1 {
					t.Errorf("rank = %d at %d", r.Rank, i)
				}
			}
			if strings.Join(got, " ") != tt.want || res.Year != tt.year || res.Matched != tt.matched || res.ExcludedMissing != tt.missing {
				t.Errorf("ranking = %+v", res)
			}
			if codes(res.Warnings)["partial_year"] != (tt.year >= 2024) {
				t.Errorf("warnings = %+v", res.Warnings)
			}
		})
	}
}

func TestRankingOrderAndTies(t *testing.T) {
	c, srv := newTestClient(t)
	var rows [][]any
	for i, total := range []int{5, 9, 1, 9, 7, 3, 9, 8} {
		row := registrytest.FootprintRows()[4]
		row[0], row[10] = fmt.Sprintf("2024-a%d", 900-i), total
		rows = append(rows, row)
	}
	srv.SetBody(registrytest.FootprintsPath, registrytest.Footprints(rows...))
	res, err := c.Ranking(context.Background(), RankingQuery{Year: 2024, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res.Rows {
		got = append(got, fmt.Sprintf("%s=%v", r.Code, r.Value))
	}
	if strings.Join(got, " ") != "2024-a894=9 2024-a897=9 2024-a899=9 2024-a893=8 2024-a896=7" {
		t.Errorf("ranking = %v", got)
	}
}

func TestProjects(t *testing.T) {
	c, _ := newTestClient(t)
	for _, tt := range []struct {
		name string
		q    ProjectsQuery
		want string
	}{
		{"all", ProjectsQuery{}, "2015-b005 2024-b110 2015-b001 2014-b001"},
		{"status", ProjectsQuery{Status: StatusWithdrawn}, "2014-b001"},
		{"province", ProjectsQuery{Province: "A Coruña"}, "2024-b110"},
		{"Spanish province", ProjectsQuery{Province: "La Coruña"}, "2024-b110"},
		{"bilingual province", ProjectsQuery{Province: "alicante"}, "2015-b001"},
		{"La Rioja", ProjectsQuery{Province: "Rioja, La"}, "2015-b005"},
		{"CCAA", ProjectsQuery{CCAA: "Comunidad Valenciana"}, "2015-b001"},
		{"available", ProjectsQuery{Available: true}, "2015-b005 2015-b001"},
		{"transferable", ProjectsQuery{Transferable: true}, "2015-b001"},
		{"promoter", ProjectsQuery{Query: "calzados"}, "2015-b005"},
		{"code", ProjectsQuery{Query: "2024-B110"}, "2024-b110"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.q.Limit = 10
			res, err := c.Projects(context.Background(), tt.q)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range res.Rows {
				got = append(got, p.Code)
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("projects = %v", got)
			}
		})
	}
}

func TestProjectLayoutsDiffer(t *testing.T) {
	c, _ := newTestClient(t)
	get := func(code string) Project {
		res, err := c.Project(context.Background(), code)
		if err != nil {
			t.Fatal(err)
		}
		return res.Project
	}
	if p := get("2015-B005"); p.Status != StatusRegistered || *p.RetiredTCO2 != 34 || *p.AvailableTCO2 != 1 || *p.Transferable || text(p.InitialUnitCodes) != "2015-b005/00001-00035" || p.ReportURL == nil {
		t.Errorf("registered = %+v", p)
	}
	if p := get("2015-b001"); p.Status != StatusUnderReview || *p.RetiredTCO2 != 1211 || *p.AvailableTCO2 != 1080 || !*p.Transferable || text(p.StatusReason) != "Pendiente de documentación" || p.ReportURL != nil {
		t.Errorf("under review = %+v", p)
	}
	if p := get("2014-b001"); p.Status != StatusWithdrawn || p.AvailableTCO2 != nil || text(p.WithdrawnOn) != "2025-10-06" || *p.PermanenceYears != 40 {
		t.Errorf("withdrawn = %+v", p)
	}
	if p := get("2024-b110"); p.Transferable != nil || p.ReportURL != nil || *p.AvailableTCO2 != 0 {
		t.Errorf("blank yes/no and unsafe link = %+v", p)
	}
	var missing *NotFoundError
	if _, err := c.Project(context.Background(), "2099-b1"); !errors.As(err, &missing) {
		t.Errorf("err = %v", err)
	}
}

func TestContactDetailsNeverLeave(t *testing.T) {
	for _, s := range projectSheets {
		for _, col := range s.spec.columns {
			if strings.Contains(col.header, "contacto") {
				t.Errorf("%s maps the contact column", s.spec.sheet)
			}
		}
	}
	c, _ := newTestClient(t)
	list, err := c.Projects(context.Background(), ProjectsQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	one, err := c.Project(context.Background(), "2015-b005")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]any{list, one})
	for _, secret := range []string{"Persona Ficticia", "600000000", "persona@example.org"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("output contains %q", secret)
		}
	}
	if res, err := c.Projects(context.Background(), ProjectsQuery{Query: "Ficticia", Limit: 1}); err != nil || res.TotalMatched != 0 {
		t.Errorf("contact details are searchable: %+v, %v", res, err)
	}
	if !codes(list.Warnings)["contact_details_omitted"] {
		t.Error("the omission is not disclosed")
	}
}

func TestOffsets(t *testing.T) {
	c, _ := newTestClient(t)
	for _, tt := range []struct {
		name string
		q    OffsetsQuery
		want string // type:tonnes
	}{
		{"all", OffsetsQuery{}, "compensation:75 compensation:7 cancellation:44 transfer:256 annulment:151"},
		{"type", OffsetsQuery{Type: TypeTransfer}, "transfer:256"},
		{"recipient", OffsetsQuery{Query: "industrias"}, "transfer:256"},
		{"NIF", OffsetsQuery{NIF: "B55555555"}, "compensation:75"},
		{"project includes derived codes", OffsetsQuery{Project: "2015-B005"}, "compensation:7 annulment:151"},
		{"movement year", OffsetsQuery{Year: 2015}, "compensation:7"},
		{"footprint year", OffsetsQuery{FootprintYear: 2024}, "compensation:75"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.q.Limit = 10
			res, err := c.Offsets(context.Background(), tt.q)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			sum, total := 0.0, 0.0
			for _, m := range res.Rows {
				got = append(got, fmt.Sprintf("%s:%v", m.Type, *m.TCO2))
				sum += *m.TCO2
			}
			for _, x := range res.Totals {
				total += x.TCO2
			}
			if strings.Join(got, " ") != tt.want || sum != total {
				t.Errorf("movements = %v, totals = %+v", got, res.Totals)
			}
			if want := tt.q.NIF != "" || tt.q.FootprintYear != 0; codes(res.Warnings)["only_compensations_have_field"] != want {
				t.Errorf("warnings = %+v", res.Warnings)
			}
		})
	}
	res, err := c.Offsets(context.Background(), OffsetsQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if m := res.Rows[0]; *m.CompensatedFraction != 0.0299 || *m.FootprintYear != 2024 || text(m.Date) != "2026-11-05" || text(m.ProjectName) != "MONTE GALLEGO" {
		t.Errorf("compensation = %+v", m)
	}
	if m := res.Rows[3]; m.Organization != nil || text(m.Recipient) != "INDUSTRIAS EJEMPLO SAU" {
		t.Errorf("transfer without a transferor = %+v", m)
	}
	if m := res.Rows[4]; *m.GuaranteePoolBacked || text(m.AffectedMovement) != "TRASPASO" || m.NIF != nil {
		t.Errorf("annulment = %+v", m)
	}
}

func TestStats(t *testing.T) {
	c, srv := newTestClient(t)
	res, err := c.Stats(context.Background(), DatasetAll)
	if err != nil {
		t.Fatal(err)
	}
	f := res.Footprints
	if f.Footprints != 7 || f.DistinctNIFs != 4 || f.WithoutNIF != 1 || f.MissingTotals != 1 || len(f.ByYear) != 5 || !f.ByYear[4].Partial || !f.ByYear[3].Partial || f.ByYear[2].Partial || f.ByYear[3].MissingTotal != 1 {
		t.Errorf("footprints = %+v", f)
	}
	if f.ByCCAA[0] != (LabelCount{"Balears, Illes", 3}) {
		t.Errorf("by CCAA = %+v", f.ByCCAA)
	}
	p := res.Projects[0]
	if p.Projects != 2 || p.AreaHa != 12.5 || *p.AvailableTCO2 != 1 || text(p.UpdatedOn) != "2026-12-18" {
		t.Errorf("projects = %+v", p)
	}
	if !slices.Contains(p.PublishedTotals, PublishedTotal{"TOTAL ABS. PREVISTAS (t CO2)", 12045591}) || !slices.Contains(p.PublishedTotals, PublishedTotal{"Nº PROMOTORES", 2}) {
		t.Errorf("horizontal totals = %+v", p.PublishedTotals)
	}
	if res.Projects[2].AvailableTCO2 != nil {
		t.Error("withdrawn projects publish no available units")
	}
	o := res.Offsets
	if o[0].Movements != 2 || o[0].TCO2 != 82 || !slices.Contains(o[0].PublishedTotals, PublishedTotal{"TOTAL ABSORCIONES COMPENSADAS (tCO2)", 82}) {
		t.Errorf("compensations = %+v", o[0])
	}
	if o[3].Movements != 1 || !slices.Contains(o[3].PublishedTotals, PublishedTotal{"TOTAL BOLSA DE GARANTÍA EMPLEADA", 1403}) || text(o[3].UpdatedOn) != "2026-11-05" {
		t.Errorf("annulments = %+v", o[3])
	}
	if len(res.Sources) != 3 || srv.Hits.Load() != 3 {
		t.Errorf("sources = %d, hits = %d", len(res.Sources), srv.Hits.Load())
	}
	if one, err := c.Stats(context.Background(), ""); err != nil || one.Dataset != DatasetFootprints || one.Projects != nil || len(one.Sources) != 1 {
		t.Errorf("default = %+v, %v", one, err)
	}
}

func TestPlacesKnowEveryPublishedForm(t *testing.T) {
	for in, want := range map[string]string{
		"Madrid, Comunidad de": "comunidad de madrid", "Murcia, Región de": "region de murcia",
		"Navarra, Comunidad Foral de": "comunidad foral de navarra", "Asturias, Principado de": "asturias",
		"Euskadi": "pais vasco", "Catalunya": "cataluna", "Atlantis": "",
	} {
		if got := ccaas.key(in); got != want {
			t.Errorf("CCAA %q = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"Valencia/Valéncia": "valencia", "València": "valencia", "Castellón/Castelló": "castellon",
		"Araba/Álava": "araba", "Vizcaya": "bizkaia", "Palmas, Las": "las palmas", "Orense": "ourense", "Lisboa": "",
	} {
		if got := provinces.key(in); got != want {
			t.Errorf("province %q = %q, want %q", in, got, want)
		}
	}
	distinct := map[string]bool{}
	for _, k := range provinces {
		distinct[k] = true
	}
	if len(distinct) != 52 {
		t.Errorf("%d provinces and autonomous cities, want 52", len(distinct))
	}
}

func TestDefaultTimeoutIsApplied(t *testing.T) {
	ctx, cancel := withDefaultTimeout(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Error("no deadline")
	}
}
