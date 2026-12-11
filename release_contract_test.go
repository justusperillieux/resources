package resources_test

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// TestReleaseContractGoMod pins the public module path, the Go 1.25 floor
// and the absence of toolchain and replace directives that would leak into
// consumers' builds.
//
// NFR-RES-03
func TestReleaseContractGoMod(t *testing.T) {
	goMod := readReleaseFile(t, "go.mod")

	if !regexp.MustCompile(`(?m)^module github\.com/justusperillieux/resources$`).MatchString(goMod) {
		t.Fatal("go.mod must declare module github.com/justusperillieux/resources")
	}
	if got := releaseGoDirective(goMod); got != "1.25" && got != "1.25.0" {
		t.Fatalf("go directive = %q, want 1.25 or 1.25.0", got)
	}
	if regexp.MustCompile(`(?m)^toolchain\s`).MatchString(goMod) {
		t.Fatal("go.mod must not contain a toolchain directive")
	}
	if regexp.MustCompile(`(?m)^replace\s|\nreplace\s*\(`).MatchString(goMod) {
		t.Fatal("go.mod must not contain replace directives")
	}
}

// TestReleaseContractPublicDependencies requires the sibling modules under
// their public paths and none under the former private ones. Versions are
// not pinned here so that Dependabot updates do not have to edit the test.
//
// NFR-RES-02
func TestReleaseContractPublicDependencies(t *testing.T) {
	goMod := readReleaseFile(t, "go.mod")
	got := releaseRequires(goMod)

	for _, path := range []string{
		"github.com/justusperillieux/concurrency",
		"github.com/justusperillieux/distributed-coordination",
		"github.com/justusperillieux/executor",
		"github.com/justusperillieux/lifecycle",
		"github.com/justusperillieux/selection",
		"github.com/justusperillieux/systemd",
	} {
		if _, ok := got[path]; !ok {
			t.Errorf("go.mod must directly require %s", path)
		}
	}
	for path := range got {
		if strings.HasPrefix(path, "github.com/justusschock/") {
			t.Errorf("go.mod requires former private module %s", path)
		}
	}
}

// NFR-RES-03
func TestReleaseContractNoCommittedWorkspace(t *testing.T) {
	for _, path := range []string{"go.work", "go.work.sum"} {
		err := exec.Command("git", "ls-files", "--error-unmatch", path).Run()
		if err == nil {
			t.Fatalf("%s must not be committed", path)
		}
	}
}

// TestReleaseContractGitHubActionsCI pins the CI gates: the supported Go
// releases, the race detector, vet, module verification and tidiness, the
// lint job, SHA-pinned actions and no private-module credentials.
//
// NFR-RES-03
func TestReleaseContractGitHubActionsCI(t *testing.T) {
	ci := readReleaseFile(t, ".github/workflows/ci.yml")

	for _, want := range []string{
		"pull_request:",
		"push:",
		"branches: [main]",
		"permissions:",
		"contents: read",
		"persist-credentials: false",
		"'1.25.x'",
		"'oldstable'",
		"'stable'",
		"git ls-files --error-unmatch go.work",
		"go mod verify",
		"go vet ./...",
		"go test -race -count=1 ./...",
		"go mod tidy",
		"git diff --exit-code -- go.mod go.sum",
		"golangci/golangci-lint-action@",
	} {
		if !strings.Contains(ci, want) {
			t.Errorf("ci workflow missing %q", want)
		}
	}
	for _, forbidden := range []string{"pull_request_target", "secrets.", "GOPRIVATE", "GONOSUMDB", ".netrc"} {
		if strings.Contains(ci, forbidden) {
			t.Errorf("ci workflow must not contain %q; every dependency is public", forbidden)
		}
	}

	pinned := regexp.MustCompile(`^uses: [\w.-]+/[\w./-]+@[0-9a-f]{40} # v\S+$`)
	for _, line := range strings.Split(ci, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if strings.HasPrefix(line, "uses:") && !pinned.MatchString(line) {
			t.Errorf("ci action is not pinned to a full commit SHA: %q", line)
		}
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

// releaseRequires returns the direct requirements of goMod by module path.
func releaseRequires(goMod string) map[string]string {
	requires := make(map[string]string)
	inRequireBlock := false

	for _, line := range strings.Split(goMod, "\n") {
		indirect := strings.Contains(line, "// indirect")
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
		if len(fields) < 2 || indirect {
			continue
		}
		requires[fields[0]] = fields[1]
	}

	return requires
}
