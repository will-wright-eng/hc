package hotspot

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// sourceTypes holds extensions, plus whole names for files without one.
var sourceTypes = setOf(`
	.go .py .js .ts .tsx .jsx .java .c .h .cpp .cc .hpp .rs .rb .php .swift .kt .kts
	.scala .cs .m .mm .r .sh .bash .zsh .fish .sql .lua .pl .pm .ex .exs .erl .hs .ml .mli
	.dart .v .zig .nim .cr .vue .svelte .yaml .yml .toml .json .xml .html .css .scss .sass
	.less .md .txt .rst .proto .graphql .gql .tf .hcl .cmake
	makefile dockerfile rakefile gemfile procfile vagrantfile`)

var commentLine = regexp.MustCompile(`^(//|#|--|;|/\*.*\*/$|<!--.*-->$)`)

func setOf(words string) map[string]bool {
	set := make(map[string]bool)
	for word := range strings.FieldsSeq(words) {
		set[word] = true
	}
	return set
}

// measureAll skips files that cannot be read as lines of text.
func measureAll(root string, paths []string) []File {
	files := []File{}
	for _, path := range paths {
		name := strings.ToLower(filepath.Base(path))
		if !sourceTypes[filepath.Ext(name)] && !sourceTypes[name] {
			continue
		}
		lines, err := readNonBlank(filepath.Join(root, path))
		if err != nil {
			continue
		}
		if loc, complexity := measure(lines); loc > 0 {
			files = append(files, File{Path: path, Lines: loc, Complexity: complexity})
		}
	}
	return files
}

func readNonBlank(path string) (lines []string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) != "" {
			lines = append(lines, scanner.Text())
		}
	}
	return lines, scanner.Err()
}

// measure counts non-comment lines and sums their indent levels.
func measure(lines []string) (loc, complexity int) {
	char, unit := detectIndent(lines)
	for _, line := range lines {
		if commentLine.MatchString(strings.TrimSpace(line)) {
			continue
		}
		loc++
		complexity += indent(line, char) / unit
	}
	return loc, complexity
}

// detectIndent returns the dominant indent character and how many make a
// level: for spaces, the commonest increase across the first 100 lines.
func detectIndent(lines []string) (char string, unit int) {
	tabs, spaces := 0, 0
	for _, line := range lines {
		tabs += min(indent(line, "\t"), 1)
		spaces += min(indent(line, " "), 1)
	}
	if tabs > spaces {
		return "\t", 1
	}

	increases := make(map[int]int)
	previous := 0
	for _, line := range lines[:min(len(lines), 100)] {
		width := indent(line, " ")
		increases[max(width-previous, 0)]++
		previous = width
	}
	delete(increases, 0)
	unit = 4
	for width, count := range increases {
		if count > increases[unit] || count == increases[unit] && width < unit {
			unit = width
		}
	}
	return " ", unit
}

func indent(line, char string) int {
	return len(line) - len(strings.TrimLeft(line, char))
}
