package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registry"
	"github.com/AbrahamCete/huella-carbono-cli/internal/registrytest"
)

type harness struct {
	app            *App
	srv            *registrytest.Server
	stdout, stderr bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{srv: registrytest.New(t)}
	h.app = &App{
		Version: "0.1.0",
		Client:  registry.NewClient(registry.WithBaseURL(h.srv.URL), registry.WithRetryDelay(0)),
		Stdin:   strings.NewReader(""),
		Stdout:  &h.stdout,
		Stderr:  &h.stderr,
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return h.app.Run(context.Background(), args)
}

var dataCommands = [][]string{
	{"footprints", "--query", "melia", "--limit=2"},
	{"company", "A11111111"},
	{"ranking", "--by", "total"},
	{"projects", "--available"},
	{"project", "2015-b005"},
	{"offsets", "--type", "annulment"},
}

func TestDataCommandsJSONAndHuman(t *testing.T) {
	h := newHarness(t)
	for _, args := range dataCommands {
		t.Run(args[0], func(t *testing.T) {
			if code := h.run(args...); code != ExitOK || h.stderr.Len() != 0 {
				t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
			}
			var out struct {
				Warnings []registry.Warning `json:"warnings"`
				Source   registry.Source    `json:"source"`
			}
			if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || out.Source.Provider != registry.AttributionText || out.Warnings == nil {
				t.Fatalf("output = %s, %v", h.stdout.String(), err)
			}
			if code := h.run(append(args, "--human")...); code != ExitOK {
				t.Fatalf("human exit=%d stderr=%s", code, h.stderr.String())
			}
			assertFooter(t, h.stdout.String())
		})
	}
}

func assertFooter(t *testing.T, human string) {
	t.Helper()
	for _, want := range []string{"Source: " + registry.AttributionText, registry.LegalNoticeURL, "File updated: 2026-12-04T09:26:22Z", "loopback override active"} {
		if !strings.Contains(human, want) {
			t.Fatalf("output lacks %q:\n%s", want, human)
		}
	}
}

func TestStatsCommand(t *testing.T) {
	h := newHarness(t)
	if code := h.run("stats", "--dataset", "all"); code != ExitOK {
		t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
	}
	var out registry.StatsResult
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || out.Footprints == nil || len(out.Projects) != 3 || len(out.Offsets) != 4 || len(out.Sources) != 3 {
		t.Fatalf("output = %s, %v", h.stdout.String(), err)
	}
	h.run("stats", "--dataset", "all", "--human")
	human := h.stdout.String()
	assertFooter(t, human)
	for _, want := range []string{"2025  1  (partial)", "Movements compensation: 2  82 t", "Projects withdrawn: 1  area=4.29 ha  available=N/A t", "TOTAL ABS. PREVISTAS (t CO2): 12045591"} {
		if !strings.Contains(human, want) {
			t.Errorf("output lacks %q:\n%s", want, human)
		}
	}
	if strings.Count(human, "Source: ") != 3 {
		t.Errorf("each file needs its own source line:\n%s", human)
	}
}

func TestEveryFilterReachesTheQuery(t *testing.T) {
	h := newHarness(t)
	for _, tt := range []struct {
		args string
		want string
	}{
		{"footprints --nif A11111111 --year 2013", `"code": "2014-a005"`},
		{"footprints --ccaa rioja --sector C --seal compenso --size pequena --verified no", `"total_matched": 1,`},
		{"footprints --year 2024 --limit 1 --offset 2", `"code": "2024-a202"`},
		{"ranking --year 2013 --by scope3 --ccaa baleares --sector I --size gran-empresa --limit 1", `"value_tco2e": 38093`},
		{"projects --query monte --status under_review --province alicante --ccaa valencia --available --transferable", `"total_matched": 1,`},
		{"projects --available=false --limit 1 --offset 1", `"code": "2024-b110"`},
		{"offsets --type compensation --query energia --nif B55555555 --project 2024-b110 --year 2026 --footprint-year 2024", `"total_matched": 1,`},
		{"stats --dataset projects", `"status": "under_review"`},
	} {
		if code := h.run(strings.Fields(tt.args)...); code != ExitOK || !strings.Contains(h.stdout.String(), tt.want) {
			t.Errorf("%s: exit=%d, lacks %s:\n%s%s", tt.args, code, tt.want, h.stdout.String(), h.stderr.String())
		}
	}
}

func TestMissingValuesAreNullOrNotAvailable(t *testing.T) {
	h := newHarness(t)
	h.run("footprints", "--query", "sin total")
	if out := h.stdout.String(); !strings.Contains(out, `"total_tco2e": null`) || strings.Contains(out, `"total_tco2e": 0`) {
		t.Errorf("JSON output = %s", out)
	}
	h.run("footprints", "--query", "sin total", "--human")
	if out := h.stdout.String(); !strings.Contains(out, "total=N/A t") {
		t.Errorf("human output = %s", out)
	}
	h.run("footprints", "--query", "oficina cero", "--human")
	if out := h.stdout.String(); !strings.Contains(out, "total=0 t") {
		t.Errorf("a real zero is lost: %s", out)
	}
}

func TestUpstreamTextIsMadeSafe(t *testing.T) {
	h := newHarness(t)
	row := registrytest.FootprintRows()[0]
	row[1] = "a\u0085\u202eb\nc"
	h.srv.SetBody(registrytest.FootprintsPath, registrytest.Footprints(row))
	h.run("footprints")
	if out := h.stdout.String(); strings.ContainsAny(out, "\u0085\u202e") || !strings.Contains(out, `\u202e`) {
		t.Errorf("JSON output = %q", out)
	}
	h.run("footprints", "--human")
	if out := h.stdout.String(); strings.ContainsAny(out, "\u0085\u202e") || !strings.Contains(out, "| ab c |") {
		t.Errorf("human output = %q", out)
	}
}

func TestInvalidInputExitsTwoWithoutIO(t *testing.T) {
	h := newHarness(t)
	for name, args := range map[string][]string{
		"unknown command":      {"trips"},
		"unknown flag":         {"footprints", "--all"},
		"positional":           {"footprints", "melia"},
		"positional after --":  {"footprints", "--", "melia"},
		"company without NIF":  {"company"},
		"two NIFs":             {"company", "A11111111", "B22222222"},
		"bad NIF":              {"company", "hello"},
		"BiDi NIF":             {"company", "A1111\u202e1111"},
		"project without code": {"project"},
		"bad project code":     {"project", "../2015-b005"},
		"repeated value flag":  {"footprints", "--year", "2024", "--year", "2024"},
		"repeated alias":       {"footprints", "--year", "2024", "-year=2024"},
		"repeated bool flag":   {"version", "--human", "--human=false"},
		"bad bool":             {"projects", "--available=maybe"},
		"flag without value":   {"footprints", "--query"},
		"flag eats flag":       {"footprints", "--query", "--human"},
		"empty value":          {"footprints", "--query", ""},
		"invisible value":      {"footprints", "--query", "\u200b"},
		"empty-folding value":  {"footprints", "--query", "\u0301"},
		"punctuation only":     {"footprints", "--query", "..."},
		"BiDi value":           {"footprints", "--query", "a\u202eb"},
		"control value":        {"footprints", "--query", "a\x07b"},
		"invalid UTF-8":        {"footprints", "--query", "a\xff"},
		"long value":           {"footprints", "--query", strings.Repeat("a", 101)},
		"zero limit":           {"footprints", "--limit", "0"},
		"large limit":          {"footprints", "--limit", "501"},
		"padded limit":         {"footprints", "--limit", "010"},
		"overflowing limit":    {"footprints", "--limit", "99999999999999999999"},
		"negative offset":      {"footprints", "--offset=-1"},
		"zero year":            {"footprints", "--year", "0"},
		"short year":           {"offsets", "--footprint-year", "24"},
		"unknown CCAA":         {"footprints", "--ccaa", "Atlantis"},
		"unknown province":     {"projects", "--province", "Lisboa"},
		"unknown sector":       {"footprints", "--sector", "Z"},
		"unknown seal":         {"footprints", "--seal", "gold"},
		"unknown metric":       {"ranking", "--by", "money"},
		"offset on ranking":    {"ranking", "--offset", "5"},
		"unknown dataset":      {"stats", "--dataset", "DATOS"},
		"zero timeout":         {"footprints", "--timeout", "0s"},
		"bad timeout":          {"footprints", "--timeout", "soon"},
		"mcp arguments":        {"mcp", "--human"},
		"help topic":           {"help", "trips"},
		"help with two topics": {"help", "stats", "projects"},
		"version argument":     {"version", "x"},
		"subcommand --help":    {"stats", "--help"},
	} {
		if code := h.run(args...); code != ExitUsage || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), "rror") {
			t.Errorf("%s: exit=%d stdout=%q stderr=%q", name, code, h.stdout.String(), h.stderr.String())
		}
	}
	if n := h.srv.Hits.Load(); n != 0 {
		t.Fatalf("invalid input made %d requests", n)
	}
}

func TestExitCodes(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header string
		exit   int
		code   string
	}{
		{"missing file", 404, "", ExitUpstream, "upstream_error"},
		{"rate limited", 429, "3", ExitUpstream, "rate_limited"},
		{"blocked", 403, "", ExitUpstream, "rate_limited"},
		{"server error", 500, "", ExitUpstream, "upstream_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
				if tt.header != "" {
					w.Header().Set("Retry-After", tt.header)
				}
				w.WriteHeader(tt.status)
				return true
			}
			if code := h.run("projects"); code != tt.exit {
				t.Fatalf("exit = %d", code)
			}
			var env cliErrorEnvelope
			if err := json.Unmarshal(h.stderr.Bytes(), &env); err != nil || env.Error.Code != tt.code || env.Error.RetryAfter != tt.header {
				t.Fatalf("stderr = %s", h.stderr.String())
			}
			h.run("projects", "--human")
			if !strings.HasPrefix(h.stderr.String(), "Error: ") {
				t.Fatalf("human stderr = %s", h.stderr.String())
			}
		})
	}
}

func TestNotFoundExitsThree(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"company", "Z99999999"}, {"project", "2099-b001"}} {
		if code := h.run(args...); code != ExitNotFound || !strings.Contains(h.stderr.String(), `"not_found"`) || h.stdout.Len() != 0 {
			t.Errorf("%v: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
}

func TestTimeoutFlag(t *testing.T) {
	h := newHarness(t)
	h.srv.Before = func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return true }
	if code := h.run("footprints", "--timeout", "50ms"); code != ExitUpstream || !strings.Contains(h.stderr.String(), `"timeout"`) {
		t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
	}
}

func TestSecretsInArgumentsAreNotEchoed(t *testing.T) {
	h := newHarness(t)
	const secret = "Bear\u202eer secret123"
	for _, args := range [][]string{{secret}, {"help", secret}, {"stats", "--" + secret}, {"stats", "--" + secret + "=x"}, {"stats", "--timeout", "Bearer secret123"}, {"company", secret}} {
		if code := h.run(args...); code != ExitUsage || strings.Contains(h.stderr.String(), "secret123") {
			t.Errorf("%q: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
}

func TestHelpCoversEveryCommand(t *testing.T) {
	h := newHarness(t)
	if h.run() != ExitOK || h.run("--help") != ExitOK {
		t.Fatal("general help failed")
	}
	usage := h.stdout.String()
	for _, cmd := range []string{"footprints", "company", "ranking", "projects", "project", "offsets", "stats", "mcp", "version", "help"} {
		if !strings.Contains(usage, "\n  "+cmd) {
			t.Errorf("usage does not list %s", cmd)
		}
		if code := h.run("help", cmd); code != ExitOK || !strings.HasPrefix(h.stdout.String(), "Usage: huella-carbono "+cmd) {
			t.Errorf("help %s: exit=%d %s", cmd, code, h.stdout.String())
		}
	}
	if !strings.Contains(usage, registry.LegalNoticeURL) || !strings.Contains(usage, registry.AttributionText) {
		t.Error("usage lacks the source")
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	h.run("version")
	var v map[string]string
	if err := json.Unmarshal(h.stdout.Bytes(), &v); err != nil || v["version"] != "0.1.0" || v["name"] != "huella-carbono-cli" {
		t.Fatalf("version = %s", h.stdout.String())
	}
	if h.run("--version", "--human"); h.stdout.String() != "huella-carbono-cli 0.1.0\n" {
		t.Fatalf("version = %q", h.stdout.String())
	}
}

func TestMCPWiring(t *testing.T) {
	h := newHarness(t)
	if code := h.run("mcp"); code != ExitUpstream {
		t.Fatalf("missing runner: exit=%d", code)
	}
	for _, tt := range []struct {
		err  error
		code int
	}{{nil, ExitOK}, {io.ErrClosedPipe, ExitUpstream}} {
		h.app.RunMCP = func(_ context.Context, c *registry.Client, _ io.Reader, _ io.Writer) error {
			if c != h.app.Client {
				t.Error("wrong client")
			}
			return tt.err
		}
		if code := h.run("mcp"); code != tt.code {
			t.Errorf("runner error %v: exit=%d", tt.err, code)
		}
	}
}

func TestEffectiveHumanFlag(t *testing.T) {
	for args, want := range map[string]bool{"": false, "--human": true, "-human": true, "--human=false": false, "--human=1": true, "-- --human": false} {
		if got := EffectiveHumanFlag(strings.Fields(args)); got != want {
			t.Errorf("%q = %v", args, got)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestOutputFailureExitsOne(t *testing.T) {
	h := newHarness(t)
	h.app.Stdout = failingWriter{}
	for _, args := range append(dataCommands, []string{"version"}, []string{"help"}) {
		if code := h.run(args...); code != ExitUpstream || h.stderr.Len() == 0 {
			t.Errorf("%v: exit=%d", args, code)
		}
	}
}

func TestBlockedWritersRespectContext(t *testing.T) {
	r, w := io.Pipe() // nobody reads
	defer r.Close()
	h := newHarness(t)
	h.app.Stdout, h.app.Stderr = w, w
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	done := make(chan int, 1)
	go func() { done <- h.app.Run(ctx, []string{"help"}) }()
	select {
	case code := <-done:
		if code != ExitUpstream {
			t.Fatalf("exit = %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked output ignores cancellation")
	}
}

func TestRankingExplainsThatRecentYearsStillGrow(t *testing.T) {
	h := newHarness(t)
	if code := h.run("help", "ranking"); code != ExitOK || strings.Contains(h.stdout.String(), "complete year") || !strings.Contains(h.stdout.String(), "keep arriving") {
		t.Errorf("exit=%d help = %s", code, h.stdout.String())
	}
	if code := h.run("ranking", "--human"); code != ExitOK || !strings.Contains(h.stdout.String(), "Largest footprints of 2024") || !strings.Contains(h.stdout.String(), "Footprints for 2024 and later are still being registered") {
		t.Errorf("exit=%d output = %s", code, h.stdout.String())
	}
}
