# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project

`hc` — a CLI tool that identifies code hotspots by combining git churn (commit frequency) with file complexity (LOC or indentation depth). Files are classified into a 2x2 quadrant matrix (Hot/Cold × Critical/Simple) using median-split thresholds. Supports decay weighting to prioritize recent activity. Based on Adam Tornhill's churn × complexity methodology.

## Commands

```bash
make build          # Build ./hc binary
make test           # Run all tests (go test ./...)
make lint           # Run golangci-lint with the rules in .golangci.yaml
make install        # Install to $GOPATH/bin
make clean          # Remove build artifacts
make e2e            # Run e2e: analyze with decay+indentation piped to report

# Run a single test
go test -v -run TestAnalyzeClassifiesAndSorts ./internal/hotspot/

# Run the tool — `hc [path]` is sugar for `hc analyze [path]`
./hc                                                    # analyze cwd (default; decay on)
./hc --since "6 months" --json
./hc --no-decay                                         # raw commit counts, no recency weighting
./hc --no-min-age                                       # disable the 14-day age floor
./hc analyze --json | ./hc md report                    # JSON pipeline → markdown report (e.g. HOTSPOTS.md)
./hc analyze --json | ./hc md report --upsert AGENTS.md # inject into existing markdown (e.g. AGENTS.md)
./hc md ignore | claude -p > .hcignore                  # generate a .hcignore via LLM
```

Pre-commit hooks are configured (.pre-commit-config.yaml): go-fmt, go-vet, go-build, go-mod-tidy, golangci-lint, markdownlint.

## Architecture

Pipeline: **git history → complexity scan → classification → `hotspot.Report` → renderer**

```text
cmd/hc/              CLI (urfave/cli v3): flags → typed options, and report delivery.
                     Bare `hc [flags] [path]` is sugar for `hc analyze ...`.
internal/git/        Everything git can do for us: history with renames, file listing,
                     ignore matching, `--since` parsing.
internal/hotspot/    report.go: Report, both the in-memory result and the JSON contract.
                     analyze.go: churn, medians, quadrants, filters.
                     complexity.go: lines and indent-sum per file.
                     coupling.go: file pairs that change in the same commit.
internal/render/     Report → table/CSV/JSON, markdown, GitHub annotations.
internal/prompt/     LLM prompt for generating a .hcignore.
internal/gittest/    Throwaway repositories for tests.
```

### Code rules

- Ask git before writing code: it already parses dates, matches ignore patterns and lists files.
- One `Report` type. Do not add per-layer copies of it.
- Model alternatives as a sealed interface marked `//sumtype:decl`, or as a string enum. No `default` in
  switches over them: lint then fails wherever a new variant is unhandled.
- Parse strings into types at the CLI or JSON boundary, and reject unknown values there.
- Prefer a lookup table to a branch.
- Do not raise a limit in `.golangci.yaml` to get a change through.

### Behavior

- **Threshold strategy**: median (p50) of churn and indent-sum across all files — self-adaptive, no configuration needed.
- **Quadrant priority order**: HotCritical → HotSimple → ColdComplex → ColdSimple, then by weighted commits descending.
- **Deleted files** (in git history but not on disk) are excluded from results.
- **Decay**: commits are weighted by recency by default; half-life adapts to the analyzed window (= age of oldest commit in scope). Use `--no-decay` for raw commit counts. Narrow the window via `--since` to shorten the half-life.
- **Complexity metric**: indent-sum (always). Each non-blank, non-comment line contributes its indent depth; classification thresholds are the median of indent-sum across files. LOC is still computed and shown as a display column but does not drive classification.
- **Output format** (`--output/-o`): `table` (default), `json`, `csv`. `--json` is shorthand for `--output json` and cannot be combined with `--output <non-json>` (returns an error).
- **Exclude patterns** (`--exclude/-e`, `.hcignore`): matched by `git ls-files`, so exactly `.gitignore` semantics. Flags outrank the file.
- **Report writes**: `hc md report --output FILE` overwrites; `--upsert FILE` replaces the section between the marker comments, or appends it, writing through symlinks (`AGENTS.md` is one). The two flags are mutually exclusive.
- **PR annotations** (`hc annotate`): consumes `hc analyze --json` and emits GitHub Actions workflow-command annotations for changed hotspot files (`::warning` for hot-critical, `::notice` for cold-complex). Defaults to the `hot-critical`+`cold-complex` set, the only quadrants with an annotation; narrow it with `--quadrant`. Emitted to stdout and picked up by the runner — no token/permission. Used by `pr-annotations.yml` via `make pr-annotations`. Annotations render inline on the PR "Files changed" tab only when anchored to a changed line; `--anchor-lines` (a `path<TAB>line` TSV from `make pr-changed-files`) supplies that anchor, otherwise it falls back to line 1 (Checks-tab only). See `docs/proposals/010-pr-hotspot-annotations.md`.
- **Change coupling** (`--no-coupling` to opt out): on by default for JSON output, the `coupling` envelope section lists same-commit file pairs — raw support, decay-weighted support, asymmetric confidences. Fixed floors (support ≥ 5, max confidence ≥ 0.5; a documented departure from median-split). Commits listed in `.git-blame-ignore-revs` at the repo root are skipped for pair extraction (churn unaffected). Table/csv never compute coupling (`--no-coupling` is a no-op there). `hc annotate` emits one "missing co-change partner" `::notice` per changed file, listing absent partners whose changed-side confidence clears the envelope's `min_confidence` (fallback 0.5). See `docs/proposals/012-change-coupling.md`.
- **Rename tracking**: merges churn stats across git renames so renamed files aren't split.
- **File age floor**: files whose first commit is younger than 14 days are excluded from output, since they have had no time to accumulate churn. Auto-disables when `--since` is 31 days or less, with a one-line stderr note. Disable explicitly with `--no-min-age`. First-seen dates are bounded by the `--since` window — see `docs/proposals/015-file-age-floor.md`.
- Only dependency beyond stdlib is `github.com/urfave/cli/v3`.

## Documentation

Structure and lifecycle are governed by [docs/adr/0001](docs/adr/0001-documentation-structure-and-lifecycle.md):

- `docs/adr/` — immutable decision records (`NNNN-slug.md`). Never edit one's substance; supersede it with a new ADR.
- `docs/design/overview.md` — the living "how it works now" reference; update it in the same change as behavior.
- `docs/proposals/` — numbered working docs (`NNN-slug.md`; append-only, never reuse a number, gaps expected) with required YAML front matter (`type`, `status`, `created`).
- `docs/info/` — background research; never prescriptive.
- Never delete a doc that still has inbound citations — repoint them first.
