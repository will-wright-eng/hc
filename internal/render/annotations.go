package render

import (
	"fmt"
	"slices"
	"strings"

	"github.com/will-wright-eng/hc/internal/hotspot"
)

type annotation struct{ level, title, advice string }

// Quadrants absent here are never annotated.
//
//exhaustive:ignore
var annotations = map[hotspot.Quadrant]annotation{
	hotspot.HotCritical: {
		level:  "warning",
		title:  "Hot/Critical hotspot",
		advice: "was already a Hot/Critical hotspot on the base branch: high churn and high complexity. Keep the diff focused, lean on tests, and review changes here carefully.",
	},
	hotspot.ColdComplex: {
		level:  "notice",
		title:  "Cold/Complex hotspot",
		advice: "was already a Cold/Complex hotspot on the base branch: stable but costly to touch. Prefer a small change and add or adjust tests before refactoring.",
	},
}

var (
	escapeMessage  = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	escapeProperty = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

// Annotations renders GitHub Actions workflow commands for files in the given
// quadrants. anchors maps a path to its line in the diff; the default is 1.
func Annotations(r hotspot.Report, quadrants []hotspot.Quadrant, anchors map[string]int) string {
	var sb strings.Builder
	for _, f := range r.Files {
		note, ok := annotations[f.Quadrant]
		if !ok || !slices.Contains(quadrants, f.Quadrant) {
			continue
		}
		var stats []string
		for _, col := range columns(r.Options.Decay)[1:] {
			stats = append(stats, strings.ToLower(col.name)+" "+col.cell(f))
		}
		message := fmt.Sprintf("%s %s (%s)", f.Path, note.advice, strings.Join(stats, ", "))
		fmt.Fprintf(&sb, "::%s file=%s,line=%d,title=%s::%s\n",
			note.level, escapeProperty.Replace(f.Path), max(anchors[f.Path], 1), note.title, escapeMessage.Replace(message))
	}
	return sb.String()
}
