// Package render turns a hotspot.Report into each output format.
package render

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/will-wright-eng/hc/internal/hotspot"
)

// Formats are the values accepted by `hc analyze --output`.
var Formats = map[string]func(io.Writer, hotspot.Report) error{
	"table": table,
	"json":  toJSON,
	"csv":   toCSV,
}

type column struct {
	name string
	cell func(hotspot.File) string
}

var quadrantColumn = column{"Quadrant", func(f hotspot.File) string { return labels[f.Quadrant] }}

var labels = map[hotspot.Quadrant]string{
	hotspot.HotCritical: "Hot Critical",
	hotspot.HotSimple:   "Hot Simple",
	hotspot.ColdComplex: "Cold Complex",
	hotspot.ColdSimple:  "Cold Simple",
}

func columns(decay bool) []column {
	all := []column{
		{"Path", func(f hotspot.File) string { return f.Path }},
		{"Commits", func(f hotspot.File) string { return strconv.Itoa(f.Commits) }},
		{"Score", func(f hotspot.File) string { return fmt.Sprintf("%.1f", f.WeightedCommits) }},
		{"Lines", func(f hotspot.File) string { return strconv.Itoa(f.Lines) }},
		{"Complexity", func(f hotspot.File) string { return strconv.Itoa(f.Complexity) }},
		{"Authors", func(f hotspot.File) string { return strconv.Itoa(f.Authors) }},
	}
	return slices.DeleteFunc(all, func(c column) bool { return c.name == "Score" && !decay })
}

// grid returns a header row followed by one row per file.
func grid(cols []column, files []hotspot.File) [][]string {
	rows := make([][]string, len(files)+1)
	for _, col := range cols {
		rows[0] = append(rows[0], col.name)
		for i, f := range files {
			rows[i+1] = append(rows[i+1], col.cell(f))
		}
	}
	return rows
}

func upperGrid(r hotspot.Report) [][]string {
	rows := grid(append([]column{quadrantColumn}, columns(r.Options.Decay)...), r.Files)
	for i, name := range rows[0] {
		rows[0][i] = strings.ToUpper(name)
	}
	return rows
}

func table(w io.Writer, r hotspot.Report) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range upperGrid(r) {
		if _, err := fmt.Fprintln(tw, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

func toCSV(w io.Writer, r hotspot.Report) error {
	return csv.NewWriter(w).WriteAll(upperGrid(r))
}

func toJSON(w io.Writer, r hotspot.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}
