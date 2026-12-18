package k8s

import (
	"os"
	"path/filepath"
	"testing"
)

const testKubeconfig = `apiVersion: v1
kind: Config
current-context: alpha
clusters:
- name: c1
  cluster: {server: "https://127.0.0.1:1"}
users:
- name: u1
  user: {token: not-a-real-token}
contexts:
- name: alpha
  context: {cluster: c1, user: u1}
- name: beta
  context: {cluster: c1, user: u1}
`

func writeKubeconfig(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(p, []byte(testKubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaultConnectorNamesTheContext(t *testing.T) {
	kc := writeKubeconfig(t)
	for _, tc := range []struct{ ask, want string }{{"beta", "beta"}, {"", "alpha"}} {
		c, err := defaultConnector(kc, tc.ask)
		if err != nil {
			t.Fatalf("context %q: %v", tc.ask, err)
		}
		if c.Context != tc.want {
			t.Errorf("context %q: Context = %q, want %q", tc.ask, c.Context, tc.want)
		}
		if c.Kube == nil || c.Dynamic == nil {
			t.Errorf("context %q: clients not built", tc.ask)
		}
	}
}

func TestDefaultConnectorUnknownContext(t *testing.T) {
	if _, err := defaultConnector(writeKubeconfig(t), "nope"); err == nil {
		t.Fatal("want an error for an unknown context")
	}
}

func TestDefaultConnectorWithoutAnyConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUBECONFIG", "")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := defaultConnector("", ""); err == nil {
		t.Fatal("want an error when there is no kubeconfig and no in-cluster environment")
	}
}

func TestDefaultConnectorBadKubeconfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "kc")
	if err := os.WriteFile(p, []byte("{{{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := defaultConnector(p, ""); err == nil {
		t.Fatal("want an error for an unparsable kubeconfig")
	}
}

func TestDefaultConnectorRejectsUnusableTLSAndServer(t *testing.T) {
	for name, cluster := range map[string]string{
		"bad CA":     `{server: "https://127.0.0.1:1", certificate-authority-data: "bm90LWEtY2VydA=="}`,
		"bad server": `{server: "https://[::1"}`,
	} {
		cfg := "apiVersion: v1\nkind: Config\ncurrent-context: x\nclusters: [{name: c, cluster: " + cluster + "}]\n" +
			"users: [{name: u, user: {token: t}}]\ncontexts: [{name: x, context: {cluster: c, user: u}}]\n"
		p := filepath.Join(t.TempDir(), "kc")
		if err := os.WriteFile(p, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := defaultConnector(p, ""); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
