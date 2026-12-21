package docs_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const readmeName = "README.md"

// The address of the CI badge only exists on GitHub, where it is relative to the
// page of the repo.
var badgeLinks = []string{"../../actions/workflows/ci.yml", "../../actions/workflows/ci.yml/badge.svg"}

var (
	codeSpan = regexp.MustCompile("`[^`\n]*`")
	// The target ends at a space, or at the bracket that closes the link. It may
	// hold a pair of brackets itself.
	inlineLink    = regexp.MustCompile(`\]\(\s*(<[^>\n]*>|(?:[^()\s]|\([^()\s]*\))+)(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	referenceLink = regexp.MustCompile(`(?m)^ {0,3}\[[^\]\n]+\]:[ \t]*(<[^>\n]*>|\S+)`)
	absoluteLink  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*:|//)`)

	variableLiteral = regexp.MustCompile(`^RQ_[A-Z0-9_]+$`)
	variableInText  = regexp.MustCompile(`\bRQ_[A-Z0-9_]+`)
	variableRow     = regexp.MustCompile("(?m)^\\|\\s*`(RQ_[A-Z0-9_]+)`\\s*\\|")
)

func TestLinks(t *testing.T) {
	count := 0
	for _, name := range repoFiles(t, ".md") {
		for _, link := range relativeLinks(string(readRepoFile(t, name))) {
			if name == readmeName && slices.Contains(badgeLinks, link) {
				continue
			}
			count++
			file, err := url.PathUnescape(link)
			if err != nil {
				t.Errorf("%s: link %q: %v", name, link, err)
				continue
			}
			target := filepath.FromSlash(path.Join(path.Dir(name), file))
			if !filepath.IsLocal(target) {
				t.Errorf("%s: link %q leads out of the repo", name, link)
				continue
			}
			if _, err := os.Stat(filepath.Join(repoRoot, target)); err != nil {
				t.Errorf("%s: link %q: %v", name, link, err)
			}
		}
	}
	if count == 0 {
		t.Error("no relative links found")
	}
}

func TestRelativeLinks(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"inline", "See [a](docs/A.md) and [b](B.md).", []string{"docs/A.md", "B.md"}},
		{"title", `[a](A.md "The title") [b](B.md 'Other')`, []string{"A.md", "B.md"}},
		{"fragment", "[a](A.md#part)", []string{"A.md"}},
		{"only a fragment", "[a](#part)", nil},
		{"absolute", "[a](https://example.com/A.md) [b](mailto:a@example.com) [c](//example.com)", nil},
		{"image", "![a](a.png)", []string{"a.png"}},
		{"image in a link", "[![a](a.svg)](A.md)", []string{"a.svg", "A.md"}},
		{"code as the text", "[`a`](A.md)", []string{"A.md"}},
		{"pointed brackets", "[a](<A b.md>)", []string{"A b.md"}},
		{"brackets in the name", "[a](A(1).md)", []string{"A(1).md"}},
		{"reference", "See [a][1].\n\n[1]: A.md\n[2]: https://example.com", []string{"A.md"}},
		{"code span", "`[a](A.md)`", nil},
		{"fenced code", "```md\n[a](A.md)\n```\n[b](B.md)", []string{"B.md"}},
		{"longer fence", "````\n```\n[a](A.md)\n````\n[b](B.md)", []string{"B.md"}},
		{"tildes", "~~~\n[a](A.md)\n```\n~~~\n[b](B.md)", []string{"B.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := relativeLinks(tt.text); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEnvironmentVariables(t *testing.T) {
	inCode, inTests := make(map[string]bool), make(map[string]bool)
	for _, name := range repoFiles(t, ".go") {
		found := inCode
		if strings.HasSuffix(name, "_test.go") {
			found = inTests
		}
		for _, variable := range variableLiterals(t, name) {
			found[variable] = true
		}
	}
	inTable := make(map[string]bool)
	for _, row := range variableRow.FindAllStringSubmatch(string(readRepoFile(t, readmeName)), -1) {
		inTable[row[1]] = true
	}

	if len(inCode) == 0 || len(inTable) == 0 {
		t.Fatalf("found %d variables in the code and %d in the README table", len(inCode), len(inTable))
	}
	for _, variable := range slices.Sorted(maps.Keys(inCode)) {
		if !inTable[variable] {
			t.Errorf("%s is in the code, but not in the README table", variable)
		}
	}
	for _, variable := range slices.Sorted(maps.Keys(inTable)) {
		if !inCode[variable] {
			t.Errorf("%s is in the README table, but not in the code", variable)
		}
	}
	for _, name := range repoFiles(t, ".md") {
		for _, variable := range variableInText.FindAllString(string(readRepoFile(t, name)), -1) {
			if !inCode[variable] && !inTests[variable] {
				t.Errorf("%s: %s is nowhere in the code", name, variable)
			}
		}
	}
}

// ## helpers ##

// relativeLinks returns the targets of all links and images in the Markdown text
// that point to a file, without their fragments: inline ones first, then the
// definitions of references.
func relativeLinks(text string) []string {
	text = codeSpan.ReplaceAllString(withoutFences(text), "")
	matches := inlineLink.FindAllStringSubmatch(text, -1)
	matches = append(matches, referenceLink.FindAllStringSubmatch(text, -1)...)

	var links []string
	for _, match := range matches {
		link := strings.Trim(match[1], "<>")
		if absoluteLink.MatchString(link) {
			continue
		}
		if link, _, _ = strings.Cut(link, "#"); link != "" {
			links = append(links, link)
		}
	}
	return links
}

// withoutFences drops the fenced code blocks.
func withoutFences(text string) string {
	var kept []string
	fence := "" // what the open block began with
	for line := range strings.Lines(text) {
		trimmed := strings.TrimSpace(line)
		switch {
		case fence != "":
			// Only a fence of the same kind, at least as long, ends the block.
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
		case strings.HasPrefix(trimmed, "```"), strings.HasPrefix(trimmed, "~~~"):
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
		default:
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// variableLiterals returns the strings in the Go file that are the name of an
// environment variable and nothing else.
func variableLiterals(t *testing.T, name string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, readRepoFile(t, name), 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		if literal, ok := n.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			if value, err := strconv.Unquote(literal.Value); err == nil && variableLiteral.MatchString(value) {
				found = append(found, value)
			}
		}
		return true
	})
	return found
}
