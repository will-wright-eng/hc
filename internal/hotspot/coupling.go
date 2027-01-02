package hotspot

import (
	"cmp"
	"slices"

	"github.com/will-wright-eng/hc/internal/git"
)

// Pair frequencies follow a power law, so these floors are fixed rather than
// medians. See docs/proposals/012-change-coupling.md.
const (
	minSupport    = 5
	MinConfidence = 0.5
)

// couple pairs the given files across commits, skipping those marked as noise.
func couple(commits []git.Commit, files []File, weigh weigher, noise map[string]bool) *Coupling {
	churn := make(map[string]float64, len(files))
	for _, f := range files {
		churn[f.Path] = f.WeightedCommits
	}
	found := make(map[[2]string]Pair)
	for _, commit := range commits {
		if noise[commit.SHA] {
			continue
		}
		paths := slices.DeleteFunc(slices.Clone(commit.Paths), func(path string) bool {
			_, eligible := churn[path]
			return !eligible
		})
		for i, a := range paths {
			for _, b := range paths[i+1:] {
				p := found[[2]string{a, b}]
				p.Support++
				p.WeightedSupport += weigh(commit)
				found[[2]string{a, b}] = p
			}
		}
	}

	pairs := []Pair{}
	for paths, p := range found {
		p.A, p.B = paths[0], paths[1]
		p.ConfidenceAB, p.ConfidenceBA = p.WeightedSupport/churn[p.A], p.WeightedSupport/churn[p.B]
		if p.Support >= minSupport && p.strongest() >= MinConfidence {
			pairs = append(pairs, p)
		}
	}
	slices.SortFunc(pairs, func(x, y Pair) int {
		return cmp.Or(
			cmp.Compare(y.WeightedSupport, x.WeightedSupport),
			cmp.Compare(y.strongest(), x.strongest()),
			cmp.Compare(x.A, y.A),
			cmp.Compare(x.B, y.B),
		)
	})
	return &Coupling{MinSupport: minSupport, MinConfidence: MinConfidence, Pairs: pairs}
}

func (p Pair) strongest() float64 { return max(p.ConfidenceAB, p.ConfidenceBA) }
