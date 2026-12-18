package k8s

import (
	"errors"
	"fmt"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// defaultConnector builds clients from a kubeconfig (explicit path, or the
// default loading rules) and the named context. With no kubeconfig at all,
// client-go falls back to the in-cluster service account.
func defaultConnector(kubeconfig, kubeContext string) (Clients, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: kubeContext})
	rc, err := cc.ClientConfig()
	if err != nil {
		return Clients{}, fmt.Errorf("loading kube config: %w", err)
	}
	hc, err := rest.HTTPClientFor(rc)
	if err != nil {
		return Clients{}, fmt.Errorf("building http client: %w", err)
	}
	kube, kubeErr := kubernetes.NewForConfigAndClient(rc, hc)
	dyn, dynErr := dynamic.NewForConfigAndClient(rc, hc)
	if err := errors.Join(kubeErr, dynErr); err != nil {
		return Clients{}, fmt.Errorf("building clients: %w", err)
	}
	name := kubeContext
	if name == "" {
		raw, _ := cc.RawConfig() // ClientConfig above already loaded and validated it
		name = raw.CurrentContext
	}
	return Clients{Context: name, Kube: kube, Dynamic: dyn}, nil
}
