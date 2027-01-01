// Package hotspot classifies files by churn × complexity. Report is both the
// in-memory result and the JSON contract of `hc analyze --json`.
package hotspot

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// SchemaVersion changes only when a Report field is renamed, retyped or removed.
const SchemaVersion = "1"

type Report struct {
	SchemaVersion string     `json:"schema_version"`
	GeneratedAt   time.Time  `json:"generated_at"`
	RepoRoot      string     `json:"repo_root"`
	AnalyzedPath  string     `json:"analyzed_path,omitempty"`
	Options       Settings   `json:"options"`
	Thresholds    Thresholds `json:"thresholds"`
	Files         []File     `json:"files"`
}

type Settings struct {
	Since    string   `json:"since,omitempty"`
	Decay    bool     `json:"decay"`
	MinAge   string   `json:"min_age,omitempty"`
	Excludes []string `json:"excludes,omitempty"`
}

type Thresholds struct {
	Churn      float64 `json:"churn"`
	Complexity int     `json:"complexity"`
}

type File struct {
	Path            string   `json:"path"`
	Commits         int      `json:"commits"`
	WeightedCommits float64  `json:"weighted_commits,omitempty"` // only with decay
	Lines           int      `json:"lines"`
	Complexity      int      `json:"complexity"`
	Authors         int      `json:"authors"`
	Quadrant        Quadrant `json:"quadrant"`
}

type Quadrant string

const (
	HotCritical Quadrant = "hot-critical"
	HotSimple   Quadrant = "hot-simple"
	ColdComplex Quadrant = "cold-complex"
	ColdSimple  Quadrant = "cold-simple"
)

// Quadrants is in priority order.
var Quadrants = []Quadrant{HotCritical, HotSimple, ColdComplex, ColdSimple}

func (q *Quadrant) UnmarshalText(text []byte) error {
	*q = Quadrant(text)
	if !slices.Contains(Quadrants, *q) {
		return fmt.Errorf("unknown quadrant %q (want one of %v)", text, Quadrants)
	}
	return nil
}

func Decode(data []byte) (Report, error) {
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		return Report{}, fmt.Errorf("parsing `hc analyze --json` output: %w", err)
	}
	if report.SchemaVersion != SchemaVersion {
		return Report{}, fmt.Errorf("schema_version is %q, want %q; regenerate with the current `hc analyze --json`", report.SchemaVersion, SchemaVersion)
	}
	return report, nil
}
