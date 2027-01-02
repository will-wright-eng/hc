package render

import (
	"cmp"
	"fmt"
	"maps"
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

// Annotations renders GitHub Actions workflow commands: one per file in the
// given quadrants, then one per changed file whose usual partners did not
// change. anchors maps each changed file to its line in the diff; without it,
// the report's files count as changed.
func Annotations(r hotspot.Report, quadrants []hotspot.Quadrant, anchors map[string]int) string {
	if len(anchors) == 0 {
		anchors = make(map[string]int, len(r.Files))
		for _, f := range r.Files {
			anchors[f.Path] = 1
		}
	}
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
		note.advice = fmt.Sprintf("%s (%s)", note.advice, strings.Join(stats, ", "))
		sb.WriteString(note.command(f.Path, anchors[f.Path]))
	}
	if r.Coupling != nil {
		missing := missingPartners(*r.Coupling, anchors)
		for _, path := range slices.Sorted(maps.Keys(missing)) {
			sb.WriteString(partnerNote(missing[path]).command(path, anchors[path]))
		}
	}
	return sb.String()
}

func (a annotation) command(path string, line int) string {
	return fmt.Sprintf("::%s file=%s,line=%d,title=%s::%s\n",
		a.level, escapeProperty.Replace(path), max(line, 1), escapeProperty.Replace(a.title), escapeMessage.Replace(path+" "+a.advice))
}

type partner struct {
	path       string
	confidence float64
	support    int
}

// missingPartners maps each changed file to its unchanged partners. A pair is
// kept on its stronger direction, so the changed side's own must be rechecked.
func missingPartners(c hotspot.Coupling, changed map[string]int) map[string][]partner {
	floor := cmp.Or(c.MinConfidence, hotspot.MinConfidence)
	missing := make(map[string][]partner)
	for _, p := range c.Pairs {
		note := func(path string, other partner) {
			if changed[path] > 0 && changed[other.path] == 0 && other.confidence >= floor {
				missing[path] = append(missing[path], other)
			}
		}
		note(p.A, partner{p.B, p.ConfidenceAB, p.Support})
		note(p.B, partner{p.A, p.ConfidenceBA, p.Support})
	}
	return missing
}

func partnerNote(partners []partner) annotation {
	slices.SortFunc(partners, func(a, b partner) int {
		return cmp.Or(cmp.Compare(b.confidence, a.confidence), cmp.Compare(a.path, b.path))
	})
	entries := make([]string, len(partners))
	for i, p := range partners {
		entries[i] = fmt.Sprintf("%s (%.0f%%, %d co-changes)", p.path, p.confidence*100, p.support)
	}
	format := "frequently changes together with: %s, but this PR touches none of them. Check whether they need matching changes."
	if len(partners) == 1 {
		format = "frequently changes together with %s, but this PR does not touch it. Check whether it needs a matching change."
	}
	return annotation{
		level:  "notice",
		title:  "hc: Frequent co-change partner not in this PR",
		advice: fmt.Sprintf(format, strings.Join(entries, ", ")),
	}
}
