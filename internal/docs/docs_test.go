// Package docs_test checks the documents that the server and the client share.
package docs_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

const (
	protocolPath = "../../docs/PROTOCOL.md"
	minExamples  = 20
)

// The whole line must match: the introduction of the protocol mentions the
// marker inside a sentence, and that is not an example.
var exampleMarker = regexp.MustCompile(`^<!-- example: (\S+) -->$`)

func TestProtocolExamples(t *testing.T) {
	data, err := os.ReadFile(protocolPath)
	if err != nil {
		t.Fatalf("read protocol: %v", err)
	}
	lines := strings.Split(string(data), "\n")

	seen := make(map[string]bool)
	count := 0
	for i, line := range lines {
		match := exampleMarker.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		name := match[1]

		if seen[name] {
			t.Errorf("example %q (line %d): name is used twice", name, i+1)
		}
		seen[name] = true

		block, ok := jsonBlock(lines[i+1:])
		if !ok {
			t.Errorf("example %q (line %d): no closed json block right below the comment", name, i+1)
			continue
		}
		count++
		if !json.Valid([]byte(block)) {
			t.Errorf("example %q (line %d): not valid JSON:\n%s", name, i+1, block)
		}
	}

	if count < minExamples {
		t.Errorf("found %d examples, want at least %d", count, minExamples)
	}
}

// jsonBlock returns the content of the fenced json block that starts at the
// first line. It reports false if there is no such block or it is never closed.
func jsonBlock(lines []string) (string, bool) {
	if len(lines) == 0 || lines[0] != "```json" {
		return "", false
	}
	for i, line := range lines[1:] {
		if line == "```" {
			return strings.Join(lines[1:i+1], "\n"), true
		}
	}
	return "", false
}
