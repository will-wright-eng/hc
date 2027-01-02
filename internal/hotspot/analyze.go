package hotspot

import (
	"cmp"
	"context"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/will-wright-eng/hc/internal/git"
)

const (
	minAge = 14 * 24 * time.Hour
	// NarrowWindowDays covers "1 month" in every month.
	NarrowWindowDays = 31
)

type Options struct {
	Path     string
	Since    string
	Excludes []string
	Decay    bool
	MinAge   bool
	Coupling bool
	Scope    Scope
}

// Scope limits which files are reported, never which files set the thresholds.
// Its two variants keep "no filter" distinct from "a filter listing no files".
//
//sumtype:decl
type Scope interface {
	includes(root, path string) bool
}

type (
	AllFiles  struct{}
	OnlyFiles map[string]bool
)

// Only accepts repo-relative or absolute paths.
func Only(paths []string) OnlyFiles {
	only := make(OnlyFiles, len(paths))
	for _, path := range paths {
		only[filepath.Clean(path)] = true
	}
	return only
}

func (AllFiles) includes(string, string) bool { return true }

func (only OnlyFiles) includes(root, path string) bool {
	return only[filepath.FromSlash(path)] || only[filepath.Join(root, path)]
}

func Analyze(ctx context.Context, opts Options) (Report, error) {
	now := time.Now()
	repo, err := git.Open(ctx, opts.Path)
	if err != nil {
		return Report{}, err
	}
	floor, err := ageFloor(ctx, repo, opts, now)
	if err != nil {
		return Report{}, err
	}
	paths, err := repo.SourceFiles(ctx, opts.Excludes)
	if err != nil {
		return Report{}, err
	}
	commits, err := repo.Commits(ctx, opts.Since)
	if err != nil {
		return Report{}, err
	}
	noise, err := repo.IgnoredRevs()
	if err != nil {
		return Report{}, err
	}

	weigh := newWeigher(commits, now, opts.Decay)
	churns := churnByPath(commits, weigh)
	files, thresholds := classify(measureAll(repo.Root, paths), churns)
	files = slices.DeleteFunc(files, func(f File) bool {
		return max(now.Sub(churns[f.Path].firstSeen), 0) < floor
	})
	report := Report{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   now.UTC(),
		RepoRoot:      repo.Root,
		AnalyzedPath:  strings.TrimSuffix(repo.Prefix, "/"),
		Options:       Settings{Since: opts.Since, Decay: opts.Decay, Excludes: opts.Excludes, Coupling: opts.Coupling},
		Thresholds:    thresholds,
		Files:         files,
	}
	if floor > 0 {
		report.Options.MinAge = floor.String()
	}
	if opts.Coupling {
		report.Coupling = couple(commits, files, weigh, noise)
	}
	return project(report, func(path string) bool {
		return strings.HasPrefix(path, repo.Prefix) && opts.Scope.includes(repo.Root, path)
	}), nil
}

// project narrows a repo-wide report to the selected paths. A pair needs only
// one selected side: the partner left out is what makes it worth reporting.
func project(report Report, selected func(path string) bool) Report {
	report.Files = slices.DeleteFunc(report.Files, func(f File) bool { return !selected(f.Path) })
	if !report.Options.Decay {
		for i := range report.Files {
			report.Files[i].WeightedCommits = 0
		}
	}
	if report.Coupling != nil {
		report.Coupling.Pairs = slices.DeleteFunc(report.Coupling.Pairs, func(p Pair) bool {
			return !selected(p.A) && !selected(p.B)
		})
	}
	return report
}

// ageFloor is zero when disabled, either explicitly or by a narrow window.
func ageFloor(ctx context.Context, repo git.Repo, opts Options, now time.Time) (time.Duration, error) {
	if !opts.MinAge {
		return 0, nil
	}
	if opts.Since == "" {
		return minAge, nil
	}
	start, err := repo.ParseSince(ctx, opts.Since)
	if err != nil {
		return 0, err
	}
	if now.Sub(start) < (NarrowWindowDays+1)*24*time.Hour {
		return 0, nil
	}
	return minAge, nil
}

type churn struct {
	commits   int
	score     float64
	authors   map[string]bool
	firstSeen time.Time
}

func churnByPath(commits []git.Commit, weigh weigher) map[string]churn {
	churns := make(map[string]churn)
	for _, commit := range commits {
		for _, path := range commit.Paths {
			c, seen := churns[path]
			if !seen {
				c = churn{authors: make(map[string]bool), firstSeen: commit.When}
			}
			c.commits++
			c.score += weigh(commit)
			c.authors[commit.Author] = true
			if commit.When.Before(c.firstSeen) {
				c.firstSeen = commit.When
			}
			churns[path] = c
		}
	}
	return churns
}

type weigher func(git.Commit) float64

// newWeigher weights commits by recency when decay is on, with the age of the
// oldest commit as the half-life.
func newWeigher(commits []git.Commit, now time.Time, decay bool) weigher {
	var halfLife time.Duration
	for _, commit := range commits {
		halfLife = max(halfLife, now.Sub(commit.When))
	}
	if !decay || halfLife == 0 {
		return func(git.Commit) float64 { return 1 }
	}
	return func(commit git.Commit) float64 {
		return math.Exp2(-float64(max(now.Sub(commit.When), 0)) / float64(halfLife))
	}
}

// classify splits files at the median of each axis and sorts by priority.
func classify(files []File, churns map[string]churn) ([]File, Thresholds) {
	scores := make([]float64, len(files))
	complexities := make([]int, len(files))
	for i := range files {
		f := &files[i]
		c := churns[f.Path]
		f.Commits, f.WeightedCommits, f.Authors = c.commits, c.score, len(c.authors)
		scores[i], complexities[i] = f.WeightedCommits, f.Complexity
	}
	split := Thresholds{Churn: median(scores), Complexity: median(complexities)}
	for i := range files {
		files[i].Quadrant = quadrantOf[axes{
			hot:     files[i].WeightedCommits > split.Churn,
			complex: files[i].Complexity > split.Complexity,
		}]
	}
	slices.SortFunc(files, func(a, b File) int {
		return cmp.Or(
			cmp.Compare(slices.Index(Quadrants, a.Quadrant), slices.Index(Quadrants, b.Quadrant)),
			cmp.Compare(b.WeightedCommits, a.WeightedCommits),
			cmp.Compare(a.Path, b.Path),
		)
	})
	return files, split
}

type axes struct{ hot, complex bool }

var quadrantOf = map[axes]Quadrant{
	{hot: true, complex: true}:   HotCritical,
	{hot: true, complex: false}:  HotSimple,
	{hot: false, complex: true}:  ColdComplex,
	{hot: false, complex: false}: ColdSimple,
}

func median[T int | float64](values []T) T {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	n := len(values)
	return (values[(n-1)/2] + values[n/2]) / 2
}
