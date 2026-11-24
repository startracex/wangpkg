package versioning

import (
	"testing"

	"github.com/Masterminds/semver/v3"
)

func TestNext(t *testing.T) {
	tests := []struct {
		name  string
		cur   string
		bump  Bump
		preid string
		want  string
	}{
		{name: "patch", cur: "1.2.3", bump: BumpPatch, want: "1.2.4"},
		{name: "minor", cur: "1.2.3", bump: BumpMinor, want: "1.3.0"},
		{name: "major", cur: "1.2.3", bump: BumpMajor, want: "2.0.0"},
		{name: "patch drops prerelease", cur: "1.2.3-alpha.0", bump: BumpPatch, want: "1.2.3"},
		{name: "prepatch", cur: "1.2.3", bump: BumpPrepatch, want: "1.2.4-0"},
		{name: "preminor with preid", cur: "1.2.3", bump: BumpPreminor, preid: "beta", want: "1.3.0-beta.0"},
		{name: "premajor", cur: "1.2.3", bump: BumpPremajor, want: "2.0.0-0"},
		{name: "premajor with preid", cur: "1.2.3", bump: BumpPremajor, preid: "alpha", want: "2.0.0-alpha.0"},
		{name: "prerelease without prerelease", cur: "1.2.3", bump: BumpPrerelease, want: "1.2.4-0"},
		{name: "prerelease increments", cur: "1.2.3-alpha.0", bump: BumpPrerelease, want: "1.2.3-alpha.1"},
		{name: "prerelease increments beyond nine", cur: "1.2.3-alpha.9", bump: BumpPrerelease, want: "1.2.3-alpha.10"},
		{name: "prerelease without number", cur: "1.2.3-alpha", bump: BumpPrerelease, want: "1.2.3-alpha.0"},
		{name: "prerelease switches channel", cur: "1.2.3-alpha.3", bump: BumpPrerelease, preid: "beta", want: "1.2.3-beta.0"},
		{name: "prerelease keeps channel", cur: "1.2.3-beta.3", bump: BumpPrerelease, preid: "beta", want: "1.2.3-beta.4"},
		{name: "metadata is dropped", cur: "1.2.3+build.5", bump: BumpPatch, want: "1.2.4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cur, err := semver.NewVersion(tt.cur)
			if err != nil {
				t.Fatalf("parse %q: %v", tt.cur, err)
			}
			got, err := Next(cur, tt.bump, tt.preid)
			if err != nil {
				t.Fatalf("Next: %v", err)
			}
			if got.String() != tt.want {
				t.Errorf("Next(%s, %s, %q) = %s, want %s", tt.cur, tt.bump, tt.preid, got, tt.want)
			}
		})
	}
}

func TestNextRejectsInvalidPreid(t *testing.T) {
	cur, err := semver.NewVersion("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	for _, preid := range []string{"alpha beta", "beta..0", "rc!"} {
		if _, err := Next(cur, BumpPrerelease, preid); err == nil {
			t.Errorf("Next with preid %q should fail", preid)
		}
	}
}

func TestParseBump(t *testing.T) {
	for _, name := range bumpNames {
		bump, ok := ParseBump(name)
		if !ok {
			t.Fatalf("ParseBump(%q) failed", name)
		}
		if bump.String() != name {
			t.Errorf("ParseBump(%q).String() = %q", name, bump.String())
		}
	}
	if _, ok := ParseBump("pre"); !ok {
		t.Error("ParseBump(pre) should be accepted")
	}
	if _, ok := ParseBump("1.2.3"); ok {
		t.Error("ParseBump(1.2.3) should fail")
	}
}
