package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/will-wright-eng/hc/internal/gittest"
	"github.com/will-wright-eng/hc/internal/hotspot"
)

// hc runs the CLI in-process and returns what it wrote to stdout.
func hc(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = out
	runErr := newCommand().Run(t.Context(), append([]string{"hc"}, args...))
	os.Stdout = original
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return readFile(t, out.Name()), runErr
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPipeline(t *testing.T) {
	repo := gittest.New(t)
	repo.Write("hot.go", "a\n\tb\n")
	repo.Write("cold.go", "a\n")
	repo.Commit(60)
	repo.Write("hot.go", "a\n\tb\n\tc\n")
	repo.Write("changed.txt", "hot.go\r\n")
	repo.Write("none.txt", "")
	repo.Write("anchors.tsv", "hot.go\t3\n")
	repo.Write("DOC.md", "# Doc\n")
	repo.Commit(50)
	t.Chdir(repo.Dir)

	bare, err := hc(t, "-o", "csv", "-e", "*.txt", "-e", "*.md")
	if err != nil {
		t.Fatal(err)
	}
	if explicit, err := hc(t, "analyze", "-o", "csv", "-e", "*.txt", "-e", "*.md", "."); err != nil || explicit != bare {
		t.Errorf("analyze: got %q, %v; bare hc gave %q", explicit, err, bare)
	}
	if !strings.Contains(bare, "Hot Critical,hot.go,2,") || strings.Contains(bare, "DOC.md") {
		t.Errorf("got %s", bare)
	}
	if out, err := hc(t, "-o", "csv", "--files-from", "none.txt"); err != nil || strings.Count(out, "\n") != 1 {
		t.Errorf("empty --files-from must report no files, got %q, %v", out, err)
	}

	analysis, err := hc(t, "--json", "-e", "*.txt", "-e", "*.md", "--files-from", "changed.txt")
	if err != nil {
		t.Fatal(err)
	}
	repo.Write("out.json", analysis)
	annotated, err := hc(t, "annotate", "-i", "out.json", "--anchor-lines", "anchors.tsv")
	if err != nil || !strings.HasPrefix(annotated, "::warning file=hot.go,line=3,") {
		t.Errorf("annotate: got %q, %v", annotated, err)
	}

	if err := os.Symlink("DOC.md", "LINK.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := hc(t, "md", "report", "-i", "out.json", "--upsert", "LINK.md"); err != nil {
		t.Fatal(err)
	}
	if doc := readFile(t, "DOC.md"); !strings.HasPrefix(doc, "# Doc\n\n<!-- hc:report:start -->") {
		t.Errorf("upsert must write through a symlink, got %q", doc)
	}
	if prompt, err := hc(t, "md", "ignore"); err != nil || !strings.Contains(prompt, "hot.go") {
		t.Errorf("md ignore: got %q, %v", prompt, err)
	}
}

func TestCouplingIsOnByDefaultForJSON(t *testing.T) {
	repo := gittest.New(t)
	repo.Write("a.go", "a\n")
	repo.Commit(60)
	t.Chdir(repo.Dir)
	for args, want := range map[string]bool{"--json": true, "-o json": true, "analyze --json": true, "--json --no-coupling": false} {
		out, err := hc(t, strings.Fields(args)...)
		if err != nil {
			t.Fatal(err)
		}
		report, err := hotspot.Decode([]byte(out))
		if err != nil {
			t.Fatal(err)
		}
		if got := report.Coupling != nil; got != want || report.Options.Coupling != want {
			t.Errorf("hc %s: coupling section %v, option %v, want %v", args, got, report.Options.Coupling, want)
		}
	}
	if _, err := hc(t, "-o", "csv", "--no-coupling"); err != nil {
		t.Errorf("--no-coupling must be harmless without JSON: %v", err)
	}
}

func TestUsageErrors(t *testing.T) {
	repo := gittest.New(t)
	repo.Write("empty.json", `{"schema_version":"1"}`)
	repo.Write("bad.tsv", "a.go\tx\n")
	repo.Write("zero.tsv", "a.go\t0\n")
	t.Chdir(repo.Dir)
	for _, tt := range []struct{ args, want string }{
		{"--json -o csv", "conflicts"},
		{"-o yaml", "unknown output format"},
		{"--files-from missing.txt", "missing.txt"},
		{"md report -o a --upsert b", "mutually exclusive"},
		{"md report -i empty.json", "no files"},
		{"annotate -i empty.json --quadrant tepid", "unknown quadrant"},
		{"annotate -i empty.json --anchor-lines bad.tsv", "bad row"},
		{"annotate -i empty.json --anchor-lines zero.tsv", "bad row"},
	} {
		if _, err := hc(t, strings.Fields(tt.args)...); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("hc %s: got %v, want %q", tt.args, err, tt.want)
		}
	}
}
