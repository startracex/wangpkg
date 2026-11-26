package chainerr

import (
	"errors"
	"strings"
	"testing"
)

func TestAnnotateStaircase(t *testing.T) {
	t.Parallel()
	cause := errors.New("parse document of leaf-pkg: bad scripts")
	err := Annotate("resolve", "leaf-pkg@^1.0.0", cause)
	err = Annotate("resolve", "@scope/mid-b@^2.0.0", err)
	err = Annotate("resolve", "@scope/mid-a@^2.0.0", err)
	err = Annotate("resolve", "docs-site@^1.0.0", err)
	err = Annotate("resolve", "app-root", err)

	var re *Error
	if !errors.As(err, &re) {
		t.Fatalf("want *Error, got %T", err)
	}
	want := []string{
		"app-root",
		"docs-site@^1.0.0",
		"@scope/mid-a@^2.0.0",
		"@scope/mid-b@^2.0.0",
		"leaf-pkg@^1.0.0",
	}
	if strings.Join(re.Path, "|") != strings.Join(want, "|") {
		t.Fatalf("Path = %v", re.Path)
	}

	msg := err.Error()
	wantMsg := strings.Join([]string{
		"failed to resolve leaf-pkg@^1.0.0: parse document of leaf-pkg: bad scripts",
		"  app-root",
		"  └─ docs-site@^1.0.0",
		"      └─ @scope/mid-a@^2.0.0",
		"          └─ @scope/mid-b@^2.0.0",
		"              └─ leaf-pkg@^1.0.0",
	}, "\n")
	if msg != wantMsg {
		t.Fatalf("Error()\n got: %q\nwant: %q", msg, wantMsg)
	}
}

func TestAnnotateDedupesConsecutive(t *testing.T) {
	t.Parallel()
	err := Annotate("install", "pkg@1", errors.New("boom"))
	err = Annotate("install", "pkg@1", err)
	var re *Error
	if !errors.As(err, &re) {
		t.Fatal(err)
	}
	if len(re.Path) != 1 || re.Op != "install" {
		t.Fatalf("%#v", re)
	}
}
