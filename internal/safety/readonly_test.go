package safety

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestCleanTreeHasNoViolations(t *testing.T) {
	v, err := ScanReadOnly("testdata/clean")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatalf("expected no violations, got %v", v)
	}
}

func TestEmbeddedInterfacesAndPlainCalls(t *testing.T) {
	v, err := ScanReadOnly("testdata/blankname")
	if err != nil || len(v) != 0 {
		t.Fatalf("got %v %v", v, err)
	}
}

func TestDirtyTreeReportsEveryMutation(t *testing.T) {
	v, err := ScanReadOnly("testdata/dirty")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range v {
		got = append(got, x.String())
	}
	want := []string{
		"testdata/dirty/scout.go:7: interface method TerminateInstances (mutating verb Terminate)",
		"testdata/dirty/scout.go:12: interface method Delete (mutating verb Delete)",
		"testdata/dirty/scout.go:16: call TerminateInstances (mutating verb Terminate)",
		"testdata/dirty/scout.go:17: call Delete (mutating verb Delete)",
		"testdata/dirty/sub/deep.go:7: call PatchNamespace (mutating verb Patch)",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("violations (-want +got):\n%s", diff)
	}
}

func TestMutatingVerb(t *testing.T) {
	cases := map[string]string{
		"DeleteDBInstance": "Delete", "Delete": "Delete", "PutBucketPolicy": "Put",
		"CreateSnapshot": "Create", "ModifyDBInstance": "Modify", "UpdateService": "Update",
		"TerminateInstances": "Terminate", "StopInstances": "Stop", "RebootDBInstance": "Reboot",
		"Patch": "Patch", "Apply": "Apply", "ReplaceRoute": "Replace", "Evict": "Evict",
		"RemoveTags": "Remove", "Delete2": "Delete",
		// Not mutations: the verb must be a whole word.
		"Updated": "", "Stopwatch": "", "Creator": "", "DescribeDBInstances": "", "List": "", "Get": "",
		"": "",
	}
	for name, want := range cases {
		if got := mutatingVerb(name); got != want {
			t.Errorf("mutatingVerb(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestScanErrors(t *testing.T) {
	if _, err := ScanReadOnly("testdata/broken"); err == nil || !strings.Contains(err.Error(), "bad.go") {
		t.Fatalf("parse error should name the file, got %v", err)
	}
	if _, err := ScanReadOnly("testdata/does-not-exist"); err == nil {
		t.Fatal("missing root must be an error, not a silent pass")
	}
}

func TestImportsAliasesAndThirdPartyPackages(t *testing.T) {
	v, err := ScanReadOnly("testdata/imports")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 || v[0].Name != "DeleteDBInstance" {
		t.Fatalf("want only the third-party DeleteDBInstance call, got %v", v)
	}
}
