package pack

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/workspace"
)

func newTestPackage(t *testing.T, files map[string]string) *workspace.Package {
	t.Helper()

	dir := t.TempDir()
	if _, ok := files["package.json"]; !ok {
		files["package.json"] = `{"name":"demo","version":"1.0.0"}`
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
		}
		if content != "" {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%s): %v", path, err)
			}
		}
	}

	m, err := manifest.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		t.Fatalf("manifest.ReadFile: %v", err)
	}
	return &workspace.Package{Manifest: m, Dir: dir}
}

func baseNames(t *testing.T, paths []string) []string {
	t.Helper()
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, filepath.Base(p))
	}
	return out
}

func TestMustIncludeFilesAlwaysPublishesReadmeAndLicense(t *testing.T) {
	pkg := newTestPackage(t, map[string]string{
		"README.md":     "# demo",
		"LICENSE":       "MIT",
		"licence.txt":   "MIT",
		"readme.old.md": "old",
		"index.js":      "module.exports = 1",
	})

	got, err := MustIncludeFiles(pkg)
	if err != nil {
		t.Fatalf("MustIncludeFiles: %v", err)
	}
	names := baseNames(t, got)

	for _, want := range []string{"package.json", "README.md", "LICENSE", "licence.txt"} {
		if !slices.Contains(names, want) {
			t.Errorf("expected %q in must-includes, got %v", want, names)
		}
	}
	if slices.Contains(names, "index.js") {
		t.Errorf("index.js must not be force-included, got %v", names)
	}
}

func TestMustIncludeFilesSkipsAlwaysExcludedDotFiles(t *testing.T) {
	pkg := newTestPackage(t, map[string]string{
		".npmrc":            "registry=https://example.com",
		".gitignore":        "node_modules",
		".git":              "gitdir: /somewhere",
		"package-lock.json": "{}",
		"yarn.lock":         "",
		"bun.lock":          "",
		"wangpkg.lock":      "{}",
	})

	got, err := MustIncludeFiles(pkg)
	if err != nil {
		t.Fatalf("MustIncludeFiles: %v", err)
	}
	names := baseNames(t, got)

	for _, notWant := range []string{".npmrc", ".gitignore", ".git", "package-lock.json", "yarn.lock", "bun.lock", "wangpkg.lock"} {
		if slices.Contains(names, notWant) {
			t.Errorf("%q must not be force-included, got %v", notWant, names)
		}
	}
	if !slices.Contains(names, "package.json") {
		t.Errorf("package.json must always be included, got %v", names)
	}
}

func TestMustIncludeFilesIncludesBinAndMain(t *testing.T) {
	pkg := newTestPackage(t, map[string]string{
		"package.json":  `{"name":"demo","version":"1.0.0","main":"dist/index.js","bin":{"demo":"bin/cli.js"}}`,
		"bin/cli.js":    "#!/usr/bin/env node",
		"dist/index.js": "module.exports = 1",
	})

	got, err := MustIncludeFiles(pkg)
	if err != nil {
		t.Fatalf("MustIncludeFiles: %v", err)
	}
	names := baseNames(t, got)

	for _, want := range []string{"package.json", "cli.js", "index.js"} {
		if !slices.Contains(names, want) {
			t.Errorf("expected %q in must-includes, got %v", want, names)
		}
	}
}

func TestMustIncludeFilesSkipsDirectories(t *testing.T) {
	pkg := newTestPackage(t, map[string]string{
		"node_modules/x/index.js": "module.exports = 1",
		"README.md":               "# demo",
	})

	got, err := MustIncludeFiles(pkg)
	if err != nil {
		t.Fatalf("MustIncludeFiles: %v", err)
	}
	names := baseNames(t, got)
	if slices.Contains(names, "node_modules") {
		t.Errorf("directories must be skipped, got %v", names)
	}
}

func TestNewRequiresWorkspaceRoot(t *testing.T) {
	_, err := New(workspace.New())
	if !errors.Is(err, workspace.ErrNoWorkspaceRoot) {
		t.Fatalf("New() error = %v, want %v", err, workspace.ErrNoWorkspaceRoot)
	}
}

func TestPackerWriteAddsRootLicense(t *testing.T) {
	ws, demo := testWorkspace(t, map[string]string{
		"LICENSE": "root-license",
	}, map[string]string{
		"index.js": "module.exports = 1",
	})

	got := packedFiles(t, ws, demo)
	if got["package/LICENSE"] != "root-license" {
		t.Errorf("package/LICENSE = %q, want root license", got["package/LICENSE"])
	}
	if _, ok := got["package/package.json"]; !ok {
		t.Errorf("package/package.json missing, got %v", got)
	}

	rootPacked := packedFiles(t, ws, ws.Root())
	if rootPacked["package/LICENSE"] != "root-license" {
		t.Errorf("root package/LICENSE = %q, want root license once", rootPacked["package/LICENSE"])
	}
}

func TestPackerWritePrefersPackageLicense(t *testing.T) {
	ws, demo := testWorkspace(t, map[string]string{
		"LICENSE": "root-license",
	}, map[string]string{
		"LICENSE.md": "package-license",
	})

	got := packedFiles(t, ws, demo)
	if got["package/LICENSE.md"] != "package-license" {
		t.Errorf("package/LICENSE.md = %q, want package license", got["package/LICENSE.md"])
	}
	if _, ok := got["package/LICENSE"]; ok {
		t.Errorf("root license must not replace the package license, got %v", got)
	}
}

func TestPackerWriteKeepsRootLicenseExtension(t *testing.T) {
	ws, demo := testWorkspace(t, map[string]string{
		"LICENSE.md": "root-license-md",
	}, nil)

	got := packedFiles(t, ws, demo)
	if got["package/LICENSE.md"] != "root-license-md" {
		t.Errorf("package/LICENSE.md = %q, want root license", got["package/LICENSE.md"])
	}
}

func testWorkspace(t *testing.T, rootFiles, pkgFiles map[string]string) (*workspace.Workspace, *workspace.Package) {
	t.Helper()
	rootDir := t.TempDir()
	writeTestFile(t, filepath.Join(rootDir, "package.json"), `{"name":"root","version":"0.0.0","workspaces":["packages/*"]}`)
	for name, content := range rootFiles {
		writeTestFile(t, filepath.Join(rootDir, name), content)
	}
	pkgDir := filepath.Join(rootDir, "packages", "demo")
	writeTestFile(t, filepath.Join(pkgDir, "package.json"), `{"name":"demo","version":"1.2.3"}`)
	for name, content := range pkgFiles {
		writeTestFile(t, filepath.Join(pkgDir, filepath.FromSlash(name)), content)
	}

	ws := workspace.New()
	if err := ws.FindPackages(pkgDir); err != nil {
		t.Fatalf("FindPackages: %v", err)
	}
	demo, ok := ws.NameOf("demo")
	if !ok {
		t.Fatal("demo package not found")
	}
	return ws, demo
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

func packedFiles(t *testing.T, ws *workspace.Workspace, pkg *workspace.Package) map[string]string {
	t.Helper()
	packer, err := New(ws)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := packer.Write(pkg, tw); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}

	tr := tar.NewReader(&buf)
	got := make(map[string]string)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return got
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read %s: %v", hdr.Name, err)
		}
		if _, ok := got[hdr.Name]; ok {
			t.Errorf("duplicate tar entry %s", hdr.Name)
		}
		got[hdr.Name] = string(body)
	}
}
