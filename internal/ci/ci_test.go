// Package ci_test checks the configuration of GitHub and of the containers.
package ci_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const githubDir = "../../.github"

func TestGitHubFiles(t *testing.T) {
	seen := make(map[string]bool)
	err := filepath.WalkDir(githubDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(githubDir, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		seen[name] = true

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var content any
		if err := yaml.Unmarshal(data, &content); err != nil {
			t.Errorf("%s: %v", name, err)
			return nil
		}
		if content == nil {
			t.Errorf("%s: empty document", name)
			return nil
		}
		if strings.HasPrefix(name, "workflows/") {
			if err := checkWorkflow(data); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", githubDir, err)
	}

	// Without this the test would pass on an empty folder.
	for _, name := range []string{"workflows/ci.yml", "dependabot.yml"} {
		if !seen[name] {
			t.Errorf("%s: not found", name)
		}
	}
}

func TestCheckWorkflow(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		wantErr string // Part of the error; empty means accepted.
	}{
		{
			name: "valid",
			data: "permissions:\n  contents: read\njobs:\n  test:\n    timeout-minutes: 10\n",
		},
		{
			name: "empty permissions",
			data: "permissions: {}\njobs:\n  test:\n    timeout-minutes: 10\n",
		},
		{
			name:    "invalid YAML",
			data:    "permissions: [\n",
			wantErr: "yaml",
		},
		{
			name:    "no permissions",
			data:    "jobs:\n  test:\n    timeout-minutes: 10\n",
			wantErr: "permissions",
		},
		{
			name:    "null permissions",
			data:    "permissions:\njobs:\n  test:\n    timeout-minutes: 10\n",
			wantErr: "permissions",
		},
		{
			name:    "no jobs",
			data:    "permissions: {}\n",
			wantErr: "no jobs",
		},
		{
			name:    "one of two jobs without a timeout",
			data:    "permissions: {}\njobs:\n  test:\n    timeout-minutes: 10\n  fuzz:\n    runs-on: ubuntu-latest\n",
			wantErr: `job "fuzz"`,
		},
		{
			name:    "timeout of zero",
			data:    "permissions: {}\njobs:\n  test:\n    timeout-minutes: 0\n",
			wantErr: `job "test"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkWorkflow([]byte(tt.data))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("got error %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("got error %v, want one with %q", err, tt.wantErr)
			}
		})
	}
}

// checkWorkflow reports an error if the workflow doesn't limit its token or
// has a job that can run without a time limit of its own.
func checkWorkflow(data []byte) error {
	var workflow struct {
		Permissions any `yaml:"permissions"`
		Jobs        map[string]struct {
			// Not an int, so that a wrong type is reported with the job's name.
			Timeout any `yaml:"timeout-minutes"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		return err
	}
	if workflow.Permissions == nil {
		return errors.New("no top-level permissions")
	}
	if len(workflow.Jobs) == 0 {
		return errors.New("no jobs")
	}
	for _, name := range slices.Sorted(maps.Keys(workflow.Jobs)) {
		timeout := workflow.Jobs[name].Timeout
		if minutes, ok := timeout.(int); !ok || minutes <= 0 {
			return fmt.Errorf("job %q: timeout-minutes is %v, want a positive integer", name, timeout)
		}
	}
	return nil
}
