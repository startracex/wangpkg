package npmini

import (
	"reflect"
	"strings"
	"testing"
)

func TestReadAndParse(t *testing.T) {
	data := `# comment line
registry=https://registry.npmjs.org/

; another comment
color=false

cafile[]=a.pem
cafile[]=b.pem
`

	r := strings.NewReader(data)
	ni, err := Load(r)
	if err != nil {
		t.Fatalf("Read() failed: %v", err)
	}

	if val, ok := ni.Get("registry"); !ok || val != "https://registry.npmjs.org/" {
		t.Errorf("expected registry=https://registry.npmjs.org/, got %v %v", val, ok)
	}
	if val, ok := ni.Get("color"); !ok || val != "false" {
		t.Errorf("expected color=false, got %v %v", val, ok)
	}

	cafiles := ni.GetArray("cafile")
	expected := []string{"a.pem", "b.pem"}
	if !reflect.DeepEqual(cafiles, expected) {
		t.Fatalf("expected cafile=%v, got %v", expected, cafiles)
	}
}

func TestSetAndUpdate(t *testing.T) {
	ni := New()

	ni.Set("save", "true")
	if val, ok := ni.Get("save"); !ok || val != "true" {
		t.Errorf("expected save=true after Set, got %v %v", val, ok)
	}

	ni.Set("save", "false")
	if val, _ := ni.Get("save"); val != "false" {
		t.Errorf("expected save=false after update, got %s", val)
	}

	ni.SetArray("cafile", []string{"a.pem", "b.pem"})
	cafiles := ni.GetArray("cafile")
	expected := []string{"a.pem", "b.pem"}
	if !reflect.DeepEqual(cafiles, expected) {
		t.Fatalf("cafile mismatch: %v", cafiles)
	}
}

func TestDelete(t *testing.T) {
	ni := New()
	ni.Set("registry", "https://example.org/")
	ni.SetArray("cafile", []string{"a.pem", "b.pem"})

	ok := ni.Delete("registry")
	if !ok {
		t.Errorf("expected Delete to return true")
	}
	if ok := ni.Delete("registry"); ok {
		t.Errorf("expected second Delete to return false")
	}
	if _, ok := ni.Get("registry"); ok {
		t.Errorf("expected key 'registry' to be deleted")
	}
	ni.Delete("cafile")
	if _, ok := ni.Get("cafile"); ok {
		t.Errorf("expected key 'cafile' to be deleted")
	}
}

func TestOutput(t *testing.T) {
	ni := New()
	ni.Set("save", "true")
	ni.Set("registry", "https://r.npmjs.org")

	ni, _ = Load(ni.Bytes())
	if val, _ := ni.Get("save"); val != "true" {
		t.Errorf("expected save=true, got %s", val)
	}
	if val, _ := ni.Get("registry"); val != "https://r.npmjs.org" {
		t.Errorf("expected registry=https://r.npmjs.org, got %s", val)
	}
}

func TestQuotedValuesAreUnquoted(t *testing.T) {
	ni, err := Load(strings.NewReader("registry=\"https://registry.npmjs.org/\"\n_authToken=\"secret\"\ncafile[]=\"a.pem\"\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if val, _ := ni.Get("registry"); val != "https://registry.npmjs.org/" {
		t.Errorf("registry = %q, want the unquoted value", val)
	}
	if val := ni.GetArray("cafile"); !reflect.DeepEqual(val, []string{"a.pem"}) {
		t.Errorf("cafile = %v, want [a.pem]", val)
	}
	// Setting the same value again must not report a change.
	if ni.Set("registry", "https://registry.npmjs.org/") {
		t.Error("Set reported a change for an unchanged quoted value")
	}
}

func TestRedactedMasksCredentials(t *testing.T) {
	ni := New()
	ni.Set("registry", "https://registry.npmjs.org/")
	ni.Set("//registry.npmjs.org/:_authToken", "ns-token")
	ni.Set("//registry.npmjs.org/:_password", "ns-password")
	// Legacy root-level credentials must be masked as well.
	ni.Set("_authToken", "root-token")
	ni.Set("_auth", "root-auth")
	ni.Set("_password", "root-password")
	ni.Set("//registry.npmjs.org/:username", "alice")
	ni.Set("always-auth", "true")

	out := ni.Redacted()
	for _, secret := range []string{"ns-token", "ns-password", "root-token", "root-auth", "root-password"} {
		if strings.Contains(out, secret) {
			t.Fatalf("Redacted leaked %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "https://registry.npmjs.org/") || !strings.Contains(out, "alice") {
		t.Fatalf("Redacted dropped a public value:\n%s", out)
	}
	if val, _ := ni.Get("_authToken"); val != "root-token" {
		t.Errorf("Redacted mutated the original value: %q", val)
	}
}

func TestIsSecretKey(t *testing.T) {
	tests := map[string]bool{
		"//registry.npmjs.org/:_authToken": true,
		"//registry.npmjs.org/:_auth":      true,
		"//registry.npmjs.org/:_password":  true,
		"_authToken":                       true,
		"_auth":                            true,
		"_password":                        true,
		"_AUTHTOKEN":                       true,
		"_Authtoken":                       true,
		"registry":                         false,
		"always-auth":                      false,
		"//registry.npmjs.org/:username":   false,
		"//registry.npmjs.org/:certfile":   false,
		"my_auth_setting":                  false,
		"//registry.npmjs.org/:_authExtra": false,
	}
	for key, want := range tests {
		if got := IsSecretKey(key); got != want {
			t.Errorf("IsSecretKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestCloneKeepsShadowedKeys(t *testing.T) {
	ni, err := Load(strings.NewReader("cafile[]=a.pem\ncafile[]=b.pem\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := ni.Clone().GetArray("cafile"); !reflect.DeepEqual(got, []string{"a.pem", "b.pem"}) {
		t.Fatalf("Clone cafile = %v, want [a.pem b.pem]", got)
	}
}

func TestMerge(t *testing.T) {
	rc1 := New()
	rc1.Set("save", "true")
	rc1.Set("color", "auto")

	rc2 := New()
	rc2.Set("save", "false")
	rc2.Set("registry", "https://r.npmjs.org")
	rc2.SetArray("cafile", []string{"a.pem", "b.pem"})

	merged := New()
	merged.Merge(rc1, rc2)

	if val, _ := merged.Get("save"); val != "false" {
		t.Errorf("expected merged save=false, got %s", val)
	}
	if val, _ := merged.Get("registry"); val != "https://r.npmjs.org" {
		t.Errorf("expected merged registry=https://r.npmjs.org, got %s", val)
	}
	if _, ok := merged.Get("color"); !ok {
		t.Errorf("expected color key in merged config")
	}
	if val := merged.GetArray("cafile"); !reflect.DeepEqual(val, []string{"a.pem", "b.pem"}) {
		t.Errorf("expected merged cafile=[a.pem, b.pem], got %v", val)
	}
}
