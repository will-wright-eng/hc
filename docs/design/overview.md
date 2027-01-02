# hc — Hot/Cold Codebase Analysis Tool

## Purpose

`hc` is a command-line tool that classifies files in a git repository by churn (how often they change) and complexity (how large/complex they are). The primary output is the hotspot matrix — a ranked, quadrant-classified view that answers: *which files are both complex and frequently changing?*

This is based on Adam Tornhill's churn × complexity methodology, designed as a lightweight, tunable alternative to full-featured platforms like CodeScene.

---

## CLI Interface

```text
hc [path]                             # sugar for `hc analyze [path]`
hc analyze [path]                     # hotspot matrix (default: current directory)
hc analyze --since "6 months"         # restrict churn window
hc analyze --output json|csv|table    # output format (default: table)
hc analyze --json                     # shorthand for --output json
hc analyze --exclude '<glob>'         # repeatable; .hcignore file also honored
hc analyze --no-decay                 # raw commit counts (decay on by default)
hc analyze --no-min-age               # disable the 14-day file age floor
hc analyze --files-from FILE|-        # restrict output to listed paths (PR projection)
hc analyze --no-coupling              # omit change coupling pairs from the JSON envelope (on by default)

hc md report [--input FILE] [--output FILE | --upsert FILE] [--collapsible]
hc md ignore                          # emit LLM prompt for .hcignore generation
hc annotate [--input FILE] [--anchor-lines TSV] [--quadrant Q ...]
```

### Framework

urfave/cli v3 — declarative struct-based CLI with zero external dependencies. See [CLI Framework Analysis](../info/003-cli-framework-analysis.md) for rationale.

---

## Data Model

### Core Types

One type, `hotspot.Report`, is both the in-memory result and the JSON contract. Every renderer takes it.

```go
type Report struct {
    SchemaVersion string
    GeneratedAt   time.Time
    RepoRoot      string
    AnalyzedPath  string
    Options       Settings
    Thresholds    Thresholds
    Files         []File
    Coupling      *Coupling // nil when it was not computed
}

type File struct {
    Path            string
    Commits         int
    WeightedCommits float64 // only with decay
    Lines           int
    Complexity      int     // indent-sum (drives classification)
    Authors         int
    Quadrant        Quadrant
}

type Quadrant string

const (
    HotCritical Quadrant = "hot-critical" // refactor target
    HotSimple   Quadrant = "hot-simple"   // monitor
    ColdComplex Quadrant = "cold-complex" // document & protect
    ColdSimple  Quadrant = "cold-simple"  // ignore
)
```

Alternatives are sealed interfaces (`hotspot.Scope`, and the report `destination` in `cmd/hc`) or string enums. `gochecksumtype` and `exhaustive` fail the lint when a switch or map misses a variant.

Note: directory-level rollup (`DirScore`, `--by-dir`) was scoped out before shipping. File-level scoring is the only mode; consolidation strategies are tracked in [014-consolidation-strategies.md](../proposals/014-consolidation-strategies.md).

### Quadrant Classification

The hotspot matrix from the reference document:

```text
                    LOW CHURN              HIGH CHURN
                ┌───────────────────┬──────────────────────┐
HIGH COMPLEXITY │  Cold Complex     │  Hot Critical        │
                │  Stable liability │  Refactor target     │
                ├───────────────────┼──────────────────────┤
LOW COMPLEXITY  │  Cold Simple      │  Hot Simple          │
                │  Leave alone      │  Monitor for growth  │
                └───────────────────┴──────────────────────┘
```

**Threshold: median split.** Files above the median churn are "hot"; files above the median complexity are "complex". This adapts to any repository without requiring user configuration.

---

## Project Structure

```text
cmd/hc/             # CLI: flags → typed options, report delivery
internal/
    git/            # history, file listing, ignore matching, date parsing (all via git)
    hotspot/        # Report, classification, indent-sum, change coupling
    render/         # Report → table, CSV, JSON, markdown, GitHub annotations
    prompt/         # LLM prompt for generating a .hcignore
    gittest/        # throwaway repositories for tests
go.mod
```

Uses `internal/` to avoid premature API surface. Packages can be promoted to public if library use cases emerge.

---

## Analysis Pipeline

```text
git log --name-status         → []git.Commit, paths under their current names
git ls-files                  → source files, minus .hcignore and --exclude matches
measure each file             → lines + indent-sum

join on path
    → median thresholds over the whole repo → quadrants
    → drop files younger than the age floor
    → pair files that change together (JSON only)
    → keep the requested subdirectory and --files-from paths
    → hotspot.Report → renderer
```

### Churn Extraction

- Source: `git log` via `os/exec`
- Default window: all history
- Configurable via `--since` (passed directly to git)
- Counts commits per file path; tracks renames so history isn't split across paths
- Counts unique authors per file
- Applies exponential recency decay by default (half-life adapts to the analyzed window); disable with `--no-decay`

### Complexity Measurement

- **Indent-sum** is the classification metric: each non-blank, non-comment line contributes its indent depth
- LOC is still computed and displayed as a column but does not drive classification
- Cyclomatic complexity and pluggable external metrics remain open (see [proposals/001-cyclomatic-analysis.md](../proposals/001-cyclomatic-analysis.md))

### Threshold Strategy

- **Median:** above-median weighted commits = hot, above-median indent-sum = complex
- Self-adaptive — no user-tunable threshold flags

### File Age Floor

- Files whose first commit is younger than 14 days are excluded (median-split is unfair to brand-new files)
- Auto-disables when `--since` is 31 days or less, so "1 month" always does
- Override with `--no-min-age`

### Change Coupling (`--no-coupling` to opt out)

- Second aggregation over the same `git log` pass, on by default for JSON output: unordered file pairs that change in the same commit
- Per pair: raw support, decay-weighted support (same half-life as churn), and asymmetric confidences (weighted co-changes ÷ each side's weighted churn)
- Fixed noise floors — raw support ≥ 5 and max directional confidence ≥ 0.5 — a deliberate departure from median-split (pair frequencies are power-law distributed)
- Commits listed in `.git-blame-ignore-revs` at the repo root are skipped for pair extraction (churn is unaffected) — the standard structure git/GitHub honor for blame noise
- Emitted only in the JSON envelope (`coupling` section, additive to schema v1); table/csv never compute or render it, so `--no-coupling` is a no-op there
- `hc annotate` consumes the section to emit "missing co-change partner" notices: one per changed file, listing every absent partner whose changed-side→partner confidence clears the envelope's `min_confidence` (fallback 0.5 when the field is absent) — the pair floor is `max()` of both directions, so the directional check happens at render time
- See [proposals/012-change-coupling.md](../proposals/012-change-coupling.md)

---

## Output Formats

### Table (default)

```text
QUADRANT        PATH                          COMMITS  LINES  COMPLEXITY  SCORE
Hot Critical    src/engine/parser.go              87    1240        612   42.1
Hot Critical    src/engine/evaluator.go           63     980        478   31.4
Hot Simple      src/api/handlers.go               45     120         48   18.7
Cold Complex    src/legacy/transformer.go          2    2100       1190    0.8
...
```

The `SCORE` column is added when decay is enabled (the default).

### JSON

`internal/hotspot/testdata/report.golden.json` is the reference example of the envelope.

### CSV

Standard CSV with headers matching the table columns.

### Markdown

`hc analyze --json | hc md report` renders the JSON pipeline into markdown suitable for embedding in agent docs (`HOTSPOTS.md`, `AGENTS.md`). `--upsert FILE` injects between marker comments and preserves surrounding content.

---

## Status Against Original Stretch Goals

| # | Goal | Status |
| --- | --- | --- |
| 1 | Change coupling analysis | **Shipped** in the `hc analyze --json` envelope by default (`--no-coupling` opts out) + `hc annotate` partner notices (proposal 012) |
| 2 | Renamed/moved file tracking | **Shipped** (`internal/git`) |
| 3 | Complexity beyond LOC | **Shipped** as indent-sum default; cyclomatic still open (proposal 001) |
| 4 | Weighted recency (exponential decay) | **Shipped** (default; `--no-decay` to disable) |
| 5 | Ignore patterns (`.hcignore` / `--exclude`) | **Shipped** (matched by git, so `.gitignore` semantics) |
| 6 | Pluggable external complexity tools (`--complexity-cmd`) | Not shipped |
| 7 | User-tunable threshold flags | Not shipped (median split is fixed) |
| 8 | Deleted file handling | **Shipped** (excluded from output) |

Additional features that landed beyond the original stretch list:

- Markdown renderers (`hc md report`, `hc md ignore`) and GitHub annotations (`hc annotate`)
- PR projection (`--files-from`) for per-PR hotspot subsets
- File age floor (14-day default; `--no-min-age` to disable)
- Release pipeline via release-please + GoReleaser, including a multi-arch `ghcr.io/will-wright-eng/hc` image (proposal 016). Releases stay drafts until GoReleaser attaches assets; `force-tag-creation` writes the git tag immediately so the next release PR is computed from the version just cut.

Open follow-ups live in [docs/proposals/](../proposals/).

---

## Dependencies

| Dependency | Purpose |
| --- | --- |
| `github.com/urfave/cli/v3` | CLI framework |
| Go stdlib (`os/exec`, `bufio`, `encoding/json`) | Git interaction, file I/O, output |

No other runtime dependencies.
