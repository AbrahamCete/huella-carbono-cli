package registry

import (
	"context"
	"strings"
)

// The project sheets have different layouts, so each one lists its columns. The contact
// column ("Datos de contacto") holds personal names, phones, and e-mail addresses. It is
// left out on purpose: no spec may ever map it.
var (
	registeredSheet = sheetSpec{sheet: "PROYECTOS INSCRITOS", columns: append(projectColumns(),
		append(absorptionColumns(),
			column{key: "units", header: "cod.tdisponiblesalinicio", optional: true})...)}
	reviewSheet = sheetSpec{sheet: "PROYECTOS EN REVISIÓN", columns: append(projectColumns(),
		append(absorptionColumns(),
			column{key: "reason", header: "motivoderevision", optional: true})...)}
	withdrawnSheet = sheetSpec{sheet: "BAJAS", columns: append(projectColumns(),
		column{key: "withdrawn", header: "fechadebaja"},
		column{key: "reason", header: "motivodebaja", optional: true})}

	projectSheets = []struct {
		status string
		spec   sheetSpec
	}{
		{StatusRegistered, registeredSheet},
		{StatusUnderReview, reviewSheet},
		{StatusWithdrawn, withdrawnSheet},
	}
)

func projectColumns() []column {
	return []column{
		{key: "code", header: "codigo"},
		{key: "name", header: "nombredelproyecto"},
		{key: "municipality", header: "municipio"},
		{key: "province", header: "provincia"},
		{key: "ccaa", header: "ccaa"},
		{key: "area", header: "superficie", unit: "ha"},
		{key: "permanence", header: "periodoperm.", optional: true},
		{key: "promoter", header: "promotordelproyecto"},
		{key: "registered", header: "fechadeinscripcion", optional: true},
		{key: "description", header: "descripcion", optional: true},
	}
}

func absorptionColumns() []column {
	return []column{
		{key: "expected", header: "abs.previstaperiodoperm.", unit: "tco2"},
		{key: "pool", header: "abs.bolsagarantia", unit: "tco2"},
		{key: "initial", header: "abs.disp.inicio", unit: "tco2"},
		{key: "retired", header: "abs.retiradas", unit: "tco2"},
		{key: "available", header: "abs.disponibles", unit: "tco2"},
		{key: "transferable", header: "cesionaterceros", optional: true},
		{key: "report", header: "masinformacion", optional: true},
	}
}

func newProject(r sheetRow, status string) Project {
	return Project{
		Code:                   *r.text("code"),
		Status:                 status,
		Name:                   r.text("name"),
		Municipality:           r.text("municipality"),
		Province:               r.text("province"),
		CCAA:                   r.text("ccaa"),
		AreaHa:                 r.number("area"),
		ExpectedTCO2:           r.number("expected"),
		GuaranteePoolTCO2:      r.number("pool"),
		InitiallyAvailableTCO2: r.number("initial"),
		InitialUnitCodes:       r.text("units"),
		RetiredTCO2:            r.number("retired"),
		AvailableTCO2:          r.number("available"),
		Transferable:           r.yesNo("transferable"),
		PermanenceYears:        r.number("permanence"),
		Promoter:               r.text("promoter"),
		RegisteredOn:           r.date("registered"),
		WithdrawnOn:            r.date("withdrawn"),
		StatusReason:           r.text("reason"),
		Description:            r.text("description"),
		ReportURL:              r.link("report"),
	}
}

var warnContacts = Warning{"contact_details_omitted", "The workbook also publishes contact details with personal data for each project. This tool never returns them."}

// eachProject streams the projects of the given status, or of all of them.
func (c *Client) eachProject(ctx context.Context, status string, visit func(Project) error) (*dataset, map[string]*sheetInfo, error) {
	specs := make([]sheetSpec, len(projectSheets))
	for i, s := range projectSheets {
		specs[i] = s.spec
	}
	d, err := c.load(ctx, ProjectsPath, "Registro de huella de carbono: proyectos de absorción de CO2 (listadoproyectosdeabsorcion.xlsx)", "the absorption project workbook", specs...)
	if err != nil {
		return nil, nil, err
	}
	infos := map[string]*sheetInfo{}
	for _, s := range projectSheets {
		if status != "" && status != s.status {
			continue
		}
		info, err := d.read(ctx, s.spec, func(r sheetRow) error {
			return visit(newProject(r, s.status))
		})
		if err != nil {
			return nil, nil, err
		}
		infos[s.status] = info
	}
	return d, infos, nil
}

func infoList(infos map[string]*sheetInfo) []*sheetInfo {
	out := make([]*sheetInfo, 0, len(infos))
	for _, info := range infos {
		out = append(out, info)
	}
	return out
}

// Projects returns one page of the projects that match every filter.
func (c *Client) Projects(ctx context.Context, q ProjectsQuery) (*ProjectsResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	words := textMatcher(q.Query)
	province, ccaa := placeMatcher(provinces, q.Province), placeMatcher(ccaas, q.CCAA)
	matched, rows, budget := 0, []Project{}, textBudget{}
	d, infos, err := c.eachProject(ctx, q.Status, func(p Project) error {
		if (q.Available && (p.AvailableTCO2 == nil || *p.AvailableTCO2 <= 0)) ||
			(q.Transferable && (p.Transferable == nil || !*p.Transferable)) ||
			!province(p.Province) || !ccaa(p.CCAA) || !words(&p.Code, p.Name, p.Municipality, p.Promoter) {
			return nil
		}
		if matched++; matched > q.Offset && len(rows) < q.Limit {
			rows = append(rows, p)
			return budget.keep(textBytes(p))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	warnings := qualityWarnings(infoList(infos)...)
	if matched == 0 {
		warnings = append(warnings, warnNoRows)
	}
	return &ProjectsResult{
		Page:     newPage(matched, q.Offset, q.Limit, len(rows)),
		Rows:     rows,
		Warnings: append(warnings, warnContacts),
		Source:   d.source,
	}, nil
}

// Project returns one project, whatever its status.
func (c *Client) Project(ctx context.Context, code string) (*ProjectResult, error) {
	if err := validateProjectCode(code); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	var found *Project
	d, infos, err := c.eachProject(ctx, "", func(p Project) error {
		if found == nil && strings.EqualFold(p.Code, code) {
			found = &p
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, &NotFoundError{Message: "the registry has no absorption project " + strings.ToLower(code)}
	}
	return &ProjectResult{Project: *found, Warnings: append(qualityWarnings(infoList(infos)...), warnContacts), Source: d.source}, nil
}
