package host

import (
	"os"
	"strings"
	"testing"
)

// FR-RES-23
func TestOSFileWriterChecksCancellationImmediatelyBeforeRename(t *testing.T) {
	source, err := os.ReadFile("configurator.go")
	if err != nil {
		t.Fatalf("ReadFile(configurator.go) error = %v", err)
	}

	closeCall := "if err := temp.Close(); err != nil {"
	renameCall := "if err := os.Rename(tempPath, path); err != nil {"
	closeIndex := strings.Index(string(source), closeCall)
	renameIndex := strings.Index(string(source), renameCall)
	if closeIndex < 0 || renameIndex < 0 || closeIndex >= renameIndex {
		t.Fatalf("could not locate ordered close and rename operations")
	}

	between := string(source)[closeIndex+len(closeCall) : renameIndex]
	if !strings.Contains(between, "if err := ctx.Err(); err != nil {") {
		t.Fatal("OSFileWriter must check context after close and immediately before rename")
	}
}
