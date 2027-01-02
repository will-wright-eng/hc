package hotspot

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/will-wright-eng/hc/internal/git"
	"github.com/will-wright-eng/hc/internal/gittest"
)

const (
	flat   = "a\nb\n"
	nested = "a\n\tb\n\t\tc\n\t\t\td\n"
)

func fixture(t *testing.T) gittest.Repo {
	t.Helper()
	repo := gittest.New(t)
	for path, body := range map[string]string{"hot/deep.go": nested, "hot/flat.go": flat, "cold/deep.go": nested, "cold/flat.go": flat} {
		repo.Write(path, body)
	}
	repo.Commit(100)
	repo.Write("hot/deep.go", nested+"e\n")
	repo.Write("hot/flat.go", flat+"c\n")
	repo.Commit(50)
	return repo
}

func quadrants(t *testing.T, opts Options) map[string]Quadrant {
	t.Helper()
	report, err := Analyze(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]Quadrant)
	for _, f := range report.Files {
		got[f.Path] = f.Quadrant
	}
	return got
}

func TestAnalyzeClassifiesAndSorts(t *testing.T) {
	report, err := Analyze(t.Context(), Options{Path: fixture(t).Dir, Decay: true, MinAge: true, Scope: AllFiles{}})
	if err != nil {
		t.Fatal(err)
	}
	want := []File{
		{Path: "hot/deep.go", Commits: 2, WeightedCommits: 0.5 + math.Sqrt(0.5), Lines: 5, Complexity: 6, Authors: 1, Quadrant: HotCritical},
		{Path: "hot/flat.go", Commits: 2, WeightedCommits: 0.5 + math.Sqrt(0.5), Lines: 3, Authors: 1, Quadrant: HotSimple},
		{Path: "cold/deep.go", Commits: 1, WeightedCommits: 0.5, Lines: 4, Complexity: 6, Authors: 1, Quadrant: ColdComplex},
		{Path: "cold/flat.go", Commits: 1, WeightedCommits: 0.5, Lines: 2, Authors: 1, Quadrant: ColdSimple},
	}
	for i := range report.Files {
		if i < len(want) && math.Abs(report.Files[i].WeightedCommits-want[i].WeightedCommits) < 1e-3 {
			report.Files[i].WeightedCommits = want[i].WeightedCommits
		}
	}
	if !slices.Equal(report.Files, want) {
		t.Errorf("got  %+v\nwant %+v", report.Files, want)
	}
}

func TestAnalyzeWithoutDecayOmitsScores(t *testing.T) {
	report, err := Analyze(t.Context(), Options{Path: fixture(t).Dir, Scope: AllFiles{}})
	if err != nil {
		t.Fatal(err)
	}
	if first := report.Files[0]; first.Path != "hot/deep.go" || first.WeightedCommits != 0 {
		t.Errorf("got %+v", first)
	}
	if report.Thresholds.Churn != 1.5 {
		t.Errorf("churn threshold = %v, want 1.5", report.Thresholds.Churn)
	}
}

func TestAnalyzeFiltersKeepRepoWideThresholds(t *testing.T) {
	dir := fixture(t).Dir
	tests := []struct {
		name string
		opts Options
		want []string
	}{
		{"subdirectory", Options{Path: filepath.Join(dir, "cold"), Scope: AllFiles{}}, []string{"cold/deep.go", "cold/flat.go"}},
		{"listed files", Options{Path: dir, Scope: Only([]string{"./hot/flat.go", filepath.Join(dir, "cold/deep.go"), "missing.go", ""})}, []string{"hot/flat.go", "cold/deep.go"}},
		{"empty list", Options{Path: dir, Scope: Only(nil)}, nil},
	}
	all := quadrants(t, Options{Path: dir, Scope: AllFiles{}})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := quadrants(t, tt.opts)
			if len(got) != len(tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			for _, path := range tt.want {
				if got[path] != all[path] {
					t.Errorf("%s: got %q, unfiltered %q", path, got[path], all[path])
				}
			}
		})
	}
}

func TestAgeFloor(t *testing.T) {
	repo := fixture(t)
	repo.Write("young.go", flat)
	repo.Commit(3)
	repo.Write("uncommitted.go", flat)

	tests := []struct {
		name      string
		opts      Options
		wantYoung bool
	}{
		{"on by default", Options{MinAge: true}, false},
		{"opted out", Options{}, true},
		{"wide window", Options{MinAge: true, Since: "6 months"}, false},
		{"narrow window", Options{MinAge: true, Since: "1 month"}, true},
		{"any git date format", Options{MinAge: true, Since: "2.weeks.ago"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.opts.Path, tt.opts.Scope = repo.Dir, AllFiles{}
			got := quadrants(t, tt.opts)
			if _, young := got["young.go"]; young != tt.wantYoung {
				t.Errorf("young.go reported = %v, want %v", young, tt.wantYoung)
			}
			if _, ok := got["uncommitted.go"]; !ok {
				t.Error("a file with no history must be reported")
			}
		})
	}
}

func TestChurnByPath(t *testing.T) {
	now := time.Now()
	commits := []git.Commit{
		{Author: "ann", When: now.AddDate(0, 0, 1), Paths: []string{"a"}},
		{Author: "bob", When: now, Paths: []string{"a", "b"}},
		{Author: "ann", When: now, Paths: []string{"a"}},
	}
	churns := churnByPath(commits, newWeigher(commits, now, true))
	if c := churns["a"]; c.commits != 3 || c.score != 3 || len(c.authors) != 2 || !c.firstSeen.Equal(now) {
		t.Errorf("got %+v", c)
	}
}

func TestCouple(t *testing.T) {
	now := time.Now()
	files := []File{{Path: "a", WeightedCommits: 10}, {Path: "b", WeightedCommits: 5}, {Path: "c", WeightedCommits: 20}, {Path: "d", WeightedCommits: 6}}
	times := func(count int, sha string, paths ...string) []git.Commit {
		return slices.Repeat([]git.Commit{{SHA: sha, When: now, Paths: paths}}, count)
	}
	tests := []struct {
		name    string
		commits []git.Commit
		want    []Pair
	}{
		{"confidence is directional", times(5, "", "a", "b"), []Pair{{"a", "b", 5, 5, 0.5, 1}}},
		{"support floor", times(4, "", "a", "b"), []Pair{}},
		{"confidence at the floor", times(5, "", "a", "c"), []Pair{{"a", "c", 5, 5, 0.5, 0.25}}},
		{"confidence floor", times(9, "", "c", "unlisted"), []Pair{}},
		{"noise commits", times(9, "noise", "a", "b"), []Pair{}},
		{"order", slices.Concat(times(5, "", "a", "b"), times(6, "", "a", "c"), times(6, "", "c", "d")), []Pair{
			{"c", "d", 6, 6, 0.3, 1}, {"a", "c", 6, 6, 0.6, 0.3}, {"a", "b", 5, 5, 0.5, 1},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := couple(tt.commits, files, newWeigher(tt.commits, now, false), map[string]bool{"noise": true})
			if got.Pairs == nil || !slices.Equal(got.Pairs, tt.want) {
				t.Errorf("got %+v, want %+v", got.Pairs, tt.want)
			}
		})
	}
}

func TestAnalyzeCoupling(t *testing.T) {
	repo := gittest.New(t)
	repo.Write("solo.go", flat)
	for i := range 5 {
		repo.Write("dir/a.go", strings.Repeat(flat, i+1))
		repo.Write("b.go", strings.Repeat(flat, i+1))
		repo.Write("gen.pb.go", strings.Repeat(flat, i+1))
		repo.Commit(100 - i)
	}
	for i := range 5 {
		repo.Write("dir/a.go", strings.Repeat(flat, i+10))
		repo.Write("young.go", strings.Repeat(flat, i+1))
		repo.Commit(5 - i)
	}
	base := Options{Path: repo.Dir, MinAge: true, Coupling: true, Excludes: []string{"*.pb.go"}, Scope: AllFiles{}}
	want := Pair{"b.go", "dir/a.go", 5, 5, 1, 0.5}

	tests := []struct {
		name  string
		alter func(*Options)
		want  []Pair
	}{
		{"excluded and young files never pair", func(*Options) {}, []Pair{want}},
		{"one listed side is enough", func(o *Options) { o.Scope = Only([]string{"b.go"}) }, []Pair{want}},
		{"one side in the subdirectory is enough", func(o *Options) { o.Path = filepath.Join(repo.Dir, "dir") }, []Pair{want}},
		{"no listed side", func(o *Options) { o.Scope = Only([]string{"solo.go"}) }, []Pair{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := base
			tt.alter(&opts)
			report, err := Analyze(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if report.Coupling == nil || !slices.Equal(report.Coupling.Pairs, tt.want) {
				t.Errorf("got %+v, want %+v", report.Coupling, tt.want)
			}
		})
	}
}

func TestMedian(t *testing.T) {
	for want, values := range map[float64][]float64{0: nil, 3: {5, 1, 3}, 2.5: {4, 1, 3, 2}} {
		if got := median(values); got != want {
			t.Errorf("median(%v) = %v, want %v", values, got, want)
		}
	}
}

func TestMeasure(t *testing.T) {
	tests := []struct {
		name, body      string
		loc, complexity int
	}{
		{"tabs", nested, 4, 6},
		{"two spaces", "a\n  b\n    c\n  d\n    e\n", 5, 6},
		{"four spaces", "a\n    b\n        c\n", 3, 3},
		{"tied widths pick the smaller", "a\n  b\na\n    b\n", 4, 3},
		{"comments and blanks", "// c\n# c\n-- c\n; c\n/* c */\n<!-- c -->\n\n \t\na\n/* open\n", 2, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x")
			if err := os.WriteFile(path, []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			lines, err := readNonBlank(path)
			if err != nil {
				t.Fatal(err)
			}
			if loc, complexity := measure(lines); loc != tt.loc || complexity != tt.complexity {
				t.Errorf("got (%d, %d), want (%d, %d)", loc, complexity, tt.loc, tt.complexity)
			}
		})
	}
}

func TestMeasureAllSelectsSource(t *testing.T) {
	repo := gittest.New(t)
	paths := []string{"Makefile", "UPPER.GO", "a.go", "image.png", "LICENSE"}
	for _, path := range paths {
		repo.Write(path, flat)
	}
	repo.Write("empty.go", "\n")
	repo.Write("minified.js", strings.Repeat("x", 1<<17))
	var got []string
	for _, f := range measureAll(repo.Dir, append(paths, "empty.go", "minified.js", "deleted.go")) {
		got = append(got, f.Path)
	}
	if want := paths[:3]; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReportJSONContract(t *testing.T) {
	golden, err := os.ReadFile("testdata/report.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Decode(golden)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(golden), encoded) {
		t.Errorf("round trip changed the JSON:\n%s", encoded)
	}
}

func TestDecodeRejects(t *testing.T) {
	for name, tt := range map[string]struct{ input, want string }{
		"bare array":       {`[]`, "hc analyze --json"},
		"missing version":  {`{}`, "schema_version"},
		"future version":   {`{"schema_version":"2"}`, "schema_version"},
		"unknown quadrant": {`{"schema_version":"1","files":[{"quadrant":"tepid"}]}`, "tepid"},
	} {
		if _, err := Decode([]byte(tt.input)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want mention of %q", name, err, tt.want)
		}
	}
}
