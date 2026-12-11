package resources_test

import (
	"os"
	"strings"
	"testing"
)

// NFR-RES-04
func TestREADMEContract(t *testing.T) {
	data, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatalf("ReadFile(README.md) error = %v", err)
	}
	readme := string(data)

	required := []string{
		"Go 1.25 or newer",
		"go get github.com/justusperillieux/resources@v0.1.0",
		"Discovery and selection",
		"Fenced allocation",
		"Host configuration and bootstrap",
		"Release boundaries",
		"No vendor drivers",
		"No multi-resource atomic gangs",
		"No quota or billing",
		"No diagnostics adapters",
		"No external APIs",
		"resources.Select",
		"resources.NewAllocator",
		"host.NewConfigurator",
		"bootstrap.Runner",
	}
	for _, want := range required {
		if !strings.Contains(readme, want) {
			t.Fatalf("README.md missing %q", want)
		}
	}

	forbidden := []string{
		"Grid",
		"private",
		"go-resources",
		"Kubernetes",
		"k8s",
		"vendor-specific",
	}
	for _, term := range forbidden {
		if strings.Contains(readme, term) {
			t.Fatalf("README.md contains forbidden term %q", term)
		}
	}
}
