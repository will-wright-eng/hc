// Package git delegates history, file listing, ignore matching, and date
// parsing to the git binary.
package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Repo struct {
	Root   string
	Prefix string // opened directory relative to Root: "" or "sub/dir/"
}

type Commit struct {
	SHA    string
	Author string
	When   time.Time
	Paths  []string // sorted, unique, under their current names
}

func Open(ctx context.Context, dir string) (Repo, error) {
	out, err := run(ctx, dir, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return Repo{}, err
	}
	root, prefix, _ := strings.Cut(out, "\n")
	return Repo{Root: root, Prefix: strings.TrimSuffix(prefix, "\n")}, nil
}

var builtinExcludes = []string{".*/", "node_modules/", "vendor/", "__pycache__/"}

// AllFiles lists everything in the working tree, including gitignored files.
func (r Repo) AllFiles(ctx context.Context) ([]string, error) {
	return r.list(ctx, "--cached", "--others")
}

// SourceFiles drops paths matched by the builtin excludes, .hcignore, or
// excludes. Later excludes win, and all of them outrank .hcignore.
func (r Repo) SourceFiles(ctx context.Context, excludes []string) ([]string, error) {
	var flags []string
	for _, pattern := range slices.Concat(builtinExcludes, excludes) {
		flags = append(flags, "--exclude="+pattern)
	}
	if ignoreFile := filepath.Join(r.Root, ".hcignore"); exists(ignoreFile) {
		flags = append(flags, "--exclude-from="+ignoreFile)
	}

	// git applies excludes to untracked files only, so the tracked matches
	// have to be listed separately and subtracted.
	paths, err := r.list(ctx, slices.Concat(flags, []string{"--cached", "--others"})...)
	if err != nil {
		return nil, err
	}
	ignored, err := r.list(ctx, slices.Concat(flags, []string{"--cached", "--ignored"})...)
	if err != nil {
		return nil, err
	}
	skip := make(map[string]bool, len(ignored))
	for _, path := range ignored {
		skip[path] = true
	}
	return slices.DeleteFunc(paths, func(path string) bool { return skip[path] }), nil
}

// Commits returns the commits that changed files, newest first. An empty since
// means all history.
func (r Repo) Commits(ctx context.Context, since string) ([]Commit, error) {
	// Topological order lists the newest rename first, so by the time an older
	// one is read its target already maps to a current name.
	args := []string{"-c", "core.quotePath=false", "log", "--topo-order", "--find-renames", "--name-status", "--format=@%x09%H%x09%cI%x09%aN"}
	if since != "" {
		args = append(args, "--since="+since)
	}
	out, err := run(ctx, r.Root, args...)
	if err != nil {
		return nil, err
	}
	return parseLog(out)
}

func parseLog(out string) ([]Commit, error) {
	var commits []Commit
	current := make(map[string]string)
	resolve := func(path string) string {
		if name, renamed := current[path]; renamed {
			return name
		}
		return path
	}
	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "@" {
			when, err := time.Parse(time.RFC3339, fields[2])
			if err != nil {
				return nil, fmt.Errorf("parsing git log: %w", err)
			}
			commits = append(commits, Commit{SHA: fields[1], When: when, Author: fields[3]})
			continue
		}
		path := fields[len(fields)-1]
		if strings.HasPrefix(fields[0], "R") {
			current[fields[1]] = resolve(path)
		}
		commit := &commits[len(commits)-1]
		commit.Paths = append(commit.Paths, path)
	}
	// A side branch can touch the old name after the rename was listed, so
	// names resolve only once every rename is known.
	for i := range commits {
		paths := commits[i].Paths
		for j := range paths {
			paths[j] = resolve(paths[j])
		}
		slices.Sort(paths)
		commits[i].Paths = slices.Compact(paths)
	}
	return slices.DeleteFunc(commits, func(c Commit) bool { return len(c.Paths) == 0 }), nil
}

// IgnoredRevs returns the commits that .git-blame-ignore-revs marks as noise.
// Its comments are returned too; they never equal a SHA.
func (r Repo) IgnoredRevs() (map[string]bool, error) {
	data, err := os.ReadFile(filepath.Join(r.Root, ".git-blame-ignore-revs"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	revs := make(map[string]bool)
	for line := range strings.Lines(string(data)) {
		revs[strings.ToLower(strings.TrimSpace(line))] = true
	}
	return revs, nil
}

// ParseSince resolves a git date expression such as "6 months".
func (r Repo) ParseSince(ctx context.Context, since string) (time.Time, error) {
	out, err := run(ctx, r.Root, "rev-parse", "--since="+since)
	if err != nil {
		return time.Time{}, err
	}
	seconds, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(out), "--max-age="), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parsing --since %q: %w", since, err)
	}
	return time.Unix(seconds, 0), nil
}

func (r Repo) list(ctx context.Context, flags ...string) ([]string, error) {
	out, err := run(ctx, r.Root, append([]string{"ls-files", "-z", "--deduplicate"}, flags...)...)
	return strings.FieldsFunc(out, func(c rune) bool { return c == 0 }), err
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
