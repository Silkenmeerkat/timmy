package aws

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const policyFile = "../../../docs/iam/timmy-readonly-policy.json"

// iamPrefix maps each narrow client interface to its IAM service prefix.
// Adding an interface without listing it here fails the test on purpose: the
// policy must be reviewed whenever the scout learns a new API call.
var iamPrefix = map[string]string{
	"rdsAPI": "rds", "s3API": "s3", "s3controlAPI": "s3", "asgAPI": "autoscaling",
	"instancesAPI": "ec2", "ebsAPI": "ec2", "networkAPI": "ec2", "backupAPI": "backup",
	"elasticacheAPI": "elasticache", "acmAPI": "acm", "route53API": "route53",
	"cloudwatchAPI": "cloudwatch", "iamAPI": "iam",
	// stsAPI is deliberately absent: sts:GetCallerIdentity needs no permission.
}

// iamActionName translates SDK operation names that differ from IAM action names.
var iamActionName = map[string]string{
	"s3:ListBuckets":                     "s3:ListAllMyBuckets",
	"s3:GetPublicAccessBlock":            "s3:GetBucketPublicAccessBlock",
	"s3:GetBucketEncryption":             "s3:GetEncryptionConfiguration",
	"s3:GetBucketLifecycleConfiguration": "s3:GetLifecycleConfiguration",
	"s3:GetObjectLockConfiguration":      "s3:GetBucketObjectLockConfiguration",
}

// s3controlActionName covers the account-level call, whose IAM name differs.
const s3controlGetPAB = "s3:GetAccountPublicAccessBlock"

func interfaceMethods(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			it, ok := ts.Type.(*ast.InterfaceType)
			if !ok {
				return true
			}
			out[ts.Name.Name] = nil
			for _, m := range it.Methods.List {
				for _, name := range m.Names {
					out[ts.Name.Name] = append(out[ts.Name.Name], name.Name)
				}
			}
			return true
		})
	}
	return out
}

type policyDoc struct {
	Version   string
	Statement []struct {
		Sid      string
		Effect   string
		Action   []string
		Resource string
	}
}

func TestPolicyCoversExactlyTheCallsUsed(t *testing.T) {
	var want []string
	for iface, methods := range interfaceMethods(t) {
		if iface == "stsAPI" || iface == "ec2API" {
			continue // sts needs no permission; ec2API only embeds the others
		}
		prefix, ok := iamPrefix[iface]
		if !ok {
			t.Errorf("interface %s has no entry in iamPrefix; add it and update docs/iam/timmy-readonly-policy.json", iface)
			continue
		}
		for _, m := range methods {
			action := prefix + ":" + m
			if iface == "s3controlAPI" {
				action = s3controlGetPAB
			}
			if mapped, ok := iamActionName[action]; ok {
				action = mapped
			}
			want = append(want, action)
		}
	}
	slices.Sort(want)

	b, err := os.ReadFile(policyFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc policyDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != "2012-10-17" || len(doc.Statement) == 0 {
		t.Fatalf("not an IAM policy document: %+v", doc)
	}
	var got []string
	for _, s := range doc.Statement {
		if s.Effect != "Allow" || s.Resource != "*" {
			t.Errorf("statement %s must be Allow on *: %+v", s.Sid, s)
		}
		got = append(got, s.Action...)
	}
	slices.Sort(got)
	for _, a := range got {
		if strings.Contains(a, "*") {
			t.Errorf("wildcard action %q: list actions exactly", a)
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("policy actions differ from the API calls the scout makes (-code +policy):\n%s", diff)
	}
}
