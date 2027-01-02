package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/will-wright-eng/hc/internal/git"
	"github.com/will-wright-eng/hc/internal/hotspot"
	"github.com/will-wright-eng/hc/internal/prompt"
	"github.com/will-wright-eng/hc/internal/render"
)

// Set at build time via -ldflags.
var (
	version = "dev"
	commit  = "none"
)

func main() {
	if err := newCommand().Run(context.Background(), os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func newCommand() *cli.Command {
	input := &cli.StringFlag{Name: "input", Aliases: []string{"i"}, Usage: "Path to JSON file (default: stdin)"}
	return &cli.Command{
		Name:      "hc",
		Usage:     "Hot/Cold codebase analysis — churn × complexity hotspot matrix",
		Version:   fmt.Sprintf("%s (%s)", version, commit),
		ArgsUsage: "[path]",
		Flags:     analyzeFlags(true),
		Action:    analyze,
		Commands: []*cli.Command{
			{
				Name:      "analyze",
				Usage:     "Analyze a git repository for hotspots",
				ArgsUsage: "[path]",
				Flags:     analyzeFlags(false),
				Action:    analyze,
			},
			{
				Name:  "md",
				Usage: "Render markdown outputs from hc analysis",
				Commands: []*cli.Command{
					{
						Name:  "report",
						Usage: "Render analysis JSON as markdown for embedding in agent docs",
						Flags: []cli.Flag{
							input,
							&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "Write report to FILE (overwrites; default: stdout)"},
							&cli.StringFlag{Name: "upsert", Usage: "Inject report into existing markdown file (preserves surrounding content)"},
							&cli.BoolFlag{Name: "collapsible", Usage: "Wrap hotspot categories in a <details> block"},
						},
						Action: report,
					},
					{
						Name:   "ignore",
						Usage:  "Emit a prompt that asks an LLM to generate a .hcignore file",
						Action: ignorePrompt,
					},
				},
			},
			{
				Name:  "annotate",
				Usage: "Emit GitHub Actions annotations for changed hotspot files",
				Flags: []cli.Flag{
					input,
					&cli.StringFlag{Name: "anchor-lines", Usage: "TSV file (path<TAB>line) anchoring each annotation to a changed line (default: line 1)"},
					&cli.StringSliceFlag{Name: "quadrant", Usage: "Restrict to hot-critical or cold-complex (default: both)"},
				},
				Action: annotate,
			},
		},
	}
}

// analyzeFlags is called once per command because urfave/cli mutates flags
// while parsing. The root command hides them so they don't read as global.
func analyzeFlags(hidden bool) []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "since", Aliases: []string{"s"}, Hidden: hidden, Usage: "Restrict churn window (e.g. \"6 months\")"},
		&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Hidden: hidden, Usage: "Output format: table, json, csv", Value: "table"},
		&cli.BoolFlag{Name: "json", Hidden: hidden, Usage: "Shortcut for --output json (cannot combine with --output)"},
		&cli.StringSliceFlag{Name: "exclude", Aliases: []string{"e"}, Hidden: hidden, Usage: "Glob pattern to exclude (repeatable, .gitignore syntax)"},
		&cli.BoolFlag{Name: "no-decay", Hidden: hidden, Usage: "Disable recency weighting (use raw commit counts)"},
		&cli.BoolFlag{Name: "no-min-age", Hidden: hidden, Usage: "Disable the 14-day file age floor"},
		&cli.StringFlag{Name: "files-from", Hidden: hidden, Usage: "Restrict output to paths listed in FILE (one per line; \"-\" reads stdin)"},
		&cli.BoolFlag{Name: "no-coupling", Hidden: hidden, Usage: "Omit change coupling pairs from the JSON envelope (on by default for JSON output)"},
	}
}

func analyze(ctx context.Context, cmd *cli.Command) error {
	format := cmd.String("output")
	if cmd.Bool("json") {
		if cmd.IsSet("output") && format != "json" {
			return fmt.Errorf("--json conflicts with --output %s (use one)", format)
		}
		format = "json"
	}
	write, ok := render.Formats[format]
	if !ok {
		return fmt.Errorf("unknown output format %q (supported: table, json, csv)", format)
	}
	scope, err := parseScope(cmd.String("files-from"))
	if err != nil {
		return err
	}

	opts := hotspot.Options{
		Path:     cmd.Args().First(),
		Since:    cmd.String("since"),
		Excludes: cmd.StringSlice("exclude"),
		Decay:    !cmd.Bool("no-decay"),
		MinAge:   !cmd.Bool("no-min-age"),
		Coupling: format == "json" && !cmd.Bool("no-coupling"), // tables have nowhere to show pairs
		Scope:    scope,
	}
	result, err := hotspot.Analyze(ctx, opts)
	if err != nil {
		return err
	}
	if opts.MinAge && result.Options.MinAge == "" {
		fmt.Fprintf(os.Stderr, "age floor disabled: --since window ≤ %dd\n", hotspot.NarrowWindowDays)
	}
	return write(os.Stdout, result)
}

func parseScope(filesFrom string) (hotspot.Scope, error) {
	if filesFrom == "" {
		return hotspot.AllFiles{}, nil
	}
	data, err := read(filesFrom)
	if err != nil {
		return nil, fmt.Errorf("--files-from: %w", err)
	}
	return hotspot.Only(strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")), nil
}

// destination is where a rendered report goes.
//
//sumtype:decl
type destination interface{ isDestination() }

type (
	stdout    struct{}
	overwrite struct{ path string }
	upsert    struct{ path string }
)

func (stdout) isDestination()    {}
func (overwrite) isDestination() {}
func (upsert) isDestination()    {}

func parseDestination(outputPath, upsertPath string) (destination, error) {
	switch {
	case outputPath != "" && upsertPath != "":
		return nil, errors.New("--output and --upsert are mutually exclusive")
	case outputPath != "":
		return overwrite{outputPath}, nil
	case upsertPath != "":
		return upsert{upsertPath}, nil
	default:
		return stdout{}, nil
	}
}

func deliver(dest destination, section string) error {
	switch d := dest.(type) {
	case stdout:
		_, err := io.WriteString(os.Stdout, section)
		return err
	case overwrite:
		return os.WriteFile(d.path, []byte(section), 0o644)
	case upsert:
		existing, err := os.ReadFile(d.path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		doc, err := render.Upsert(string(existing), section)
		if err != nil {
			return fmt.Errorf("%s: %w", d.path, err)
		}
		return os.WriteFile(d.path, []byte(doc), 0o644)
	}
	return nil
}

func report(_ context.Context, cmd *cli.Command) error {
	dest, err := parseDestination(cmd.String("output"), cmd.String("upsert"))
	if err != nil {
		return err
	}
	result, err := readReport(cmd.String("input"))
	if err != nil {
		return err
	}
	if len(result.Files) == 0 {
		return errors.New("nothing to report: the analysis has no files")
	}
	return deliver(dest, render.Markdown(result, cmd.Bool("collapsible")))
}

func ignorePrompt(ctx context.Context, _ *cli.Command) error {
	repo, err := git.Open(ctx, "")
	if err != nil {
		return err
	}
	text, err := prompt.Ignore(ctx, repo)
	if err != nil {
		return err
	}
	_, err = fmt.Println(text)
	return err
}

func annotate(_ context.Context, cmd *cli.Command) error {
	result, err := readReport(cmd.String("input"))
	if err != nil {
		return err
	}
	anchors, err := readAnchors(cmd.String("anchor-lines"))
	if err != nil {
		return err
	}
	quadrants := []hotspot.Quadrant{hotspot.HotCritical, hotspot.ColdComplex}
	if names := cmd.StringSlice("quadrant"); len(names) > 0 {
		quadrants = make([]hotspot.Quadrant, len(names))
		for i, name := range names {
			if err := quadrants[i].UnmarshalText([]byte(name)); err != nil {
				return err
			}
		}
	}
	_, err = io.WriteString(os.Stdout, render.Annotations(result, quadrants, anchors))
	return err
}

// readAnchors parses "path<TAB>line" rows.
func readAnchors(path string) (map[string]int, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	anchors := make(map[string]int)
	for row := range strings.Lines(string(data)) {
		file, number, _ := strings.Cut(strings.TrimSpace(row), "\t")
		line, err := strconv.Atoi(number)
		if err != nil || line < 1 {
			return nil, fmt.Errorf("%s: bad row %q, want path<TAB>line", path, row)
		}
		anchors[file] = line
	}
	return anchors, nil
}

func readReport(path string) (hotspot.Report, error) {
	data, err := read(path)
	if err != nil {
		return hotspot.Report{}, err
	}
	return hotspot.Decode(data)
}

// read treats "" and "-" as stdin.
func read(path string) ([]byte, error) {
	if path != "" && path != "-" {
		return os.ReadFile(path)
	}
	if stat, err := os.Stdin.Stat(); err == nil && stat.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprintln(os.Stderr, "reading from stdin...")
	}
	return io.ReadAll(os.Stdin)
}
