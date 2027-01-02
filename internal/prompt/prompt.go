// Package prompt builds the LLM prompt that generates a .hcignore file.
package prompt

import (
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/will-wright-eng/hc/internal/git"
)

//go:embed ignore.md
var template string

var notable = []string{
	".hcignore", "Cargo.lock", "Gemfile.lock", "Pipfile.lock", "composer.lock", "go.mod", "go.sum", "package-lock.json",
	"package.json", "pnpm-lock.yaml", "poetry.lock", "requirements.txt", "yarn.lock",
}

func Ignore(ctx context.Context, repo git.Repo) (string, error) {
	files, err := repo.AllFiles(ctx)
	if err != nil {
		return "", err
	}
	return strings.Replace(template, "{{REPO_SUMMARY}}", summarize(repo.Root, files), 1), nil
}

func summarize(root string, files []string) string {
	dirs, extensions, sizes := map[string]int{}, map[string]int{}, map[string]int{}
	for _, file := range files {
		info, err := os.Lstat(filepath.Join(root, file))
		if err != nil {
			continue
		}
		parents := strings.Split(path.Dir(file), "/")
		dirs[path.Join(parents[:min(len(parents), 2)]...)]++
		extensions[cmp.Or(path.Ext(file), "(no ext)")]++
		sizes[file] = int(info.Size())
	}

	var sb strings.Builder
	sb.WriteString("```text\n")
	writeTop(&sb, "Directory structure (file counts)", dirs, len(dirs))
	writeTop(&sb, "Extensions by file count", extensions, 20)
	writeTop(&sb, "Largest files (bytes)", sizes, 15)
	sb.WriteString("Notable root files:\n")
	for _, name := range notable {
		if slices.Contains(files, name) {
			fmt.Fprintf(&sb, "  %s\n", name)
		}
	}
	sb.WriteString("```")
	return sb.String()
}

func writeTop(sb *strings.Builder, title string, counts map[string]int, limit int) {
	names := slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	fmt.Fprintf(sb, "%s:\n", title)
	for _, name := range names[:min(len(names), limit)] {
		fmt.Fprintf(sb, "  %-50s %d\n", name, counts[name])
	}
	sb.WriteString("\n")
}
