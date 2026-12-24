package registry

import (
	"context"
	"regexp"
	"strings"
)

var (
	movementSheets = []struct {
		kind string
		spec sheetSpec
	}{
		{TypeCompensation, sheetSpec{"COMPENSACIONES", append(unitColumns(),
			column{key: "organization", header: "organizacionquecompensasuhuelladecarbono"},
			column{key: "nif", header: "nif"},
			column{key: "footprint_year", header: "anohuella"},
			column{key: "fraction", header: "%huellacompensada", optional: true},
			column{key: "date", header: "fechacompensacion"},
		)}},
		{TypeCancellation, sheetSpec{"CANCELACIONES", append(unitColumns(),
			column{key: "organization", header: "personafisicaojuridicaquecancela"},
			column{key: "date", header: "fechacancelacion"},
		)}},
		{TypeTransfer, sheetSpec{"TRASPASOS", append(unitColumns(),
			column{key: "organization", header: "cedente"},
			column{key: "recipient", header: "receptor"},
			column{key: "date", header: "fechatraspaso"},
		)}},
		{TypeAnnulment, sheetSpec{"ANULACIONES Y BOLSA DE GARANTÍA", []column{
			{key: "units", header: "codigounidadanulada"},
			{key: "tco2", header: "tco2"},
			{key: "affected", header: "movimientoafectado", optional: true},
			{key: "backed", header: "respaldobolsagarantia", optional: true},
			{key: "date", header: "fecha"},
			{key: "organization", header: "personafisicaojuridicaafectada"},
		}}},
	}

	// unitProject extracts the project from unit codes such as
	// "2019-b012-d0001501-a0000081/00531-00681".
	unitProject = regexp.MustCompile(`^[0-9]{4}-b[0-9]+`)
)

// unitColumns are shared by three sheets. Unit codes identify each movement.
func unitColumns() []column {
	return []column{
		{key: "units", header: "codigounidades"},
		{key: "tco2", header: "tco2"},
		{key: "project", header: "codigoproyecto"},
		{key: "project_name", header: "nombreproyecto", optional: true},
	}
}

func newMovement(r sheetRow, kind string) Movement {
	m := Movement{
		Type:                kind,
		Date:                r.date("date"),
		Organization:        r.text("organization"),
		NIF:                 r.text("nif"),
		Recipient:           r.text("recipient"),
		TCO2:                r.number("tco2"),
		FootprintYear:       r.integer("footprint_year"),
		CompensatedFraction: r.number("fraction"),
		ProjectCode:         r.text("project"),
		ProjectName:         r.text("project_name"),
		UnitCodes:           *r.text("units"),
		AffectedMovement:    r.text("affected"),
		GuaranteePoolBacked: r.yesNo("backed"),
	}
	if m.ProjectCode == nil {
		if code := unitProject.FindString(m.UnitCodes); code != "" {
			m.ProjectCode = &code
		}
	}
	return m
}

// eachMovement streams the movements of the given type, or of all of them.
func (c *Client) eachMovement(ctx context.Context, kind string, visit func(Movement) error) (*dataset, map[string]*sheetInfo, error) {
	specs := make([]sheetSpec, len(movementSheets))
	for i, s := range movementSheets {
		specs[i] = s.spec
	}
	d, err := c.load(ctx, MovementsPath, "Registro de huella de carbono: compensaciones, cancelaciones, traspasos y anulaciones (listadomovimientos.xlsx)", "the movement workbook", specs...)
	if err != nil {
		return nil, nil, err
	}
	infos := map[string]*sheetInfo{}
	for _, s := range movementSheets {
		if kind != "" && kind != s.kind {
			continue
		}
		info, err := d.read(ctx, s.spec, func(r sheetRow) error {
			return visit(newMovement(r, s.kind))
		})
		if err != nil {
			return nil, nil, err
		}
		infos[s.kind] = info
	}
	return d, infos, nil
}

func (t *TypeTotal) add(m Movement) {
	t.Movements++
	if m.TCO2 != nil {
		t.TCO2 += *m.TCO2
	}
}

var (
	warnOnlyCompensations = Warning{"only_compensations_have_field", "Only compensations publish a NIF and a footprint year, so these filters exclude the other movement types."}
	warnNotAdditive       = Warning{"types_not_additive", "Do not add up the totals of different types. Annulments undo other movements, and transferred units leave the transfer list when they are used."}
)

// Offsets returns one page of the movements that match every filter.
func (c *Client) Offsets(ctx context.Context, q OffsetsQuery) (*OffsetsResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	words, nif := textMatcher(q.Query), normalizeNIF(q.NIF)
	res := &OffsetsResult{Rows: []Movement{}, Totals: []TypeTotal{}}
	matched, budget := 0, textBudget{}
	d, infos, err := c.eachMovement(ctx, q.Type, func(m Movement) error {
		if (nif != "" && (m.NIF == nil || normalizeNIF(*m.NIF) != nif)) ||
			(q.FootprintYear != 0 && intOr(m.FootprintYear) != q.FootprintYear) ||
			(q.Year != 0 && (m.Date == nil || !strings.HasPrefix(*m.Date, itoa(q.Year)+"-"))) ||
			(q.Project != "" && (m.ProjectCode == nil || !strings.EqualFold(*m.ProjectCode, q.Project))) ||
			!words(m.Organization, m.Recipient, m.ProjectName) {
			return nil
		}
		if n := len(res.Totals); n == 0 || res.Totals[n-1].Type != m.Type {
			res.Totals = append(res.Totals, TypeTotal{Type: m.Type})
		}
		res.Totals[len(res.Totals)-1].add(m)
		if matched++; matched > q.Offset && len(res.Rows) < q.Limit {
			res.Rows = append(res.Rows, m)
			return budget.keep(textBytes(m))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Page = newPage(matched, q.Offset, q.Limit, len(res.Rows))
	res.Source = d.source
	res.Warnings = qualityWarnings(infoList(infos)...)
	if matched == 0 {
		res.Warnings = append(res.Warnings, warnNoRows)
	}
	if q.Type != TypeCompensation && (nif != "" || q.FootprintYear != 0) {
		res.Warnings = append(res.Warnings, warnOnlyCompensations)
	}
	if len(res.Totals) > 1 {
		res.Warnings = append(res.Warnings, warnNotAdditive)
	}
	return res, nil
}
