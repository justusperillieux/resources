package resources_test

import (
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestReleaseContractGoMod(t *testing.T) {
	goMod := readReleaseFile(t, "go.mod")

	if got := releaseGoDirective(goMod); got != "1.22" {
		t.Fatalf("go directive = %q, want 1.22", got)
	}

	if regexp.MustCompile(`(?m)^replace\s|\nreplace\s*\(`).MatchString(goMod) {
		t.Fatal("go.mod must not contain replace directives")
	}
}

func TestReleaseContractPrivateModuleVersions(t *testing.T) {
	goMod := readReleaseFile(t, "go.mod")
	got := releaseRequires(goMod)
	want := map[string]string{
		"github.com/justusperillieux/concurrency":              "v0.2.0",
		"github.com/justusperillieux/distributed-coordination": "v0.2.0",
		"github.com/justusperillieux/executor":                 "v0.2.0",
		"github.com/justusperillieux/lifecycle":                "v0.2.0",
		"github.com/justusperillieux/selection":                "v0.2.0",
		"github.com/justusperillieux/systemd":                  "v0.2.0",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("private go-* direct requirements = %#v, want %#v", got, want)
	}
}

func TestReleaseContractNoCommittedWorkspace(t *testing.T) {
	for _, path := range []string{"go.work", "go.work.sum"} {
		err := exec.Command("git", "ls-files", "--error-unmatch", path).Run()
		if err == nil {
			t.Fatalf("%s must not be committed", path)
		}
	}
}

func TestReleaseContractGitHubActionsCI(t *testing.T) {
	ci := readReleaseFile(t, ".github/workflows/ci.yml")

	for _, want := range []string{
		"pull_request:",
		"push:",
		"branches: [main]",
		"tags: ['v*']",
		"permissions:",
		"contents: read",
		"secrets.GO_MODULES_TOKEN",
		"umask 077",
		"chmod 600 ~/.netrc",
		"GOWORK=off go mod download",
		"GOWORK=off go mod verify",
		"GOWORK=off go list -m all",
		"GOWORK=off go mod tidy",
		"rm -f ~/.netrc",
		"unset GO_MODULES_TOKEN",
		"export GOPROXY=off",
		"export GOSUMDB=off",
		"GOWORK=off go test -race ./... -count=1",
		"GOWORK=off go vet ./...",
	} {
		if !strings.Contains(ci, want) {
			t.Fatalf("ci workflow missing %q", want)
		}
	}

	gotVersions := releaseMatrixVersions(ci)
	wantVersions := []string{"1.22.x", "1.23.x", "1.24.x", "1.25.x", "1.26.x"}
	if !reflect.DeepEqual(gotVersions, wantVersions) {
		t.Fatalf("go matrix = %#v, want %#v", gotVersions, wantVersions)
	}

	trapIndex := strings.Index(ci, "trap ")
	umaskIndex := strings.Index(ci, "umask 077")
	netrcIndex := strings.Index(ci, "cat > ~/.netrc")
	if trapIndex < 0 || netrcIndex < 0 || trapIndex > netrcIndex {
		t.Fatal("ci must install an EXIT trap before writing ~/.netrc")
	}
	if umaskIndex < 0 || netrcIndex < 0 || umaskIndex > netrcIndex {
		t.Fatal("ci must set umask 077 before writing ~/.netrc")
	}
	if strings.Contains(ci, "echo $GO_MODULES_TOKEN") || strings.Contains(ci, "github.com/${{ secrets.GO_MODULES_TOKEN }}") {
		t.Fatal("ci must not print tokens or embed token-bearing URLs")
	}

	credentialRemovalIndex := strings.Index(ci, "rm -f ~/.netrc\n          unset GO_MODULES_TOKEN")
	if credentialRemovalIndex < 0 {
		t.Fatal("ci must remove the netrc and unset GO_MODULES_TOKEN together")
	}
	for _, moduleCommand := range []string{
		"GOWORK=off go mod download",
		"GOWORK=off go mod verify",
		"GOWORK=off go list -m all",
		"GOWORK=off go mod tidy",
	} {
		if index := strings.Index(ci, moduleCommand); index < 0 || index > credentialRemovalIndex {
			t.Fatalf("ci must complete %q before removing credentials", moduleCommand)
		}
	}
	for _, repoCommand := range []string{
		"GOWORK=off go test ./... -count=1",
		"GOWORK=off go test -race ./... -count=1",
		"GOWORK=off go vet ./...",
	} {
		if index := strings.Index(ci, repoCommand); index < credentialRemovalIndex {
			t.Fatalf("ci must remove credentials before %q", repoCommand)
		}
	}
	networkOffIndex := strings.Index(ci, "export GOPROXY=off\n          export GOSUMDB=off")
	if networkOffIndex < credentialRemovalIndex {
		t.Fatal("ci must disable module network access after removing credentials")
	}
	if testIndex := strings.Index(ci, "GOWORK=off go test ./... -count=1"); networkOffIndex > testIndex {
		t.Fatal("ci must disable module network access before tests")
	}
}

func readReleaseFile(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func releaseGoDirective(goMod string) string {
	for _, line := range strings.Split(goMod, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	return ""
}

func releaseRequires(goMod string) map[string]string {
	requires := make(map[string]string)
	inRequireBlock := false

	for _, line := range strings.Split(goMod, "\n") {
		line = strings.TrimSpace(strings.Split(line, "//")[0])
		switch {
		case line == "require (":
			inRequireBlock = true
			continue
		case inRequireBlock && line == ")":
			inRequireBlock = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimSpace(strings.TrimPrefix(line, "require "))
		case !inRequireBlock:
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "github.com/justusschock/go-") {
			continue
		}
		if len(fields) > 2 && fields[2] == "//" && len(fields) > 3 && fields[3] == "indirect" {
			continue
		}
		requires[fields[0]] = fields[1]
	}

	return requires
}

func releaseMatrixVersions(ci string) []string {
	re := regexp.MustCompile(`go-version:\s*\[([^\]]+)\]`)
	match := re.FindStringSubmatch(ci)
	if len(match) != 2 {
		return nil
	}

	versions := strings.Split(match[1], ",")
	for i := range versions {
		versions[i] = strings.Trim(strings.TrimSpace(versions[i]), `"'`)
	}
	return versions
}
