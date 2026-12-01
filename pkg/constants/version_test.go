package constants

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestVersionMatchesNpmPackage guards the generated version: if npm/wangpkg/package.json is bumped
// without rerunning scripts/prepare, the binary would report a version nobody can look up.
func TestVersionMatchesNpmPackage(t *testing.T) {
	path := filepath.Clean("../../npm/wangpkg/package.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if pkg.Version == "" {
		t.Fatalf("%s declares no version", path)
	}
	if Version != pkg.Version {
		t.Fatalf("constants.Version = %q but npm/wangpkg/package.json = %q; run `go run ./scripts/prepare` to regenerate pkg/constants/version_gen.go",
			Version, pkg.Version)
	}
}
