package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registrytest"
)

const bigCell = `<c t="s"><v>0</v></c>` // refers to the only shared string

func inlineCell(s string) string { return `<c t="inlineStr"><is><t>` + s + `</t></is></c>` }

// repeatedRow is a sheet with a header and n equal rows. Every column refers to the one
// shared string, except for those in fixed.
func repeatedRow(name string, n int, fixed map[string]string, header ...string) registrytest.Sheet {
	var head, row strings.Builder
	for _, h := range header {
		head.WriteString(inlineCell(h))
		if cell, ok := fixed[h]; ok {
			row.WriteString(cell)
		} else {
			row.WriteString(bigCell)
		}
	}
	return registrytest.Sheet{Name: name, Raw: `<worksheet><sheetData><row>` + head.String() + `</row>` +
		strings.Repeat(`<row>`+row.String()+`</row>`, n) + `</sheetData></worksheet>`}
}

func withSharedString(text string, sheets ...registrytest.Sheet) []byte {
	return registrytest.Zip(replacePart(registrytest.Parts(sheets...), "xl/sharedStrings.xml", func(string) string {
		return `<sst><si><t>` + text + `</t></si></sst>`
	}))
}

func footprintBomb(size int) []byte {
	var header []string
	for _, h := range registrytest.FootprintHeader {
		header = append(header, h.(string))
	}
	number := func(n int) string { return fmt.Sprintf(`<c><v>%d</v></c>`, n) }
	return withSharedString(strings.Repeat("a", size), repeatedRow("VOLCADO_LISTA", 500, map[string]string{
		"CÓDIGO": inlineCell("2023-a1"), "NIF": inlineCell("B22222222"), "VERIFICA": inlineCell("No"), "AÑO": number(2023),
		"HUELLA TOTAL \n(tCO2 - tCO2e)": number(1), "FECHA INSCRIPCIÓN": number(45300),
	}, header...))
}

func projectBomb(size int) []byte {
	base := []string{"Código", "Nombre del proyecto", "Municipio", "Provincia", "CCAA", "Superficie (ha)", "Promotor del proyecto", "Descripción"}
	absorption := append(base[:len(base):len(base)], "Abs. prevista periodo perm. (tCO2)", "Abs. bolsa garantía (tCO2)", "Abs. disp. inicio (tCO2)", "Abs. retiradas (tCO2)", "Abs. disponibles (tCO2)")
	return withSharedString(strings.Repeat("a", size),
		repeatedRow("PROYECTOS INSCRITOS", 500, nil, absorption...),
		repeatedRow("PROYECTOS EN REVISIÓN", 0, nil, absorption...),
		repeatedRow("BAJAS", 0, nil, append(base[:len(base):len(base)], "Fecha de baja")...))
}

func movementBomb(size int) []byte {
	units := []string{"CÓDIGO UNIDADES", "tCO2", "CÓDIGO PROYECTO", "NOMBRE PROYECTO"}
	with := func(more ...string) []string { return append(units[:len(units):len(units)], more...) }
	return withSharedString(strings.Repeat("a", size),
		repeatedRow("COMPENSACIONES", 500, nil, with("ORGANIZACIÓN QUE COMPENSA SU HUELLA DE CARBONO", "NIF", "AÑO HUELLA", "FECHA COMPENSACIÓN")...),
		repeatedRow("CANCELACIONES", 0, nil, with("PERSONA FÍSICA O JURÍDICA QUE CANCELA", "FECHA CANCELACIÓN")...),
		repeatedRow("TRASPASOS", 0, nil, with("CEDENTE", "RECEPTOR", "FECHA TRASPASO")...),
		repeatedRow("ANULACIONES Y BOLSA DE GARANTÍA", 0, nil, "CÓDIGO UNIDAD ANULADA", "tCO2", "FECHA", "PERSONA FÍSICA O JURÍDICA AFECTADA"))
}

// preambleBomb repeats one long label above many figures.
func preambleBomb(size int) []byte {
	return withSharedString(strings.Repeat("a", size), registrytest.Sheet{Name: "VOLCADO_LISTA", Raw: `<worksheet><sheetData>` +
		strings.Repeat(`<row>`+strings.Repeat(bigCell+`<c><v>1</v></c>`, 100)+`</row>`, 50) + `</sheetData></worksheet>`})
}

// labelBomb has a different long label in every row, so that statistics keep them all.
func labelBomb(size int) []byte {
	var rows [][]any
	for i := range 500 {
		row := registrytest.FootprintRows()[2]
		row[3] = registrytest.Inline(fmt.Sprint(i, strings.Repeat("a", size-8)))
		rows = append(rows, row)
	}
	return registrytest.Footprints(rows...)
}

// TestSharedStringAmplificationIsRefused covers small workbooks whose rows expand to
// hundreds of megabytes, mostly by referring to one long shared string again and again.
func TestSharedStringAmplificationIsRefused(t *testing.T) {
	ctx := context.Background()
	footprints := func(c *Client) error {
		_, err := c.Footprints(ctx, FootprintsQuery{Limit: MaxLimit})
		return err
	}
	for _, tt := range []struct {
		name string
		path string
		body []byte
		run  func(*Client) error
		want string
	}{
		{"audited 256 KiB string", FootprintsPath, footprintBomb(256 << 10), footprints, "a cell is too long"},
		{"longest allowed string", FootprintsPath, footprintBomb(maxCellBytes), footprints, "more than 8 MiB of text"},
		{"company", FootprintsPath, footprintBomb(maxCellBytes), func(c *Client) error { _, err := c.Company(ctx, "B22222222"); return err }, "more than 8 MiB of text"},
		{"ranking", FootprintsPath, footprintBomb(maxCellBytes), func(c *Client) error { _, err := c.Ranking(ctx, RankingQuery{Limit: MaxLimit}); return err }, "more than 8 MiB of text"},
		{"projects", ProjectsPath, projectBomb(maxCellBytes), func(c *Client) error { _, err := c.Projects(ctx, ProjectsQuery{Limit: MaxLimit}); return err }, "more than 8 MiB of text"},
		{"offsets", MovementsPath, movementBomb(maxCellBytes), func(c *Client) error { _, err := c.Offsets(ctx, OffsetsQuery{Limit: MaxLimit}); return err }, "more than 8 MiB of text"},
		{"labels above the table", FootprintsPath, preambleBomb(maxCellBytes), footprints, "more than 8 MiB of text"},
		{"statistics labels", FootprintsPath, labelBomb(maxCellBytes), func(c *Client) error { _, err := c.Stats(ctx, ""); return err }, "more than 8 MiB of text"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.body) > 512<<10 {
				t.Fatalf("the workbook has %d bytes, so it shows no amplification", len(tt.body))
			}
			c, srv := newTestClient(t)
			srv.SetBody(tt.path, tt.body)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := tt.run(c)
			runtime.ReadMemStats(&after)
			var up *UpstreamError
			if !errors.As(err, &up) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
			if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 96 {
				t.Errorf("allocated %d MiB in total", got)
			}
		})
	}
}

func TestSmallPageOfLongRowsIsServed(t *testing.T) {
	c, srv := newTestClient(t)
	srv.SetBody(FootprintsPath, footprintBomb(maxCellBytes))
	res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 5})
	if err != nil || res.TotalMatched != 500 || len(*res.Rows[4].Organization) != maxCellBytes {
		t.Fatalf("err = %v", err)
	}
}

func TestHugeXMLTokensAreRefusedEarly(t *testing.T) {
	huge := strings.Repeat("a", 32<<20)
	for name, raw := range map[string]string{
		"attribute": `<worksheet><sheetData><row x="` + huge + `"/></sheetData></worksheet>`,
		"name":      `<worksheet><` + huge + `/></worksheet>`,
		"text":      `<worksheet>` + huge + `</worksheet>`,
		"comment":   `<worksheet><!--` + huge + `--></worksheet>`,
	} {
		t.Run(name, func(t *testing.T) {
			wb, err := openWorkbook(registrytest.Workbook(registrytest.Sheet{Name: "S", Raw: raw}))
			if err != nil {
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err = wb.rows(context.Background(), "S", nil, func([]cell) error { return nil })
			runtime.ReadMemStats(&after)
			var bad *formatError
			if !errors.As(err, &bad) || !strings.Contains(bad.msg, "XML token") {
				t.Errorf("err = %v", err)
			}
			if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 4 {
				t.Errorf("allocated %d MiB", got)
			}
		})
	}
}

func TestCompanySuffixSpellings(t *testing.T) {
	matches := func(published, query string) bool { return textMatcher(query)(&published) }
	for _, group := range []struct{ published, queries []string }{
		{[]string{"FERROVIAL CORPORACIÓN, S.A.", "Ferrovial Corporación S. A.", "Ferrovial Corporación SA"},
			[]string{"Ferrovial Corporacion SA", "Ferrovial Corporacion S.A.", "Ferrovial Corporacion S. A.", "ferrovial corporacion s a"}},
		{[]string{"BODEGA RIOJANA, S.L.", "Bodega Riojana SL"}, []string{"bodega riojana SL", "bodega riojana S.L.", "bodega riojana S. L."}},
		{[]string{"ENERGÍA EJEMPLO, S.L.U.", "Energía Ejemplo SLU", "Energía Ejemplo S.L. U."}, []string{"energia ejemplo SLU", "energia ejemplo S.L.U.", "energia ejemplo S. L. U."}},
		{[]string{"HOTELES EJEMPLO, S.A.U.", "Hoteles Ejemplo SAU"}, []string{"hoteles ejemplo SAU", "hoteles ejemplo S.A.U."}},
		{[]string{"J. M. GARCÍA, S.A.", "JM García SA"}, []string{"jm garcia sa", "J.M. García, S.A.", "j m garcia SA"}},
		{[]string{"GRUPO A, S.A."}, []string{"grupo a sa", "Grupo A, S.A."}},
	} {
		for _, p := range group.published {
			for _, q := range group.queries {
				if !matches(p, q) {
					t.Errorf("%q does not find %q", q, p)
				}
			}
		}
	}
	for _, tt := range [][2]string{{"BODEGA RIOJANA, S.L.", "bodega SLU"}, {"BODEGA RIOJANA, S.L.", "bodega riojana SA"}, {"HOTELES, S.A.", "hoteles SL"}} {
		if matches(tt[0], tt[1]) {
			t.Errorf("%q finds %q", tt[1], tt[0])
		}
	}

	c, _ := newTestClient(t)
	ctx := context.Background()
	for _, q := range []string{"melia hoteles ejemplo SAU", "melia hoteles ejemplo S.A.U.", "bodega riojana SL", "bodega riojana S. L."} {
		if res, err := c.Footprints(ctx, FootprintsQuery{Query: q, Limit: 10}); err != nil || res.TotalMatched != 1 {
			t.Errorf("footprints %q: %+v, %v", q, res, err)
		}
	}
	for _, q := range []string{"calzados ejemplo SA", "calzados ejemplo S.A."} {
		if res, err := c.Projects(ctx, ProjectsQuery{Query: q, Limit: 10}); err != nil || res.TotalMatched != 1 {
			t.Errorf("projects %q: %+v, %v", q, res, err)
		}
	}
	for _, q := range []string{"energia ejemplo SLU", "energia ejemplo S.L.U.", "calzados ejemplo SA", "industrias ejemplo S.A.U.", "industrias ejemplo SAU", "comercio ejemplo SL"} {
		if res, err := c.Offsets(ctx, OffsetsQuery{Query: q, Limit: 10}); err != nil || res.TotalMatched != 1 {
			t.Errorf("offsets %q: %+v, %v", q, res, err)
		}
	}
}

func TestRecentYearsStayPartial(t *testing.T) {
	years := yearTracker{newest: 2025, last: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)}
	for year, want := range map[int]bool{2022: false, 2023: false, 2024: true, 2025: true} {
		if years.partial(year) != want {
			t.Errorf("partial(%d) = %t", year, !want)
		}
	}
	c, _ := newTestClient(t) // the file is from December 2026
	ctx := context.Background()
	caveat := func(ws []Warning) bool {
		for _, w := range ws {
			if w.Code == "partial_year" && strings.Contains(w.Message, "2024 and later") && strings.Contains(w.Message, "keep growing") {
				return true
			}
		}
		return false
	}
	stats, err := c.Stats(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, y := range stats.Footprints.ByYear {
		if y.Partial != (y.Year >= 2024) {
			t.Errorf("stats = %+v", y)
		}
	}
	if !caveat(stats.Warnings) {
		t.Errorf("stats warnings = %+v", stats.Warnings)
	}
	for asked, want := range map[int]int{0: 2024, 2024: 2024, 2025: 2025, 2023: 2023} {
		res, err := c.Ranking(ctx, RankingQuery{Year: asked, Limit: 5})
		if err != nil || res.Year != want || caveat(res.Warnings) != (want >= 2024) || res.Rows[0].YearPartial != (want >= 2024) {
			t.Errorf("ranking of %d = %+v, %v", asked, res, err)
		}
	}
	// An empty page for a recent year needs the caveat most of all.
	if res, err := c.Footprints(ctx, FootprintsQuery{Query: "bodega", Year: 2024, Limit: 5}); err != nil || res.TotalMatched != 0 || !caveat(res.Warnings) {
		t.Errorf("empty page = %+v, %v", res, err)
	}
}

func TestLeadingZeroIsNotAThousandsGroup(t *testing.T) {
	for in, want := range map[string]float64{"0": 0, "0,123": 0.123, "1.234": 1234, "12.045.591": 12045591, "-1.234,5": -1234.5, "123": 123} {
		if got, ok := parseNumber(cell{cellText, in}); !ok || got != want {
			t.Errorf("%q = %v, %t", in, got, ok)
		}
	}
	for _, in := range []string{"0.123", "-0.123", "00.123", "012.345", "0.123.456", "0.123,5"} {
		if got, ok := parseNumber(cell{cellText, in}); ok {
			t.Errorf("%q = %v", in, got)
		}
	}
	c, srv := newTestClient(t)
	row := registrytest.FootprintRows()[0]
	row[10] = "0.123"
	srv.SetBody(FootprintsPath, registrytest.Footprints(row))
	res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 1})
	if err != nil || res.Rows[0].TotalTCO2e != nil || !codes(res.Warnings)["unreadable_cells"] {
		t.Errorf("result = %+v, %v", res, err)
	}
}

// leaderAndWaiter starts a query with a short deadline and then, while it is in flight,
// one with a long deadline. inFlight reports that the first one holds the request.
func leaderAndWaiter(t *testing.T, c *Client, short time.Duration, inFlight <-chan struct{}, release func()) (leader, waiter error) {
	t.Helper()
	run := func(timeout time.Duration) chan error {
		done := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			_, err := c.Footprints(ctx, FootprintsQuery{Limit: 1})
			done <- err
		}()
		return done
	}
	l := run(short)
	<-inFlight
	w := run(20 * time.Second)
	time.Sleep(50 * time.Millisecond) // lets the waiter join the call
	release()
	return <-l, <-w
}

func TestShortPacerDeadlineDoesNotFailWaiters(t *testing.T) {
	c, srv := newTestClient(t)
	p := newPacer(time.Second)
	p.last = time.Now().Add(500 * time.Millisecond) // the next slot is 1.5 seconds away
	c.httpClient.Transport = &pacedTransport{base: c.transport, pacer: p}
	p.turn <- struct{}{} // holds the leader inside the pacer until the waiter has joined
	inFlight := make(chan struct{})
	go func() {
		for {
			c.cache.mu.Lock()
			n := len(c.cache.inflight)
			c.cache.mu.Unlock()
			if n > 0 {
				close(inFlight)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	leader, waiter := leaderAndWaiter(t, c, time.Second, inFlight, func() { <-p.turn })
	var up *UpstreamError
	if !errors.As(leader, &up) || !strings.Contains(leader.Error(), "crawl delay") {
		t.Errorf("leader: %v", leader)
	}
	if waiter != nil || srv.Hits.Load() != 1 {
		t.Errorf("waiter: %v after %d requests", waiter, srv.Hits.Load())
	}
}

func TestShortRetryDeadlineDoesNotFailWaiters(t *testing.T) {
	c, srv := newTestClient(t)
	inFlight, answer := make(chan struct{}), make(chan struct{})
	srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		if srv.Hits.Load() > 1 {
			return false
		}
		close(inFlight)
		<-answer
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	leader, waiter := leaderAndWaiter(t, c, 4*time.Second, inFlight, func() { close(answer) })
	var up *UpstreamError
	if !errors.As(leader, &up) || up.StatusCode != 503 || up.RetryAfter != "5" {
		t.Errorf("leader: %v", leader)
	}
	if waiter != nil || srv.Hits.Load() != 2 {
		t.Errorf("waiter: %v after %d requests", waiter, srv.Hits.Load())
	}
}

// TestUpstreamFailuresAreStillShared makes sure that only local deadlines are private.
func TestUpstreamFailuresAreStillShared(t *testing.T) {
	c, srv := newTestClient(t)
	inFlight, answer := make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		if once.CompareAndSwap(false, true) {
			close(inFlight)
			<-answer
		}
		w.WriteHeader(http.StatusForbidden)
		return true
	}
	leader, waiter := leaderAndWaiter(t, c, 10*time.Second, inFlight, func() { close(answer) })
	if leader == nil || waiter == nil || srv.Hits.Load() != 1 {
		t.Errorf("leader: %v, waiter: %v, requests: %d", leader, waiter, srv.Hits.Load())
	}
}
