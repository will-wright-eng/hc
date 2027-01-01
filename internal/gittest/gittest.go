// Package gittest builds throwaway git repositories for tests.
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type Repo struct {
	t   testing.TB
	Dir string
}

func New(t testing.TB) Repo {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := Repo{t, dir}
	repo.Git(0, "init", "-q", "-b", "main")
	return repo
}

func (r Repo) Write(path, body string) {
	r.t.Helper()
	full := filepath.Join(r.Dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// Commit commits the whole working tree as of daysAgo.
func (r Repo) Commit(daysAgo int) {
	r.t.Helper()
	r.Git(daysAgo, "add", "--all", "--force")
	r.Git(daysAgo, "commit", "-q", "-m", "change")
}

func (r Repo) Git(daysAgo int, args ...string) {
	r.t.Helper()
	date := time.Now().AddDate(0, 0, -daysAgo).Format(time.RFC3339)
	cmd := exec.CommandContext(r.t.Context(), "git", args...)
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_COMMITTER_DATE="+date)
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
