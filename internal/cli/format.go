package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registry"
	"github.com/AbrahamCete/huella-carbono-cli/internal/safe"
)

func writeJSON(ctx context.Context, w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeBytesContext(ctx, w, safe.WireEscapeJSON(buf.Bytes()))
}

// humanWriter builds terminal output. Every line is sanitized as a whole, so upstream
// text can never reach the terminal raw.
type humanWriter struct{ buf bytes.Buffer }

func (h *humanWriter) line(format string, args ...any) {
	h.buf.WriteString(safe.SanitizeText(fmt.Sprintf(format, args...)))
	h.buf.WriteByte('\n')
}

func (h *humanWriter) page(p registry.Page) {
	h.line("Matched: %d  Returned: %d  Offset: %d", p.TotalMatched, p.Returned, p.Offset)
	if p.NextOffset != nil {
		h.line("Next page: --offset %d", *p.NextOffset)
	}
}

func (h *humanWriter) warnings(warnings []registry.Warning) {
	for _, w := range warnings {
		h.line("Warning [%s]: %s", w.Code, w.Message)
	}
}

func (h *humanWriter) footer(warnings []registry.Warning, sources ...registry.Source) {
	h.warnings(warnings)
	for _, src := range sources {
		h.line("Source: %s. %s. File updated: %s. Legal notice: %s", src.Provider, src.Dataset, textOr(src.LastModified), src.LegalNotice)
	}
	if len(sources) > 0 && sources[0].Transport == registry.TransportLocalLoopbackOverride {
		h.line("Notice: HUELLA_BASE_URL loopback override active; data was fetched from a local loopback server, not from MITECO.")
	}
}

func textOr(p *string) string {
	if p == nil {
		return "N/A"
	}
	return *p
}

func numberOr(p *float64) string {
	if p == nil {
		return "N/A"
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

func yearOr(p *int) string {
	if p == nil {
		return "N/A"
	}
	return strconv.Itoa(*p)
}

func yesNoOr(p *bool) string {
	switch {
	case p == nil:
		return "N/A"
	case *p:
		return "yes"
	}
	return "no"
}

func percentOr(p *float64) string {
	if p == nil {
		return "N/A"
	}
	return strconv.FormatFloat(math.Round(*p*1e6)/1e4, 'f', -1, 64) + "%"
}

func (h *humanWriter) footprint(f registry.Footprint) {
	year := yearOr(f.Year)
	if f.YearPartial {
		year += " (partial)"
	}
	h.line("  %s | %s | %s | NIF %s | %s | %s", year, f.Code, textOr(f.Organization), textOr(f.NIF), textOr(f.CCAA), textOr(f.Sector))
	h.line("      total=%s t | scope 1=%s | scope 2=%s | scope 1+2=%s | scope 3=%s | seal: %s | verified: %s",
		numberOr(f.TotalTCO2e), numberOr(f.Scope1TCO2e), numberOr(f.Scope2TCO2e), numberOr(f.Scope12TCO2e), numberOr(f.Scope3TCO2e), textOr(f.Seal), yesNoOr(f.Verified))
}

func renderFootprints(h *humanWriter, r *registry.FootprintsResult) {
	h.page(r.Page)
	for _, f := range r.Rows {
		h.footprint(f)
	}
	h.footer(r.Warnings, r.Source)
}

func renderCompany(h *humanWriter, r *registry.CompanyResult) {
	h.line("NIF %s: %s", r.NIF, strings.Join(r.Names, "; "))
	h.line("Footprints: %d", len(r.Footprints))
	for _, f := range r.Footprints {
		h.footprint(f)
	}
	h.footer(r.Warnings, r.Source)
}

func renderRanking(h *humanWriter, r *registry.RankingResult) {
	h.line("Largest footprints of %d by %s (tCO2e). Matched: %d  Without value: %d", r.Year, r.By, r.Matched, r.ExcludedMissing)
	for _, f := range r.Rows {
		h.line("  %d. %s t | %s | %s | NIF %s | %s", f.Rank, numberOr(&f.Value), textOr(f.Organization), f.Code, textOr(f.NIF), textOr(f.Sector))
	}
	h.footer(r.Warnings, r.Source)
}

func (h *humanWriter) project(p registry.Project) {
	h.line("  %s | %s | %s | %s (%s) | promoter: %s", p.Code, p.Status, textOr(p.Name), textOr(p.Municipality), textOr(p.Province), textOr(p.Promoter))
	h.line("      area=%s ha | expected=%s t | available=%s t | transferable: %s | registered: %s", numberOr(p.AreaHa), numberOr(p.ExpectedTCO2), numberOr(p.AvailableTCO2), yesNoOr(p.Transferable), textOr(p.RegisteredOn))
}

func renderProjects(h *humanWriter, r *registry.ProjectsResult) {
	h.page(r.Page)
	for _, p := range r.Rows {
		h.project(p)
	}
	h.footer(r.Warnings, r.Source)
}

func renderProject(h *humanWriter, r *registry.ProjectResult) {
	p := r.Project
	h.project(p)
	h.line("      community: %s | permanence: %s years | guarantee pool: %s t | initially available: %s t | retired: %s t", textOr(p.CCAA), numberOr(p.PermanenceYears), numberOr(p.GuaranteePoolTCO2), numberOr(p.InitiallyAvailableTCO2), numberOr(p.RetiredTCO2))
	h.line("      withdrawn: %s | reason: %s", textOr(p.WithdrawnOn), textOr(p.StatusReason))
	h.line("      %s", textOr(p.Description))
	h.line("      report: %s", textOr(p.ReportURL))
	h.footer(r.Warnings, r.Source)
}

func renderOffsets(h *humanWriter, r *registry.OffsetsResult) {
	h.page(r.Page)
	for _, t := range r.Totals {
		h.line("  All matching rows, %s: %d movements, %s t", t.Type, t.Movements, numberOr(&t.TCO2))
	}
	for _, m := range r.Rows {
		h.line("  %s | %s | %s t | %s | project %s %s", textOr(m.Date), m.Type, numberOr(m.TCO2), textOr(m.Organization), textOr(m.ProjectCode), textOr(m.ProjectName))
		switch m.Type {
		case registry.TypeCompensation:
			h.line("      NIF %s | footprint year %s | offset share %s", textOr(m.NIF), yearOr(m.FootprintYear), percentOr(m.CompensatedFraction))
		case registry.TypeTransfer:
			h.line("      recipient: %s", textOr(m.Recipient))
		case registry.TypeAnnulment:
			h.line("      affected movement: %s | backed by the guarantee pool: %s", textOr(m.AffectedMovement), yesNoOr(m.GuaranteePoolBacked))
		}
	}
	h.footer(r.Warnings, r.Source)
}

func (h *humanWriter) labels(title string, counts []registry.LabelCount) {
	h.line("%s:", title)
	for _, c := range counts {
		h.line("  %6d  %s", c.Footprints, c.Label)
	}
}

func (h *humanWriter) published(updated *string, totals []registry.PublishedTotal) {
	h.line("    stated by MITECO, updated %s:", textOr(updated))
	for _, t := range totals {
		h.line("      %s: %s", t.Label, numberOr(&t.Value))
	}
}

func renderStats(h *humanWriter, r *registry.StatsResult) {
	if s := r.Footprints; s != nil {
		h.line("Footprints: %d  Distinct NIFs: %d  Without NIF: %d  Without a published total: %d", s.Footprints, s.DistinctNIFs, s.WithoutNIF, s.MissingTotals)
		h.line("By year:")
		for _, y := range s.ByYear {
			note := ""
			if y.Partial {
				note = "  (partial)"
			}
			h.line("  %d  %d%s", y.Year, y.Footprints, note)
		}
		h.labels("By seal", s.BySeal)
		h.labels("By size", s.BySize)
		h.labels("By autonomous community", s.ByCCAA)
		h.labels("By sector", s.BySector)
	}
	for _, g := range r.Projects {
		h.line("Projects %s: %d  area=%s ha  available=%s t", g.Status, g.Projects, numberOr(&g.AreaHa), numberOr(g.AvailableTCO2))
		h.published(g.UpdatedOn, g.PublishedTotals)
	}
	for _, g := range r.Offsets {
		h.line("Movements %s: %d  %s t", g.Type, g.Movements, numberOr(&g.TCO2))
		h.published(g.UpdatedOn, g.PublishedTotals)
	}
	h.footer(r.Warnings, r.Sources...)
}
