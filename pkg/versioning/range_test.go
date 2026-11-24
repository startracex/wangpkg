package versioning

import (
	"testing"

	"github.com/Masterminds/semver/v3"
)

func mustVersion(t *testing.T, s string) *semver.Version {
	t.Helper()
	v, err := semver.NewVersion(s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return v
}

func TestClassifyRange(t *testing.T) {
	tests := []struct {
		in   string
		want RangeKind
	}{
		{in: "", want: RangeSemver},
		{in: "^1.2.3", want: RangeSemver},
		{in: "*", want: RangeSemver},
		{in: "1.2.3", want: RangeSemver},
		{in: ">=1.0.0 <2.0.0", want: RangeSemver},
		{in: "workspace:^", want: RangeWorkspace},
		{in: "workspace:1.0.0", want: RangeWorkspace},
		{in: "workspace:a@~1.2.3", want: RangeWorkspace},
		{in: "link:./packages/a", want: RangeLocal},
		{in: "file:../a.tgz", want: RangeLocal},
		{in: "../a", want: RangeLocal},
		{in: "./packages/a", want: RangeLocal},
		{in: "npm:a@1.0.0", want: RangeRemote},
		{in: "git+https://example.com/a.git", want: RangeRemote},
		{in: "git://example.com/a.git", want: RangeRemote},
		{in: "ssh://git@example.com/a.git", want: RangeRemote},
		{in: "git@github.com:user/repo.git", want: RangeRemote},
		{in: "user/repo", want: RangeRemote},
		{in: "github:user/repo", want: RangeRemote},
		{in: "https://example.com/a.tgz", want: RangeRemote},
		{in: "latest", want: RangeUnknown},
		{in: "next", want: RangeUnknown},
		{in: "not a range!!", want: RangeUnknown},
	}

	for _, tt := range tests {
		if got := ClassifyRange(tt.in); got != tt.want {
			t.Errorf("ClassifyRange(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestSatisfiesRange(t *testing.T) {
	tests := []struct {
		value string
		ver   string
		want  bool
	}{
		{value: "^1.2.3", ver: "1.5.0", want: true},
		{value: "^1.2.3", ver: "2.0.0", want: false},
		{value: "~1.2.3", ver: "1.3.0", want: false},
		{value: "1.2.3", ver: "1.2.4", want: false},
		{value: "*", ver: "0.0.1", want: true},
		{value: "", ver: "1.0.0", want: true},
		{value: "latest", ver: "1.0.0", want: false},
	}

	for _, tt := range tests {
		if got := SatisfiesRange(tt.value, mustVersion(t, tt.ver)); got != tt.want {
			t.Errorf("SatisfiesRange(%q, %s) = %v, want %v", tt.value, tt.ver, got, tt.want)
		}
	}
}

func TestRewriteRange(t *testing.T) {
	tests := []struct {
		value  string
		next   string
		want   string
		wantOK bool
		simple bool
	}{
		{value: "^1.2.3", next: "2.0.0", want: "^2.0.0", wantOK: true, simple: true},
		{value: "~1.2.3", next: "2.0.0", want: "~2.0.0", wantOK: true, simple: true},
		{value: "1.2.3", next: "2.0.0", want: "^2.0.0", wantOK: true, simple: true},
		{value: "=1.2.3", next: "2.0.0", want: "=2.0.0", wantOK: true, simple: true},
		{value: ">=1.0.0 <2.0.0", next: "2.0.0", want: "^2.0.0", wantOK: true, simple: false},
		{value: "latest", next: "2.0.0", want: "", wantOK: false, simple: false},
		{value: "git+https://example.com/a.git", next: "2.0.0", want: "", wantOK: false, simple: false},
	}

	for _, tt := range tests {
		got, ok := RewriteRange(tt.value, mustVersion(t, tt.next))
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("RewriteRange(%q) = (%q,%v), want (%q,%v)", tt.value, got, ok, tt.want, tt.wantOK)
		}
		if simple := IsSimpleRange(tt.value); simple != tt.simple {
			t.Errorf("IsSimpleRange(%q) = %v, want %v", tt.value, simple, tt.simple)
		}
	}
}

func TestRewriteWorkspaceResolution(t *testing.T) {
	tests := []struct {
		name     string
		resolved string
		value    string
		want     string
		wantOK   bool
	}{
		{name: "named", resolved: "workspace:a@^", value: "workspace:a@1.3.0", want: "workspace:a@1.3.0", wantOK: true},
		{name: "plain range", resolved: "workspace:^", value: "^1.3.0", want: "workspace:^1.3.0", wantOK: true},
		{name: "not workspace", resolved: "npm:a@1.0.0", value: "^2.0.0", want: "", wantOK: false},
		{name: "empty", resolved: "", value: "^2.0.0", want: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := RewriteWorkspaceResolution(tt.resolved, tt.value)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("RewriteWorkspaceResolution(%q, %q) = (%q,%v), want (%q,%v)",
					tt.resolved, tt.value, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
