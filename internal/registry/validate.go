package registry

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/AbrahamCete/huella-carbono-cli/internal/safe"
)

// Pagination and text bounds shared by the CLI and the MCP schemas.
const (
	DefaultLimit   = 50
	MaxLimit       = 500
	MaxOffset      = 1_000_000
	MaxQueryLength = 100
	MinYear        = 1990
	MaxYear        = 2100

	DefaultRankingLimit = 10
)

// Patterns shared by validation and the MCP schemas.
const (
	NIFPattern         = `^[A-Za-z0-9][A-Za-z0-9 .-]{6,13}$`
	ProjectCodePattern = `^[0-9]{4}-[bB][0-9]{1,6}$`
)

// Dataset names accepted by Stats.
const (
	DatasetFootprints = "footprints"
	DatasetProjects   = "projects"
	DatasetOffsets    = "offsets"
	DatasetAll        = "all"
)

// Seal filters that match every seal with that component.
const (
	SealAnyReduced = "reduzco"
	SealAnyOffset  = "compenso"
)

var (
	nifRe         = regexp.MustCompile(NIFPattern)
	projectCodeRe = regexp.MustCompile(ProjectCodePattern)

	// Datasets lists the values accepted by Stats.
	Datasets = []string{DatasetFootprints, DatasetProjects, DatasetOffsets, DatasetAll}
	// Seals lists the seal filters: the four exact seals, and any seal with a component.
	Seals = []string{"calculo", "calculo-reduzco", "calculo-compenso", "calculo-reduzco-compenso", SealAnyReduced, SealAnyOffset}
	// Sizes lists the published organization sizes as slugs.
	Sizes = []string{"micro", "pequena", "mediana", "gran-empresa", "administracion", "entidad-sin-animo-de-lucro", "otros"}
	// YesNo lists the values of the verified filter.
	YesNo = []string{"yes", "no"}
	// Statuses lists the project status filters.
	Statuses = []string{StatusRegistered, StatusUnderReview, StatusWithdrawn}
	// MovementTypes lists the movement type filters.
	MovementTypes = []string{TypeCompensation, TypeCancellation, TypeTransfer, TypeAnnulment}
	// RankingMetrics lists the values that can be ranked.
	RankingMetrics = []string{"total", "scope1", "scope2", "scope12", "scope3"}
)

func itoa(n int) string { return strconv.Itoa(n) }

func roundCents(v float64) float64 { return math.Round(v*100) / 100 }

func validateEnum(name, value string, allowed []string) error {
	if value != "" && !slices.Contains(allowed, value) {
		return &ValidationError{Message: fmt.Sprintf("%s must be one of: %s", name, strings.Join(allowed, ", "))}
	}
	return nil
}

func validateLimit(limit int) error {
	if limit < 1 || limit > MaxLimit {
		return &ValidationError{Message: fmt.Sprintf("limit must be between 1 and %d", MaxLimit)}
	}
	return nil
}

func validatePage(limit, offset int) error {
	if offset < 0 || offset > MaxOffset {
		return &ValidationError{Message: fmt.Sprintf("offset must be between 0 and %d", MaxOffset)}
	}
	return validateLimit(limit)
}

func validateYear(name string, year int) error {
	if year != 0 && (year < MinYear || year > MaxYear) {
		return &ValidationError{Message: fmt.Sprintf("%s must be between %d and %d", name, MinYear, MaxYear)}
	}
	return nil
}

func validateText(name, s string) error {
	switch {
	case s == "":
		return nil
	case safe.HasInvalidInput(s):
		return &ValidationError{Message: name + " contains invalid UTF-8, control, or BiDi characters"}
	case foldText(s) == "":
		return &ValidationError{Message: name + " must contain letters or digits"}
	case len([]rune(s)) > MaxQueryLength:
		return &ValidationError{Message: fmt.Sprintf("%s exceeds %d characters", name, MaxQueryLength)}
	}
	return nil
}

func validatePlace(name, s string, known places) error {
	if err := validateText(name, s); err != nil {
		return err
	}
	if s != "" && known.key(s) == "" {
		return &ValidationError{Message: name + " is not a known Spanish name (for example: Madrid, Illes Balears, La Rioja)"}
	}
	return nil
}

func validateSector(s string) error {
	if len(s) == 1 && !strings.Contains("ABCDEFGHIJKLMNOPQRSTU", strings.ToUpper(s)) {
		return &ValidationError{Message: "sector must be a CNAE section letter from A to U, or words of its name"}
	}
	return validateText("sector", s)
}

// ValidateNIF accepts a Spanish tax ID with optional separators. The control character
// is not checked, because the registry itself contains NIFs with typing errors.
func ValidateNIF(s string) error {
	n := normalizeNIF(s)
	if !nifRe.MatchString(s) || len(n) < 7 || len(n) > 9 || !strings.ContainsAny(n, "0123456789") {
		return &ValidationError{Message: "nif must be a Spanish tax ID such as A78304516"}
	}
	return nil
}

func validateProjectCode(s string) error {
	if !projectCodeRe.MatchString(s) {
		return &ValidationError{Message: "project code must look like 2015-b005"}
	}
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the query before any network I/O.
func (q FootprintsQuery) Validate() error {
	if q.NIF != "" {
		if err := ValidateNIF(q.NIF); err != nil {
			return err
		}
	}
	return firstError(
		validateText("query", q.Query),
		validateYear("year", q.Year),
		validatePlace("ccaa", q.CCAA, ccaas),
		validateSector(q.Sector),
		validateEnum("seal", q.Seal, Seals),
		validateEnum("size", q.Size, Sizes),
		validateEnum("verified", q.Verified, YesNo),
		validatePage(q.Limit, q.Offset),
	)
}

// Validate checks the query before any network I/O.
func (q RankingQuery) Validate() error {
	return firstError(
		validateYear("year", q.Year),
		validateEnum("by", q.By, RankingMetrics),
		validatePlace("ccaa", q.CCAA, ccaas),
		validateSector(q.Sector),
		validateEnum("size", q.Size, Sizes),
		validateLimit(q.Limit),
	)
}

// Validate checks the query before any network I/O.
func (q ProjectsQuery) Validate() error {
	return firstError(
		validateText("query", q.Query),
		validateEnum("status", q.Status, Statuses),
		validatePlace("province", q.Province, provinces),
		validatePlace("ccaa", q.CCAA, ccaas),
		validatePage(q.Limit, q.Offset),
	)
}

// Validate checks the query before any network I/O.
func (q OffsetsQuery) Validate() error {
	if q.NIF != "" {
		if err := ValidateNIF(q.NIF); err != nil {
			return err
		}
	}
	if q.Project != "" {
		if err := validateProjectCode(q.Project); err != nil {
			return err
		}
	}
	return firstError(
		validateEnum("type", q.Type, MovementTypes),
		validateText("query", q.Query),
		validateYear("year", q.Year),
		validateYear("footprint_year", q.FootprintYear),
		validatePage(q.Limit, q.Offset),
	)
}
