package versioning

import (
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/startracex/wangpkg/pkg/deps"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/softtype"
	"github.com/startracex/wangpkg/pkg/workspace"
)

type testPackage struct {
	peer    map[string]string
	prod    map[string]string
	name    string
	version string
	private bool
}

func newWorkspace(t *testing.T, specs ...testPackage) *workspace.Workspace {
	t.Helper()
	ws := workspace.New()
	for _, spec := range specs {
		m := &manifest.Manifest{
			Name:             spec.name,
			Version:          spec.version,
			Private:          softtype.Bool(spec.private),
			Dependencies:     softtype.Record[string](spec.prod),
			PeerDependencies: softtype.Record[string](spec.peer)}
		ws.AddPackage(&workspace.Package{
			Manifest: m,
			Dir:      "/ws/" + spec.name,
			Rel:      "./" + spec.name,
		})
	}
	return ws
}

func findChange(t *testing.T, plan *Plan, name string) *Change {
	t.Helper()
	for _, c := range plan.Changes {
		if c.Pkg.Name == name {
			return c
		}
	}
	t.Fatalf("no change planned for %s", name)
	return nil
}

func TestBuildPlanPropagatesToDependents(t *testing.T) {
	a := testPackage{name: "a", version: "1.0.0"}
	b := testPackage{name: "b", version: "2.0.0", prod: map[string]string{"a": "^1.0.0"}}
	ws := newWorkspace(t, a, b)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{
		Bump:       BumpMajor,
		Dependents: BumpPatch,
	})
	if err != nil {
		t.Fatal(err)
	}

	aChange := findChange(t, plan, "a")
	if got := aChange.To.String(); got != "2.0.0" {
		t.Errorf("a version = %s, want 2.0.0", got)
	}
	bChange := findChange(t, plan, "b")
	if got := bChange.To.String(); got != "2.0.1" {
		t.Errorf("b version = %s, want 2.0.1", got)
	}
	if got := bChange.RangeUpdates["a"]; got != "^2.0.0" {
		t.Errorf("b range of a = %q, want ^2.0.0", got)
	}
}

func TestBuildPlanLeavesSatisfiedRangesAlone(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "2.0.0", prod: map[string]string{"a": "^1.0.0"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{
		Bump:       BumpMinor,
		Dependents: BumpPatch,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 1 {
		t.Fatalf("planned %d changes, want only the bumped package", len(plan.Changes))
	}
}

func TestBuildPlanDoesNotBumpDependentsWhenNone(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "2.0.0", prod: map[string]string{"a": "^1.0.0"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{Bump: BumpMajor, Dependents: BumpNone})
	if err != nil {
		t.Fatal(err)
	}
	bChange := findChange(t, plan, "b")
	if bChange.VersionChanged() {
		t.Errorf("b version changed to %s", bChange.To)
	}
	if got := bChange.RangeUpdates["a"]; got != "^2.0.0" {
		t.Errorf("b range of a = %q, want ^2.0.0", got)
	}
}

func TestBuildPlanSkipsBumpingPrivateDependents(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "app", version: "0.0.0", private: true, prod: map[string]string{"a": "^1.0.0"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{
		Bump:       BumpMajor,
		Dependents: BumpPatch,
	})
	if err != nil {
		t.Fatal(err)
	}
	appChange := findChange(t, plan, "app")
	if appChange.VersionChanged() {
		t.Errorf("private package version changed to %s", appChange.To)
	}
	if got := appChange.RangeUpdates["a"]; got != "^2.0.0" {
		t.Errorf("private package range of a = %q, want ^2.0.0", got)
	}
}

func TestBuildPlanWorkspaceRangesFollowTheLocalVersion(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "2.0.0", prod: map[string]string{"a": "workspace:^"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{
		Bump:       BumpMajor,
		Dependents: BumpPatch,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 1 {
		t.Fatalf("planned %d changes, want only the bumped package", len(plan.Changes))
	}
}

func TestBuildPlanUpdatesPinnedWorkspaceRanges(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "2.0.0", prod: map[string]string{"a": "workspace:1.0.0"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{Bump: BumpMajor})
	if err != nil {
		t.Fatal(err)
	}
	bChange := findChange(t, plan, "b")
	if got := bChange.RangeUpdates["a"]; got != "workspace:a@2.0.0" {
		t.Errorf("b range of a = %q, want workspace:a@2.0.0", got)
	}
}

func TestBuildPlanWarnsAboutPeerDependencies(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "2.0.0", peer: map[string]string{"a": "^1.0.0"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{Bump: BumpMajor, Dependents: BumpPatch})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 1 {
		t.Fatalf("planned %d changes, want only the bumped package", len(plan.Changes))
	}
	if len(plan.Warnings) == 0 {
		t.Fatal("expected a warning for the peer dependency")
	}
}

func TestBuildPlanStopsWhenRangesStillSatisfy(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "1.0.0", prod: map[string]string{"a": "^1.0.0"}},
		testPackage{name: "c", version: "1.0.0", prod: map[string]string{"b": "^1.0.0"}},
	)

	plan, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{
		Bump:       BumpMajor,
		Dependents: BumpPatch,
	})
	if err != nil {
		t.Fatal(err)
	}
	// a breaks b's range, but b only moves to 1.0.1 which still satisfies c's ^1.0.0.
	if len(plan.Changes) != 2 {
		t.Fatalf("planned %d changes, want a and b", len(plan.Changes))
	}
	if got := findChange(t, plan, "b").To.String(); got != "1.0.1" {
		t.Errorf("b version = %s, want 1.0.1", got)
	}
}

func TestBuildPlanRejectsMissingBump(t *testing.T) {
	ws := newWorkspace(t, testPackage{name: "a", version: "1.0.0"})
	if _, err := BuildPlan(ws, []*workspace.Package{ws.Packages()[0]}, Options{}); err == nil {
		t.Fatal("a zero-value Options should not bump anything")
	}
}

func TestBuildPlanAppliesExplicitVersionToEverySelectedPackage(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "a", version: "1.0.0"},
		testPackage{name: "b", version: "2.0.0"},
	)

	plan, err := BuildPlan(ws, ws.Packages(), Options{Explicit: semver.MustParse("3.0.0")})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if got := findChange(t, plan, name).To.String(); got != "3.0.0" {
			t.Errorf("%s version = %s, want 3.0.0", name, got)
		}
	}
}

func TestBuildPlanSkipsPrivatePackages(t *testing.T) {
	ws := newWorkspace(t,
		testPackage{name: "app", version: "1.0.0", private: true},
		testPackage{name: "lib", version: "1.0.0"},
	)

	plan, err := BuildPlan(ws, ws.Packages(), Options{Bump: BumpPatch})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 1 {
		t.Fatalf("planned %d changes, want only the public package", len(plan.Changes))
	}
}

func TestBuildPlanPropagatesThroughDevDependencies(t *testing.T) {
	ws := newWorkspace(t, testPackage{name: "a", version: "1.0.0"})
	m := ws.Packages()[0]
	dev := &workspace.Package{
		Manifest: &manifest.Manifest{
			Name:            "d",
			Version:         "1.0.0",
			DevDependencies: softtype.Record[string](map[string]string{"a": "^1.0.0"})},
		Dir: "/ws/d",
		Rel: "./d",
	}
	ws.AddPackage(dev)

	plan, err := BuildPlan(ws, []*workspace.Package{m}, Options{Bump: BumpMajor, Dependents: BumpPatch})
	if err != nil {
		t.Fatal(err)
	}
	ch := findChange(t, plan, "d")
	if got := ch.To.String(); got != "1.0.1" {
		t.Errorf("d version = %s, want 1.0.1", got)
	}
	if ch.RangeUpdates["a"] != "^2.0.0" {
		t.Errorf("d range of a = %q", ch.RangeUpdates["a"])
	}
}

func TestClassifyDependencyModes(t *testing.T) {
	// Guard the assumption that all modes are collected when building dependents.
	mode := deps.ModeDev | deps.ModeOptional | deps.ModePeer | deps.ModeProd
	var seen int
	for range mode.Iterator() {
		seen++
	}
	if seen != 4 {
		t.Errorf("iterated %d modes, want 4", seen)
	}
}
