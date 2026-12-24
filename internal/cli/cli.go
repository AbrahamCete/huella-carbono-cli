// Package cli implements the huella-carbono command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registry"
	"github.com/AbrahamCete/huella-carbono-cli/internal/safe"
)

// App encapsulates CLI dependencies for testable execution.
type App struct {
	Version string
	Client  *registry.Client
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	RunMCP  func(ctx context.Context, client *registry.Client, in io.Reader, out io.Writer) error
}

// Run executes the CLI command and returns a stable exit code (0/1/2/3).
func (a *App) Run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.writeText(ctx, false, usageText)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "-h", "--help":
		if len(rest) > 0 {
			return a.usageError(ctx, EffectiveHumanFlag(rest), "unexpected argument for "+cmd)
		}
		return a.writeText(ctx, false, usageText)
	case "help":
		return a.runHelp(ctx, rest)
	case "version", "--version":
		return a.runVersion(ctx, rest)
	case "mcp":
		return a.runMCP(ctx, rest)
	case "footprints":
		return a.runFootprints(ctx, rest)
	case "company":
		return a.runCompany(ctx, rest)
	case "ranking":
		return a.runRanking(ctx, rest)
	case "projects":
		return a.runProjects(ctx, rest)
	case "project":
		return a.runProject(ctx, rest)
	case "offsets":
		return a.runOffsets(ctx, rest)
	case "stats":
		return a.runStats(ctx, rest)
	}
	return a.usageError(ctx, EffectiveHumanFlag(args), fmt.Sprintf("unknown command %s (run 'huella-carbono help' for usage)", safe.QuoteInput(cmd)))
}

func (a *App) usageError(ctx context.Context, human bool, msg string) int {
	return writeError(ctx, a.Stderr, human, &registry.ValidationError{Message: msg})
}

func (a *App) writeText(ctx context.Context, human bool, text string) int {
	if err := writeBytesContext(ctx, a.Stdout, []byte(text)); err != nil {
		return writeError(ctx, a.Stderr, human, err)
	}
	return ExitOK
}

func (a *App) runHelp(ctx context.Context, args []string) int {
	switch {
	case len(args) == 0:
		return a.writeText(ctx, false, usageText)
	case len(args) > 1:
		return a.usageError(ctx, EffectiveHumanFlag(args), "help accepts at most one command name")
	}
	text, ok := commandHelp[args[0]]
	if !ok {
		return a.usageError(ctx, EffectiveHumanFlag(args), "unknown help topic "+safe.QuoteInput(args[0]))
	}
	return a.writeText(ctx, false, text)
}

func (a *App) runVersion(ctx context.Context, args []string) int {
	c := newCommand("version", args)
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	if c.human {
		return a.writeText(ctx, true, "huella-carbono-cli "+safe.SanitizeText(a.Version)+"\n")
	}
	if err := writeJSON(ctx, a.Stdout, map[string]string{"name": "huella-carbono-cli", "version": a.Version}); err != nil {
		return writeError(ctx, a.Stderr, false, err)
	}
	return ExitOK
}

func (a *App) runMCP(ctx context.Context, args []string) int {
	if len(args) > 0 {
		return a.usageError(ctx, EffectiveHumanFlag(args), "mcp does not accept arguments")
	}
	if a.RunMCP == nil {
		return writeError(ctx, a.Stderr, false, errors.New("MCP server runner is not configured"))
	}
	if err := a.RunMCP(ctx, a.Client, a.Stdin, a.Stdout); err != nil {
		return writeError(ctx, a.Stderr, false, err)
	}
	return ExitOK
}

// command declares the flags of one subcommand once and parses them strictly.
type command struct {
	fs        *flag.FlagSet
	boolFlags map[string]bool
	valFlags  map[string]bool
	ints      []intFlag
	human     bool
	timeout   time.Duration
	operand   string // name of the required positional argument, or ""
	argument  string
}

type intFlag struct {
	name string
	raw  string
	dst  *int
}

// newCommand registers --human. The flag starts at its effective value so that parse
// errors already use the requested output mode.
func newCommand(name string, args []string) *command {
	c := &command{fs: flag.NewFlagSet(name, flag.ContinueOnError), boolFlags: map[string]bool{}, valFlags: map[string]bool{}}
	c.fs.SetOutput(io.Discard)
	c.boolean(&c.human, "human")
	c.human = EffectiveHumanFlag(args)
	return c
}

// newQuery is newCommand for commands that use the network, which have --timeout.
func newQuery(name string, args []string) *command {
	c := newCommand(name, args)
	c.fs.DurationVar(&c.timeout, "timeout", registry.DefaultTimeout, "")
	c.allow("timeout")
	return c
}

func (c *command) allow(name string) {
	c.valFlags["--"+name], c.valFlags["-"+name] = true, true
}

func (c *command) boolean(dst *bool, name string) {
	c.fs.BoolVar(dst, name, false, "")
	c.boolFlags["--"+name], c.boolFlags["-"+name] = true, true
}

func (c *command) text(dst *string, name string) {
	c.fs.StringVar(dst, name, "", "")
	c.allow(name)
}

// integer registers a strict base-10 integer. dst keeps its value if the flag is absent.
func (c *command) integer(dst *int, name string) {
	c.ints = append(c.ints, intFlag{name: name, dst: dst})
	c.fs.Func(name, "", func(raw string) error {
		for i := range c.ints {
			if c.ints[i].name == name {
				c.ints[i].raw = raw
			}
		}
		return nil
	})
	c.allow(name)
}

// paging registers --limit and --offset.
func (c *command) paging(limit, offset *int) {
	*limit = registry.DefaultLimit
	c.integer(limit, "limit")
	c.integer(offset, "offset")
}

func (c *command) parse(args []string) error {
	pos, err := parseFlags(c.fs, args, c.boolFlags, c.valFlags)
	if err != nil {
		return err
	}
	switch {
	case c.operand == "" && len(pos) > 0:
		return &registry.ValidationError{Message: fmt.Sprintf("%s does not accept positional arguments (run 'huella-carbono help %s')", c.fs.Name(), c.fs.Name())}
	case c.operand != "" && len(pos) != 1:
		return &registry.ValidationError{Message: fmt.Sprintf("%s requires exactly one %s (run 'huella-carbono help %s')", c.fs.Name(), c.operand, c.fs.Name())}
	case c.operand != "":
		c.argument = pos[0]
	}
	if c.valFlags["--timeout"] && c.timeout <= 0 {
		return &registry.ValidationError{Message: "--timeout must be greater than 0"}
	}
	for _, f := range c.ints {
		if f.raw == "" {
			continue
		}
		if *f.dst, err = parseStrictBase10Int(f.raw, f.name); err != nil {
			return err
		}
		if *f.dst == 0 && strings.HasSuffix(f.name, "year") {
			return &registry.ValidationError{Message: fmt.Sprintf("--%s must be a year such as 2024", f.name)}
		}
	}
	return nil
}

// runQuery fetches a result within the command timeout and writes it as JSON or text.
func runQuery[T any](ctx context.Context, a *App, c *command, fetch func(context.Context) (T, error), render func(*humanWriter, T)) int {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res, err := fetch(reqCtx)
	if err == nil {
		if c.human {
			var h humanWriter
			render(&h, res)
			err = writeBytesContext(reqCtx, a.Stdout, h.buf.Bytes())
		} else {
			err = writeJSON(reqCtx, a.Stdout, res)
		}
	}
	if err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return ExitOK
}

func (a *App) runFootprints(ctx context.Context, args []string) int {
	var q registry.FootprintsQuery
	c := newQuery("footprints", args)
	c.paging(&q.Limit, &q.Offset)
	c.text(&q.Query, "query")
	c.text(&q.NIF, "nif")
	c.integer(&q.Year, "year")
	c.text(&q.CCAA, "ccaa")
	c.text(&q.Sector, "sector")
	c.text(&q.Seal, "seal")
	c.text(&q.Size, "size")
	c.text(&q.Verified, "verified")
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.FootprintsResult, error) { return a.Client.Footprints(ctx, q) }, renderFootprints)
}

func (a *App) runCompany(ctx context.Context, args []string) int {
	c := newQuery("company", args)
	c.operand = "NIF"
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.CompanyResult, error) { return a.Client.Company(ctx, c.argument) }, renderCompany)
}

func (a *App) runRanking(ctx context.Context, args []string) int {
	q := registry.RankingQuery{Limit: registry.DefaultRankingLimit}
	c := newQuery("ranking", args)
	c.integer(&q.Year, "year")
	c.integer(&q.Limit, "limit")
	c.text(&q.By, "by")
	c.text(&q.CCAA, "ccaa")
	c.text(&q.Sector, "sector")
	c.text(&q.Size, "size")
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.RankingResult, error) { return a.Client.Ranking(ctx, q) }, renderRanking)
}

func (a *App) runProjects(ctx context.Context, args []string) int {
	var q registry.ProjectsQuery
	c := newQuery("projects", args)
	c.paging(&q.Limit, &q.Offset)
	c.text(&q.Query, "query")
	c.text(&q.Status, "status")
	c.text(&q.Province, "province")
	c.text(&q.CCAA, "ccaa")
	c.boolean(&q.Available, "available")
	c.boolean(&q.Transferable, "transferable")
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.ProjectsResult, error) { return a.Client.Projects(ctx, q) }, renderProjects)
}

func (a *App) runProject(ctx context.Context, args []string) int {
	c := newQuery("project", args)
	c.operand = "project code"
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.ProjectResult, error) { return a.Client.Project(ctx, c.argument) }, renderProject)
}

func (a *App) runOffsets(ctx context.Context, args []string) int {
	var q registry.OffsetsQuery
	c := newQuery("offsets", args)
	c.paging(&q.Limit, &q.Offset)
	c.text(&q.Type, "type")
	c.text(&q.Query, "query")
	c.text(&q.NIF, "nif")
	c.text(&q.Project, "project")
	c.integer(&q.Year, "year")
	c.integer(&q.FootprintYear, "footprint-year")
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.OffsetsResult, error) { return a.Client.Offsets(ctx, q) }, renderOffsets)
}

func (a *App) runStats(ctx context.Context, args []string) int {
	var dataset string
	c := newQuery("stats", args)
	c.text(&dataset, "dataset")
	if err := c.parse(args); err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*registry.StatsResult, error) { return a.Client.Stats(ctx, dataset) }, renderStats)
}
