package lockfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/startracex/wangpkg/pkg/workspace"
)

func TestClonedLockfileIsIndependent(t *testing.T) {
	t.Parallel()

	original := New(nil)
	pkg := &Package{Integrity: "sha512-ORIGINAL"}
	pkg.Resolutions.Set("dep", Resolution{Resolved: "npm:dep@1.0.0"})
	original.Packages.Set("npm:foo@1.0.0", pkg)
	original.Workspaces.Set(".", &Package{})

	clone := original.Clone()
	clonedPkg, ok := clone.Packages.Get("npm:foo@1.0.0")
	if !ok {
		t.Fatal("clone is missing the package entry")
	}
	clonedPkg.Integrity = "sha512-CLONE"
	clonedPkg.Resolutions.Set("dep", Resolution{Resolved: "npm:dep@2.0.0"})
	clonedPkg.Resolutions.Set("extra", Resolution{Resolved: "npm:extra@1.0.0"})

	if pkg.Integrity != "sha512-ORIGINAL" {
		t.Errorf("clone mutated the original integrity: %q", pkg.Integrity)
	}
	if got, _ := pkg.Resolutions.Get("dep"); got.Resolved != "npm:dep@1.0.0" {
		t.Errorf("clone shared the resolutions map: %+v", got)
	}
	if _, ok := pkg.Resolutions.Get("extra"); ok {
		t.Error("clone leaked a resolution into the original package")
	}
}

func TestBindWorkspaceOnlyResolutions(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{
		"name":"root",
		"version":"1.0.0",
		"workspaces":["packages/*"]
	}`)
	write("packages/a/package.json", `{
		"name":"a",
		"version":"1.0.0",
		"os":["linux"],
		"cpu":["x64"],
		"bin":{"tool":"bin.js"},
		"engines":{"node":">=18"}
	}`)
	write("packages/b/package.json", `{
		"name":"b",
		"version":"1.0.0",
		"os":["win32"],
		"cpu":["arm64"]
	}`)

	ws := workspace.New()
	if err := ws.FindPackages(root); err != nil {
		t.Fatal(err)
	}
	lf := New(ws)
	for rel, pkg := range lf.Workspaces.Map() {
		if pkg.Bin != nil || pkg.Engines != nil || len(pkg.OS) > 0 || len(pkg.CPU) > 0 || len(pkg.Libc) > 0 || pkg.Integrity != "" {
			t.Fatalf("%s: workspace entry must only carry resolutions, got %#v", rel, pkg)
		}
	}
}
