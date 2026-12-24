# huella-carbono-cli

Command line tool and read-only MCP server for Spain's national registry of carbon
footprints, offsets, and CO2 absorption projects, which the environment ministry (MITECO)
publishes as [three Excel workbooks](https://www.miteco.gob.es/es/cambio-climatico/temas/registro-huella.html).

It has no dependencies outside the Go standard library, needs no API key, and never
writes to disk.

## Install

```bash
CGO_ENABLED=0 go build -o huella-carbono ./cmd/huella-carbono   # Go 1.24 or later
```

Releases provide archives for Linux, macOS, and Windows (`amd64` and `arm64`) with
`checksums.txt`.

## Usage

```bash
# Find an organization, then read its whole history
huella-carbono footprints --query "melia hotels"
huella-carbono company A78304516 --human

# Filter footprints
huella-carbono footprints --year 2023 --ccaa "La Rioja" --sector C --verified yes

# Largest registered footprints
huella-carbono ranking --year 2023 --by scope12 --sector hosteleria

# Absorption projects that offer available units to third parties
huella-carbono projects --province "A Coruña" --available --transferable
huella-carbono project 2015-b005

# Offsets, cancellations, transfers, and annulments
huella-carbono offsets --type compensation --nif B67725895
huella-carbono offsets --project 2024-b110 --year 2026

# Counts and the totals that MITECO states
huella-carbono stats --dataset all
```

Output is JSON. Add `--human` for text. Run `huella-carbono help <command>` for every flag.

| Flag | Meaning |
| --- | --- |
| `--limit`, `--offset` | Page of matching rows (default 50, maximum 500). `next_offset` gives the next page. `ranking` has only `--limit` (default 10). |
| `--timeout` | Deadline for the whole command (default `90s`) |
| `--human` | Text output with a `Source:` footer |

| Exit code | Meaning |
| --- | --- |
| `0` | Success, including a search without matches |
| `1` | Upstream, network, rate limit (`403`/`429`), malformed workbook, or output error |
| `2` | Invalid arguments or invalid `HUELLA_BASE_URL` |
| `3` | The registry has no such company or project |

Text filters ignore case and accents, and `SA`, `S.A.`, and `S. A.` are equivalent. Place names work in every usual form: `Balears,
Illes` (as published), `Illes Balears`, and `Baleares` are the same filter. Output keeps
the published labels.

## Read the data correctly

Every response has a `warnings` array with the caveats that apply to it:

- **Not an inventory.** The registry covers only the organizations and years that were
  registered. A ranking is a ranking of registered footprints, not of all emitters.
- **Recent years are partial.** Organizations register a footprint during the years that
  follow it. In the file of December 2026, 68 % of the footprints for 2024 had been
  registered in 2026. Years within two years of the file date have `year_partial: true`
  (`partial` in `stats`) and a `partial_year` warning, so a lower count is not a fall.
  `ranking` skips only the newest year by default: it uses 2024 in that file, with the
  warning. Older years can still receive some registrations.
- **Missing values are `null`, never `0`.** About 1,700 footprints have no published total.
  A published `0` stays `0`.
- **Scope 3 overlaps.** The scope 3 emissions of one organization can be the scope 1
  emissions of another, so do not add footprints up.
- **Movement types do not add up either.** Annulments undo other movements.
  `totals_by_type` keeps the types apart.
- **Fractions.** `compensated_fraction` is `0.52` for 52 %. A few published values exceed 1.
- **NIFs are published with typing errors.** Searches ignore spaces, tabs, and hyphens, and
  do not check the control character.

### Personal data

The project workbook has a column with names, phone numbers, and e-mail addresses
(`Datos de contacto`). The parser never reads that column into a result, and there is no
option to show it. Promoters and organizations are part of the official record and are
returned as published; some of them are individuals.

## MCP server

`huella-carbono mcp` serves newline-delimited JSON-RPC 2.0 over stdio.

```json
{ "mcpServers": { "huella-carbono": { "command": "huella-carbono", "args": ["mcp"] } } }
```

| Tool | Command |
| --- | --- |
| `huella_search_footprints` | `footprints` |
| `huella_company_history` | `company` |
| `huella_search_projects` | `projects` |
| `huella_search_offsets` | `offsets` |

All tools are read-only and take the same arguments as the commands, with `_` instead of
`-`. Frames are limited to 2 MiB in both directions. Input also has to fit in a 1 MiB
queue, so the largest request that the server accepts is slightly under 1 MiB.

## Network behaviour

- Only `GET` requests to one origin, with an honest `User-Agent`. Redirects must keep the
  same origin and path.
- MITECO's `robots.txt` asks for 10 seconds between requests. All requests of a process
  share that delay, including retries, redirects, and revalidations. It cannot be turned
  off. Separate processes cannot coordinate, because nothing is written to disk: use the
  MCP server, or space out your commands, for repeated queries.
- One retry, only after HTTP `503`, and only if `Retry-After` is absent or at most five
  seconds. Nothing else is retried.
- Workbooks stay in memory for 30 minutes (at most 6 files and 32 MiB). After that they are
  revalidated with a conditional request, which MITECO answers with HTTP `304`.
  `source.cached` shows when a response made no request.
- The footprint workbook is a 23 MB download. Sheets are found by name and read as a
  stream, with limits of 28 MiB compressed, 256 ZIP entries, 64 MiB per sheet, 16 MiB of
  shared strings, 32 KiB per cell, and 8 MiB of text per result.
- `HUELLA_BASE_URL` replaces the origin for tests. It accepts only loopback addresses;
  blank or other values stop the program with exit code `2`.

## Development

```bash
gofmt -l .
go vet ./...
go test -race -cover -count=1 ./...
HUELLA_LIVE=1 go test -v -count=1 -run TestLive ./...   # downloads the three files once
```

## Licences

The code is under the [MIT licence](LICENSE).

Data source: **Ministerio para la Transición Ecológica y el Reto Demográfico (MITECO — OECC)**.
The [MITECO legal notice](https://www.miteco.gob.es/es/atencion-al-ciudadano/aviso-legal.html)
allows reuse without express authorization if the source is cited, except for third-party
intellectual property. Cite the date of the file too (`source.last_modified`). This is not
an official MITECO product. See also the
[notice in Spanish](docs/reforma-digital-README.md).
