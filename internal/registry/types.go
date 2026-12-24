// Package registry implements a hardened, strictly read-only client for the workbooks of
// Spain's national carbon footprint, offsetting, and CO2 absorption project registry,
// published by MITECO (Oficina Española de Cambio Climático, OECC).
package registry

import "time"

const (
	// DefaultBaseURL is the official MITECO origin.
	DefaultBaseURL = "https://www.miteco.gob.es"

	// DefaultTimeout bounds one command or tool call. It leaves room for the crawl delay
	// between the three workbooks.
	DefaultTimeout = 90 * time.Second

	// UserAgent is the honest descriptive User-Agent sent with every request.
	UserAgent = "huella-carbono-cli/0.1 (+https://github.com/AbrahamCete/huella-carbono-cli)"

	// AttributionText names the source, as the MITECO legal notice requires.
	AttributionText = "Ministerio para la Transición Ecológica y el Reto Demográfico (MITECO — OECC)"
	// LegalNoticeURL is the MITECO legal notice with the reuse conditions.
	LegalNoticeURL = "https://www.miteco.gob.es/es/atencion-al-ciudadano/aviso-legal.html"

	// TransportLocalLoopbackOverride marks responses obtained through HUELLA_BASE_URL.
	TransportLocalLoopbackOverride = "local_loopback_override"
)

const listingsPath = "/content/dam/miteco/es/cambio-climatico/temas/registro-huella/listados/"

// Upstream workbook paths.
const (
	FootprintsPath = listingsPath + "listadohuelladecarbono.xlsx"
	ProjectsPath   = listingsPath + "listadoproyectosdeabsorcion.xlsx"
	MovementsPath  = listingsPath + "listadomovimientos.xlsx"
)

// Source exposes provenance and attribution for every response.
type Source struct {
	Provider     string  `json:"provider"`
	Dataset      string  `json:"dataset"`
	LegalNotice  string  `json:"legal_notice"`
	URL          string  `json:"url"`
	LastModified *string `json:"last_modified"`
	RetrievedAt  string  `json:"retrieved_at"`
	ValidatedAt  string  `json:"validated_at"`
	Cached       bool    `json:"cached"`
	Transport    string  `json:"transport,omitempty"`
}

// Warning is a structured data-quality caveat.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Page describes the returned slice of all matching rows.
type Page struct {
	TotalMatched int  `json:"total_matched"`
	Offset       int  `json:"offset"`
	Limit        int  `json:"limit"`
	Returned     int  `json:"returned"`
	NextOffset   *int `json:"next_offset"`
}

func newPage(total, offset, limit, returned int) Page {
	p := Page{TotalMatched: total, Offset: offset, Limit: limit, Returned: returned}
	if next := offset + returned; returned > 0 && next < total {
		p.NextOffset = &next
	}
	return p
}

// Footprint is one registered carbon footprint. Missing values are nil, never zero.
type Footprint struct {
	Code                string   `json:"code"`
	Organization        *string  `json:"organization"`
	NIF                 *string  `json:"nif"`
	Sector              *string  `json:"sector"`
	Year                *int     `json:"year"`
	YearPartial         bool     `json:"year_partial"`
	CCAA                *string  `json:"ccaa"`
	Size                *string  `json:"size"`
	Seal                *string  `json:"seal"`
	Scope               *string  `json:"scope"`
	Verified            *bool    `json:"verified"`
	Verifier            *string  `json:"verifier"`
	TotalTCO2e          *float64 `json:"total_tco2e"`
	Scope1TCO2e         *float64 `json:"scope1_tco2e"`
	Scope2TCO2e         *float64 `json:"scope2_tco2e"`
	Scope12TCO2e        *float64 `json:"scope1_2_tco2e"`
	Scope3TCO2e         *float64 `json:"scope3_tco2e"`
	IntensityTotal      *float64 `json:"intensity_total"`
	IntensityScope12    *float64 `json:"intensity_scope1_2"`
	ActivityUnit        *string  `json:"activity_unit"`
	Reduction           *string  `json:"reduction"`
	CompensatedFraction *float64 `json:"compensated_fraction"`
	Compensation        *string  `json:"compensation"`
	Boundaries          *string  `json:"boundaries"`
	RegisteredOn        *string  `json:"registered_on"`
}

// FootprintsQuery filters the footprint list. Zero values mean "no filter".
type FootprintsQuery struct {
	Query    string
	NIF      string
	Year     int
	CCAA     string
	Sector   string
	Seal     string
	Size     string
	Verified string // yes, no, or empty
	Limit    int
	Offset   int
}

// FootprintsResult is a page of footprints in published order.
type FootprintsResult struct {
	Page
	Rows     []Footprint `json:"rows"`
	Warnings []Warning   `json:"warnings"`
	Source   Source      `json:"source"`
}

// CompanyResult is the whole footprint history of one NIF, by year.
type CompanyResult struct {
	NIF        string      `json:"nif"`
	Names      []string    `json:"names"`
	Years      []int       `json:"years"`
	Footprints []Footprint `json:"footprints"`
	Warnings   []Warning   `json:"warnings"`
	Source     Source      `json:"source"`
}

// RankingQuery selects the largest footprints of one year.
type RankingQuery struct {
	Year   int // 0 means the newest year with many registrations
	By     string
	CCAA   string
	Sector string
	Size   string
	Limit  int
}

// RankedFootprint is one position of a ranking.
type RankedFootprint struct {
	Rank  int     `json:"rank"`
	Value float64 `json:"value_tco2e"`
	Footprint
}

// RankingResult lists the largest footprints of one year.
type RankingResult struct {
	Year            int               `json:"year"`
	By              string            `json:"by"`
	Matched         int               `json:"matched"`
	ExcludedMissing int               `json:"excluded_missing_value"`
	Rows            []RankedFootprint `json:"rows"`
	Warnings        []Warning         `json:"warnings"`
	Source          Source            `json:"source"`
}

// Project status values.
const (
	StatusRegistered  = "registered"
	StatusUnderReview = "under_review"
	StatusWithdrawn   = "withdrawn"
)

// Project is one CO2 absorption project. The published contact column is never read.
type Project struct {
	Code                   string   `json:"code"`
	Status                 string   `json:"status"`
	Name                   *string  `json:"name"`
	Municipality           *string  `json:"municipality"`
	Province               *string  `json:"province"`
	CCAA                   *string  `json:"ccaa"`
	AreaHa                 *float64 `json:"area_ha"`
	ExpectedTCO2           *float64 `json:"expected_absorption_tco2"`
	GuaranteePoolTCO2      *float64 `json:"guarantee_pool_tco2"`
	InitiallyAvailableTCO2 *float64 `json:"initially_available_tco2"`
	InitialUnitCodes       *string  `json:"initial_unit_codes"`
	RetiredTCO2            *float64 `json:"retired_tco2"`
	AvailableTCO2          *float64 `json:"available_tco2"`
	Transferable           *bool    `json:"transferable_to_third_parties"`
	PermanenceYears        *float64 `json:"permanence_years"`
	Promoter               *string  `json:"promoter"`
	RegisteredOn           *string  `json:"registered_on"`
	WithdrawnOn            *string  `json:"withdrawn_on"`
	StatusReason           *string  `json:"status_reason"`
	Description            *string  `json:"description"`
	ReportURL              *string  `json:"report_url"`
}

// ProjectsQuery filters the projects. Zero values mean "no filter".
type ProjectsQuery struct {
	Query        string
	Status       string
	Province     string
	CCAA         string
	Available    bool
	Transferable bool
	Limit        int
	Offset       int
}

// ProjectsResult is a page of projects in published order.
type ProjectsResult struct {
	Page
	Rows     []Project `json:"rows"`
	Warnings []Warning `json:"warnings"`
	Source   Source    `json:"source"`
}

// ProjectResult is one project.
type ProjectResult struct {
	Project  Project   `json:"project"`
	Warnings []Warning `json:"warnings"`
	Source   Source    `json:"source"`
}

// Movement types.
const (
	TypeCompensation = "compensation"
	TypeCancellation = "cancellation"
	TypeTransfer     = "transfer"
	TypeAnnulment    = "annulment"
)

// Movement is one registered movement of absorption units.
type Movement struct {
	Type                string   `json:"type"`
	Date                *string  `json:"date"`
	Organization        *string  `json:"organization"`
	NIF                 *string  `json:"nif"`
	Recipient           *string  `json:"recipient"`
	TCO2                *float64 `json:"tco2"`
	FootprintYear       *int     `json:"footprint_year"`
	CompensatedFraction *float64 `json:"compensated_fraction"`
	ProjectCode         *string  `json:"project_code"`
	ProjectName         *string  `json:"project_name"`
	UnitCodes           string   `json:"unit_codes"`
	AffectedMovement    *string  `json:"affected_movement"`
	GuaranteePoolBacked *bool    `json:"guarantee_pool_backed"`
}

// OffsetsQuery filters the movements. Zero values mean "no filter".
type OffsetsQuery struct {
	Type          string
	Query         string
	NIF           string
	Project       string
	Year          int // year of the movement date
	FootprintYear int
	Limit         int
	Offset        int
}

// TypeTotal adds up the matching movements of one type.
type TypeTotal struct {
	Type      string  `json:"type"`
	Movements int     `json:"movements"`
	TCO2      float64 `json:"tco2"`
}

// OffsetsResult is a page of movements in published order.
type OffsetsResult struct {
	Page
	Totals   []TypeTotal `json:"totals_by_type"`
	Rows     []Movement  `json:"rows"`
	Warnings []Warning   `json:"warnings"`
	Source   Source      `json:"source"`
}

// PublishedTotal is a figure that a workbook states above its table.
type PublishedTotal struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

// LabelCount counts the footprints with one published label.
type LabelCount struct {
	Label      string `json:"label"`
	Footprints int    `json:"footprints"`
}

// YearCount counts the footprints of one year.
type YearCount struct {
	Year         int  `json:"year"`
	Footprints   int  `json:"footprints"`
	MissingTotal int  `json:"missing_total"`
	Partial      bool `json:"partial"`
}

// FootprintStats summarizes the footprint workbook.
type FootprintStats struct {
	Footprints    int          `json:"footprints"`
	DistinctNIFs  int          `json:"distinct_nifs"`
	WithoutNIF    int          `json:"without_nif"`
	MissingTotals int          `json:"missing_total"`
	ByYear        []YearCount  `json:"by_year"`
	BySeal        []LabelCount `json:"by_seal"`
	BySize        []LabelCount `json:"by_size"`
	ByCCAA        []LabelCount `json:"by_ccaa"`
	BySector      []LabelCount `json:"by_sector"`
}

// ProjectGroup adds up the projects of one status.
type ProjectGroup struct {
	Status          string           `json:"status"`
	Projects        int              `json:"projects"`
	AreaHa          float64          `json:"area_ha"`
	AvailableTCO2   *float64         `json:"available_tco2"`
	UpdatedOn       *string          `json:"updated_on"`
	PublishedTotals []PublishedTotal `json:"published_totals"`
}

// MovementGroup adds up the movements of one type.
type MovementGroup struct {
	TypeTotal
	UpdatedOn       *string          `json:"updated_on"`
	PublishedTotals []PublishedTotal `json:"published_totals"`
}

// StatsResult summarizes one or all workbooks.
type StatsResult struct {
	Dataset    string          `json:"dataset"`
	Footprints *FootprintStats `json:"footprints,omitempty"`
	Projects   []ProjectGroup  `json:"projects,omitempty"`
	Offsets    []MovementGroup `json:"offsets,omitempty"`
	Warnings   []Warning       `json:"warnings"`
	Sources    []Source        `json:"sources"`
}

// ValidationError indicates invalid CLI/MCP input or configuration (exit code 2).
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// NotFoundError indicates that the registry has no such company or project (exit code 3).
type NotFoundError struct{ Message string }

func (e *NotFoundError) Error() string { return e.Message }

// UpstreamError indicates an upstream, network, or response failure (exit code 1).
type UpstreamError struct {
	StatusCode int
	Blocked    bool
	RetryAfter string
	Message    string
}

func (e *UpstreamError) Error() string { return e.Message }
