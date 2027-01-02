package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/will-wright-eng/hc/internal/gittest"
)

func open(t *testing.T, dir string) Repo {
	t.Helper()
	repo, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestOpen(t *testing.T) {
	fixture := gittest.New(t)
	fixture.Write("a/b/c.go", "x")

	if got, want := open(t, fixture.Dir), (Repo{Root: fixture.Dir}); got != want {
		t.Errorf("root: got %+v, want %+v", got, want)
	}
	if got, want := open(t, filepath.Join(fixture.Dir, "a/b")), (Repo{fixture.Dir, "a/b/"}); got != want {
		t.Errorf("subdirectory: got %+v, want %+v", got, want)
	}
	if _, err := Open(t.Context(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("outside a repo: got %v, want git's own message", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, fixture.Dir); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v", err)
	}
}

func TestSourceFiles(t *testing.T) {
	fixture := gittest.New(t)
	for _, path := range []string{
		"#config", "a.pb.go", "gen/types.go", "keep.go", "src/docs/x.go", "src/gen/types.go", "ünï.go",
		".github/ci.yml", "src/vendor/v.go", "node_modules/n.js",
	} {
		fixture.Write(path, "x")
	}
	fixture.Commit(1)
	fixture.Write("untracked.go", "x")
	everything := []string{"#config", "a.pb.go", "gen/types.go", "keep.go", "src/docs/x.go", "src/gen/types.go", "untracked.go", "ünï.go"}

	tests := []struct {
		name, hcignore string
		excludes       []string
		dropped        []string
	}{
		{name: "builtin excludes only"},
		{name: "glob matches at any depth", excludes: []string{"types.go"}, dropped: []string{"gen/types.go", "src/gen/types.go"}},
		{name: "slash anchors to the root", excludes: []string{"gen/types.go"}, dropped: []string{"gen/types.go"}},
		{name: "directory matches at any depth", excludes: []string{"docs/"}, dropped: []string{"src/docs/x.go"}},
		{name: "double star", excludes: []string{"**/*.pb.go"}, dropped: []string{"a.pb.go"}},
		{name: "escaped hash", excludes: []string{`\#config`}, dropped: []string{"#config"}},
		{name: "untracked", excludes: []string{"untracked.go"}, dropped: []string{"untracked.go"}},
		{name: "hcignore", hcignore: "# comment\n\n*.pb.go\n", dropped: []string{"a.pb.go"}},
		{name: "flag overrides hcignore", hcignore: "keep.go\n*.pb.go\n", excludes: []string{"!keep.go"}, dropped: []string{"a.pb.go"}},
		{name: "last match wins", excludes: []string{"!keep.go", "keep.go"}, dropped: []string{"keep.go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ignoreFile := filepath.Join(fixture.Dir, ".hcignore")
			if tt.hcignore != "" {
				fixture.Write(".hcignore", tt.hcignore)
				t.Cleanup(func() { _ = os.Remove(ignoreFile) })
			}
			got, err := open(t, fixture.Dir).SourceFiles(t.Context(), tt.excludes)
			if err != nil {
				t.Fatal(err)
			}
			want := slices.DeleteFunc(slices.Clone(everything), func(p string) bool { return slices.Contains(tt.dropped, p) })
			got = slices.DeleteFunc(got, func(p string) bool { return p == ".hcignore" })
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

func TestCommits(t *testing.T) {
	fixture := gittest.New(t)
	fixture.Write("ünï.go", "one\ntwo\nthree\n")
	fixture.Commit(40)
	fixture.Git(30, "mv", "ünï.go", "b.go")
	fixture.Commit(30)
	fixture.Git(20, "mv", "b.go", "ünï.go")
	fixture.Commit(20)

	for since, want := range map[string]int{"": 3, "25 days": 1} {
		commits, err := open(t, fixture.Dir).Commits(t.Context(), since)
		if err != nil {
			t.Fatal(err)
		}
		if len(commits) != want {
			t.Errorf("since %q: got %d commits, want %d", since, len(commits), want)
		}
		for _, commit := range commits {
			if !slices.Equal(commit.Paths, []string{"ünï.go"}) || commit.Author != "test" || len(commit.SHA) != 40 {
				t.Errorf("since %q: got %+v", since, commit)
			}
		}
	}
}

func TestParseLog(t *testing.T) {
	const at = "\tsha\t2026-01-01T00:00:00Z\tann\n"
	tests := []struct {
		name, log string
		want      []string // each commit's paths, space separated
	}{
		{"chain", "@" + at + "R100\tb\tc\n@" + at + "R090\ta\tb\n@" + at + "A\ta\n", []string{"c", "c", "c"}},
		{"round trip", "@" + at + "R100\tb\ta\n@" + at + "R100\ta\tb\n@" + at + "A\ta\n", []string{"a", "a", "a"}},
		{"old name edited on a side branch", "@" + at + "M\ta\n@" + at + "R100\ta\tb\n", []string{"b", "b"}},
		{"both names of one file in a commit", "@" + at + "M\ta\nM\tb\n@" + at + "R100\ta\tb\n", []string{"b", "b"}},
		{"commits without files are dropped", "@" + at + "@" + at + "M\ty\nD\tx\n", []string{"x y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commits, err := parseLog(tt.log)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, commit := range commits {
				got = append(got, strings.Join(commit.Paths, " "))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	if _, err := parseLog("@\tsha\tnot-a-date\tann\n"); err == nil {
		t.Error("bad date: expected an error")
	}
}

func TestIgnoredRevs(t *testing.T) {
	fixture := gittest.New(t)
	repo := open(t, fixture.Dir)
	if revs, err := repo.IgnoredRevs(); err != nil || len(revs) != 0 {
		t.Errorf("no file: got %v, %v", revs, err)
	}
	fixture.Write(".git-blame-ignore-revs", "# reformat\n\n  "+strings.Repeat("AB", 20)+"  \n")
	if revs, err := repo.IgnoredRevs(); err != nil || !revs[strings.Repeat("ab", 20)] {
		t.Errorf("got %v, %v", revs, err)
	}
}

func TestParseSince(t *testing.T) {
	got, err := open(t, gittest.New(t).Dir).ParseSince(t.Context(), "2 weeks")
	if err != nil {
		t.Fatal(err)
	}
	if drift := time.Until(got.AddDate(0, 0, 14)).Abs(); drift > 2*time.Hour {
		t.Errorf("got %v, off by %v", got, drift)
	}
}
