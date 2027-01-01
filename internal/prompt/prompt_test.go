package prompt

import (
	"strings"
	"testing"

	"github.com/will-wright-eng/hc/internal/git"
	"github.com/will-wright-eng/hc/internal/gittest"
)

func TestIgnore(t *testing.T) {
	fixture := gittest.New(t)
	for _, path := range []string{"go.mod", "a/b/c/one.go", "a/b/two.go", ".venv/lib.py"} {
		fixture.Write(path, "12345")
	}
	got, err := Ignore(t.Context(), git.Repo{Root: fixture.Dir})
	if err != nil {
		t.Fatal(err)
	}
	squeezed := strings.Join(strings.Fields(got), " ")
	for _, want := range []string{"a/b 2 . 1 .venv 1", ".go 2 .mod 1 .py 1", "a/b/c/one.go 5", "Notable root files: go.mod ```"} {
		if !strings.Contains(squeezed, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "{{") {
		t.Error("placeholder left in the prompt")
	}
}
