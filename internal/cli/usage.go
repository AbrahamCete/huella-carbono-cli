package cli

import (
	"strings"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registry"
)

const usageText = `huella-carbono - Spain's carbon footprint registry: CLI and read-only stdio MCP server

Usage:
  huella-carbono <command> [flags]

Commands:
  footprints         Search registered carbon footprints
  company <nif>      Footprint history of one organization
  ranking            Largest registered footprints of a year
  projects           Search CO2 absorption projects
  project <code>     Show one absorption project
  offsets            Search compensations, cancellations, transfers, and annulments
  stats              Counts and published totals of the registry
  mcp                Run the read-only JSON-RPC 2.0 MCP server over stdio
  version            Print the CLI version
  help [command]     Show general or per-command help

Common flags:
  --human            Terminal-safe text with a Source footer (default: JSON)
  --timeout <dur>    Deadline for the whole command (default: 90s)
  --limit <n>        Rows per page, 1..500 (default: 50; ranking: 10)
  --offset <n>       Matching rows to skip (default: 0)

Environment:
  HUELLA_BASE_URL    Loopback-only override for testing (http://localhost:<port>,
                     127.0.0.1, or [::1]); blank or other values fail with exit code 2.

Source:
  ` + registry.AttributionText + `
  ` + registry.LegalNoticeURL + `

Exit codes:
  0  Success
  1  Upstream, network, rate-limit (403/429), malformed response, or output error
  2  Invalid arguments or invalid HUELLA_BASE_URL
  3  The registry has no such company or project
`

const pagingHelp = "  --limit <n>            Rows per page, 1..500 (default 50)\n" +
	"  --offset <n>           Matching rows to skip (default 0)\n"

const commonHelp = "  --human                Text output instead of JSON\n" +
	"  --timeout <dur>        Deadline for the whole command (default 90s)\n"

const sectorHelp = "  --sector <text>        CNAE section letter (A to U) or words of its Spanish name\n"

const ccaaHelp = "  --ccaa <name>          Autonomous community; accents and word order are ignored\n"

var sizeHelp = "  --size <size>          " + strings.Join(registry.Sizes[:5], ", ") + ",\n" +
	"                         " + strings.Join(registry.Sizes[5:], ", ") + "\n"

var commandHelp = map[string]string{
	"footprints": "Usage: huella-carbono footprints [filters]\n" +
		"Search registered carbon footprints. All filters must match.\n\n" +
		"  --query <text>         Words of the organization name (case and accents are ignored)\n" +
		"  --nif <nif>            Exact Spanish tax ID\n" +
		"  --year <yyyy>          Year of the footprint, not of the registration\n" +
		ccaaHelp + sectorHelp +
		"  --seal <seal>          Exact seal: " + strings.Join(registry.Seals[:3], ", ") + ",\n" +
		"                         " + registry.Seals[3] + "; or any seal that\n" +
		"                         includes " + registry.SealAnyReduced + " or " + registry.SealAnyOffset + "\n" +
		sizeHelp +
		"  --verified <yes|no>    Verified by a third party\n" +
		pagingHelp + commonHelp,
	"company": "Usage: huella-carbono company <nif>\n" +
		"Every registered footprint of one organization, sorted by year.\n" +
		"Exit code 3 means that the registry has no footprint for that NIF.\n\n" + commonHelp,
	"ranking": "Usage: huella-carbono ranking [--year <yyyy>] [--by <value>] [filters]\n" +
		"Largest registered footprints of one year. Footprints without the value are excluded\n" +
		"and counted. The registry is not an inventory of all emitters.\n\n" +
		"  --year <yyyy>          Year of the footprint (default: the newest year with many\n" +
		"                         registrations). Registrations for the last two or three years\n" +
		"                         keep arriving, so their rankings can still change.\n" +
		"  --by <value>           " + strings.Join(registry.RankingMetrics, ", ") + " (default total)\n" +
		ccaaHelp + sectorHelp + sizeHelp +
		"  --limit <n>            Positions, 1..500 (default 10)\n" + commonHelp,
	"projects": "Usage: huella-carbono projects [filters]\n" +
		"Search CO2 absorption projects. Published contact details are never returned.\n\n" +
		"  --query <text>         Words of the name, municipality, promoter, or code\n" +
		"  --status <status>      " + strings.Join(registry.Statuses, ", ") + " (default: all)\n" +
		"  --province <name>      Province; accents and word order are ignored\n" + ccaaHelp +
		"  --available            Only projects with available absorption units\n" +
		"  --transferable         Only projects that offer units to third parties\n" +
		pagingHelp + commonHelp,
	"project": "Usage: huella-carbono project <code>\n" +
		"Show one absorption project, such as 2015-b005, whatever its status.\n" +
		"Exit code 3 means that the registry has no such project.\n\n" + commonHelp,
	"offsets": "Usage: huella-carbono offsets [filters]\n" +
		"Search the movements of absorption units.\n\n" +
		"  --type <type>          " + strings.Join(registry.MovementTypes, ", ") + " (default: all)\n" +
		"  --query <text>         Words of the organization, recipient, or project name\n" +
		"  --nif <nif>            Exact tax ID (only compensations publish it)\n" +
		"  --project <code>       Project code, such as 2015-b005\n" +
		"  --year <yyyy>          Year of the movement date\n" +
		"  --footprint-year <yyyy> Year of the offset footprint (only compensations have it)\n" +
		pagingHelp + commonHelp,
	"stats": "Usage: huella-carbono stats [--dataset <name>]\n" +
		"Counts by year, seal, size, community, and sector, and the totals that MITECO states.\n\n" +
		"  --dataset <name>       " + strings.Join(registry.Datasets, ", ") + "\n" +
		"                         (default footprints). 'all' reads three files and takes at\n" +
		"                         least 20 seconds, because MITECO asks for 10 seconds between\n" +
		"                         requests.\n" + commonHelp,
	"mcp":     "Usage: huella-carbono mcp\nRun the read-only JSON-RPC 2.0 MCP server over stdin/stdout (one JSON message per line).\n",
	"version": "Usage: huella-carbono version [--human]\nPrint the CLI version.\n",
	"help":    "Usage: huella-carbono help [command]\nShow general help or the help of one command.\n",
}
