package filters

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/startracex/wangpkg/pkg/workspace"
)

func TestPathPattern(t *testing.T) {
	cases := []struct {
		in   string
		out  string
		path bool
	}{
		{".", ".", true},
		{"./foo", "foo", true},
		{"../bar", "../bar", true},
		{"foo", "foo", false},
		{"@scope/pkg", "@scope/pkg", false},
	}
	for _, c := range cases {
		out, isPath := pathPattern(c.in)
		if out != c.out || isPath != c.path {
			t.Errorf("pathPattern(%q) = %q,%v want %q,%v", c.in, out, isPath, c.out, c.path)
		}
	}
}

func TestNewPatternFlags(t *testing.T) {
	cases := []struct {
		in string
		fn func(p pattern) bool
	}{
		{"foo", func(p pattern) bool { return !p.isNegative && !p.isDependsOn && !p.isDependency && !p.isPath }},
		{"!foo", func(p pattern) bool { return p.isNegative }},
		{"...foo", func(p pattern) bool { return p.isDependsOn }},
		{"foo...", func(p pattern) bool { return p.isDependency }},
		{"./foo", func(p pattern) bool { return p.isPath }},
		{"!...foo", func(p pattern) bool { return p.isNegative && p.isDependsOn }},
	}
	for _, c := range cases {
		p := newPattern(c.in)
		if p.regexp == nil {
			t.Errorf("newPattern(%q) produced nil regexp", c.in)
		}
		if !c.fn(p) {
			t.Errorf("newPattern(%q) flags = %+v", c.in, p)
		}
	}
}

func writePackage(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", dir, err)
	}
}

func TestFilterRecursiveExcludesRootDependent(t *testing.T) {
	root := t.TempDir()
	writePackage(t, root, `{"name":"root","private":true,"workspaces":["packages/*"],"dependencies":{"a":"workspace:*"}}`)
	writePackage(t, filepath.Join(root, "packages", "a"), `{"name":"a","version":"1.0.0"}`)
	writePackage(t, filepath.Join(root, "packages", "b"), `{"name":"b","version":"1.0.0","dependencies":{"a":"workspace:*"}}`)

	ws := workspace.New()
	if err := ws.FindPackages(root); err != nil {
		t.Fatalf("FindPackages: %v", err)
	}

	got := Filter(Options{
		Workspace: ws,
		Recursive: true,
		Filters:   []string{"...a"},
		Dir:       root,
	})
	names := make([]string, 0, len(got))
	for _, pkg := range got {
		names = append(names, pkg.Name)
	}
	slices.Sort(names)
	want := []string{"a", "b"}
	if !slices.Equal(names, want) {
		t.Errorf("Filter(...a) = %v, want %v", names, want)
	}
}
