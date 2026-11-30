package resolve

import "testing"

func TestLockedResolutionAccepted(t *testing.T) {
	tests := []struct {
		name     string
		request  string
		resolved string
		want     bool
	}{
		{"range satisfied", "^1.0.0", "npm:foo@1.2.3", true},
		{"range no longer satisfied", "^3.0.0", "npm:foo@1.2.3", false},
		{"exact satisfied", "1.2.3", "npm:foo@1.2.3", true},
		{"exact changed", "2.0.0", "npm:foo@1.2.3", false},
		{"scoped satisfied", "^1.0.0", "npm:@scope/foo@1.2.3", true},
		{"any range", "*", "npm:foo@1.2.3", true},
		{"dist tag keeps lockfile", "beta", "npm:foo@1.2.3-beta.1", true},
		{"non semver request keeps lockfile", "file:../foo", "file:../foo", true},
		{"undecodable resolution", "^1.0.0", "not a specifier", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := lockedResolutionAccepted(tc.request, tc.resolved); got != tc.want {
				t.Fatalf("lockedResolutionAccepted(%q, %q) = %v, want %v", tc.request, tc.resolved, got, tc.want)
			}
		})
	}
}

func TestIsVersionOrConstraint(t *testing.T) {
	tests := []struct {
		request string
		want    bool
	}{
		{"", true},
		{"*", true},
		{"1.2.3", true},
		{"^1.0.0", true},
		{">=1 <2", true},
		{"beta", false},
		{"latest", false},
		{"workspace:foo@*", false},
		{"github:user/repo", false},
	}
	for _, tc := range tests {
		if got := isVersionOrConstraint(tc.request); got != tc.want {
			t.Errorf("isVersionOrConstraint(%q) = %v, want %v", tc.request, got, tc.want)
		}
	}
}
