// Package k8s is the Kubernetes check pack: ten deterministic checks over the
// Facts the k8s scout collects (internal/scouts/k8s FactKeys). Importing the
// package registers them.
//
// Checks read Facts only. A missing, null or mistyped Fact means "unknown" and
// never produces a Finding.
package k8s
