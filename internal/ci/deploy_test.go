package ci_test

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const repoRoot = "../../"

var (
	fullVersion = regexp.MustCompile(`^[a-z0-9./-]+:\d+\.\d+\.\d+(-[a-z0-9.]+)?$`)
	goVersion   = regexp.MustCompile(`(?m)^go (\d+\.\d+\.\d+)$`)
	fromLine    = regexp.MustCompile(`^FROM (?:--platform=\S+ )?(\S+)`)
	numericUser = regexp.MustCompile(`^[1-9]\d*:[1-9]\d*$`)
	secretName  = regexp.MustCompile(`(?i)password|secret|token|key`)
)

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(repoRoot + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// ## compose.yaml ##

type composeService struct {
	Image       string            `yaml:"image"`
	Command     []string          `yaml:"command"`
	Environment map[string]string `yaml:"environment"`
	Ports       []string          `yaml:"ports"`
	Networks    []string          `yaml:"networks"`
	ReadOnly    bool              `yaml:"read_only"`
	CapDrop     []string          `yaml:"cap_drop"`
	SecurityOpt []string          `yaml:"security_opt"`
	MemLimit    string            `yaml:"mem_limit"`
}

func TestCompose(t *testing.T) {
	var file struct {
		Services map[string]composeService `yaml:"services"`
		Networks map[string]struct {
			Internal bool `yaml:"internal"`
		} `yaml:"networks"`
	}
	if err := yaml.Unmarshal(readFile(t, "compose.yaml"), &file); err != nil {
		t.Fatal(err)
	}
	redis, ok := file.Services["redis"]
	server, okServer := file.Services["server"]
	if !ok || !okServer {
		t.Fatalf("services = %v, want redis and server", file.Services)
	}

	if len(redis.Ports) != 0 {
		t.Errorf("redis publishes the ports %v", redis.Ports)
	}
	if len(redis.Networks) == 0 {
		t.Error("redis is in the default network")
	}
	for _, name := range redis.Networks {
		if !file.Networks[name].Internal {
			t.Errorf("redis is in the network %q, which is not internal", name)
		}
		if !slices.Contains(server.Networks, name) {
			t.Errorf("the server can't reach redis: it is not in the network %q", name)
		}
	}
	if !fullVersion.MatchString(redis.Image) {
		t.Errorf("redis has the image %q, want a full version", redis.Image)
	}
	if got := option(redis.Command, "--maxmemory-policy"); got != "volatile-lru" {
		t.Errorf("maxmemory-policy = %q, want volatile-lru", got)
	}
	memory, limit := megabytes(t, option(redis.Command, "--maxmemory")), megabytes(t, redis.MemLimit)
	if memory >= limit {
		t.Errorf("maxmemory is %d MB, want less than the %d MB of the container", memory, limit)
	}

	for _, port := range server.Ports {
		if !strings.HasPrefix(port, "127.0.0.1:") {
			t.Errorf("the server publishes %q, want only 127.0.0.1", port)
		}
	}
	if !server.ReadOnly || !slices.Contains(server.CapDrop, "ALL") {
		t.Errorf("the server is read-only: %v, drops the capabilities %v", server.ReadOnly, server.CapDrop)
	}
	for name, service := range file.Services {
		if !slices.Contains(service.SecurityOpt, "no-new-privileges:true") {
			t.Errorf("%s can get new privileges", name)
		}
		for variable, value := range service.Environment {
			if secretName.MatchString(variable) && value != "" {
				t.Errorf("%s: %s has a value in the file", name, variable)
			}
		}
	}
}

// option returns the word after the name, or an empty string.
func option(command []string, name string) string {
	i := slices.Index(command, name)
	if i < 0 || i+1 == len(command) {
		return ""
	}
	return command[i+1]
}

// megabytes reads sizes such as 128mb and 256m.
func megabytes(t *testing.T, size string) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(size, "b"), "m"))
	if err != nil || n <= 0 {
		t.Fatalf("%q is no size in megabytes", size)
	}
	return n
}

// ## Dockerfile ##

func TestDockerfile(t *testing.T) {
	version := goVersion.FindSubmatch(readFile(t, "go.mod"))
	if version == nil {
		t.Fatal("go.mod has no full Go version")
	}

	var images, final []string // final has the lines of the last stage
	for line := range strings.Lines(string(readFile(t, "Dockerfile"))) {
		line = strings.TrimSpace(line)
		if match := fromLine.FindStringSubmatch(line); match != nil {
			images, final = append(images, match[1]), nil
		} else if line != "" && !strings.HasPrefix(line, "#") {
			final = append(final, line)
		}
	}
	if len(images) != 2 || images[1] != "scratch" {
		t.Fatalf("images = %v, want one for the build and scratch", images)
	}
	if !fullVersion.MatchString(images[0]) || !strings.HasPrefix(images[0], "golang:"+string(version[1])+"-") {
		t.Errorf("the build uses %s, want Go %s as in go.mod", images[0], version[1])
	}

	copies, user := 0, ""
	for _, line := range final {
		instruction, rest, _ := strings.Cut(line, " ")
		switch instruction {
		case "COPY", "ADD":
			copies++
		case "USER":
			user = rest
		}
	}
	if copies != 1 {
		t.Errorf("%d files are copied to the image, want only the binary", copies)
	}
	if !numericUser.MatchString(user) {
		t.Errorf("user = %q, want numbers and not root", user)
	}
}

// ## Workflow ##

func TestVulnerabilityJob(t *testing.T) {
	var workflow struct {
		On   map[string]any `yaml:"on"`
		Jobs map[string]struct {
			If       string `yaml:"if"`
			Continue any    `yaml:"continue-on-error"`
			Steps    []struct {
				Run      string `yaml:"run"`
				If       string `yaml:"if"`
				Continue any    `yaml:"continue-on-error"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(readFile(t, ".github/workflows/ci.yml"), &workflow); err != nil {
		t.Fatal(err)
	}
	if filter, ok := workflow.On["push"]; !ok || filter != nil {
		t.Errorf("push: there is %v, filter %v; want every push", ok, filter)
	}
	if schedule, _ := workflow.On["schedule"].([]any); len(schedule) == 0 {
		t.Error("the workflow has no schedule")
	}

	job, ok := workflow.Jobs["vulnerabilities"]
	if !ok || job.If != "" || job.Continue != nil {
		t.Fatalf("job = %+v, want one without a condition that can fail", job)
	}
	for _, step := range job.Steps {
		if regexp.MustCompile(`govulncheck@v\d+\.\d+\.\d+ \./\.\.\.$`).MatchString(strings.TrimSpace(step.Run)) {
			if step.If != "" || step.Continue != nil {
				t.Errorf("step = %+v, want one without a condition that can fail", step)
			}
			return
		}
	}
	t.Error("no step runs a fixed version of govulncheck on all packages")
}
