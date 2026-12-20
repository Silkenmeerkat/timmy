// Package githubaction is `timmy action`: Timmy as a Docker GitHub Action.
//
// It reads the action's inputs from the INPUT_* variables the runner sets,
// runs the scan in-process, writes the SARIF file and step outputs, and keeps
// one pull request comment up to date. It only ever calls the issue comments
// endpoints of the GitHub API: it never touches code, branches or checks, and
// the scan it runs is the same read-only one as `timmy scan`.
package githubaction
