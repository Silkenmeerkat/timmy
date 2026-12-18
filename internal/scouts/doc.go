// Package scouts is the parent of Timmy's read-only scouts (aws, k8s,
// terraform). The test in this package enforces safety rule 2 over the whole
// tree: no scout may declare or call a mutating API.
package scouts
