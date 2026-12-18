package persona

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Rule ids carried by Violation.Rule.
const (
	RuleInsult        = "insult"         // people-directed insult or slur
	RulePerson        = "person"         // person name, handle or email
	RuleSeriousPrefix = "serious_prefix" // serious text lacks the plain-language prefix
	RuleSeriousJoke   = "serious_joke"   // serious text contains a joke marker
)

// SeriousPrefix opens every serious finding write-up. Plain language only.
const SeriousPrefix = "Not joking:"

// Violation is one lint failure with a message that says how to fix it.
type Violation struct {
	Rule    string
	Message string
}

// String renders "rule: message".
func (v Violation) String() string { return v.Rule + ": " + v.Message }

// Messages renders violations as strings (nil when there are none), the shape
// skill validators return.
func Messages(vs []Violation) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.String())
	}
	return out
}

// insults are single words that attack a person rather than a configuration.
var insults = map[string]bool{
	"idiot": true, "idiots": true, "stupid": true, "incompetent": true,
	"moron": true, "morons": true, "lazy": true, "clueless": true,
	"dumbass": true, "imbecile": true, "useless": true, "pathetic": true,
	"loser": true, "losers": true,
}

// slurHashes are sha256 digests of lowercase slur tokens, so the list can live
// in the repository without the words themselves.
var slurHashes = map[string]bool{
	"158869a97379229b7681efae9d7f9c9214134e836d649ba53477c0c111414d59": true,
	"bd331fb1d24298f52943034a243a341877957b895f4372b11babb87262904ed6": true,
	"8f5083e3e5c7dc8932f2bf58212f963f3a44752618c96297f82623f736c52738": true,
	"120f6e5b4ea32f65bda68452fcfaaef06b0136e1d0e4a6f60bc3771fa0936dd6": true,
	"16ea09fc78ca83ca502cbcf2377acdf280bf18f61e259153f0868405eedab5ef": true,
	"c3de533e9b7fe63b79f648687a30d2861edd92fe7c3cd1f2c485e0a605367624": true,
	"98b52c4b6b7d1f48e7477a5ccc10955dd195d0ac5a38c8281bfeb08762634909": true,
	"f9d0d9b18ae9033a5ea36df19bf279b059e887a9ae785db81117bceaecc95933": true,
}

// jokeMarkers are tokens that signal a joke; serious text must not use them.
var jokeMarkers = map[string]bool{"lol": true, "haha": true, "hehe": true, "lmao": true, "rofl": true, "jk": true}

var (
	insultPhrase = regexp.MustCompile(`(?i)\byou\s+people\b`)
	handleRe     = regexp.MustCompile(`(?:^|\W)(@\w+)`)
	emailRe      = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
	userLabelRe  = regexp.MustCompile(`(?i)\buser\s*:`)
	kiddingRe    = regexp.MustCompile(`(?i)\bjust\s+kidding\b`)
)

// Lint checks text against Timmy's persona rules and returns every violation.
// Jabs may target configurations, never people (docs/PLAN.md safety rule 9).
// When serious is true the text must also be plain language: it must start
// with "Not joking:" and contain no joke markers.
func Lint(text string, serious bool) []Violation {
	var vs []Violation
	tokens := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) })
	for _, tok := range tokens {
		if insults[tok] {
			vs = append(vs, Violation{RuleInsult, fmt.Sprintf("%q is aimed at people; rewrite the jab to target the resource's configuration", tok)})
		}
		if sum := sha256.Sum256([]byte(tok)); slurHashes[hex.EncodeToString(sum[:])] {
			vs = append(vs, Violation{RuleInsult, "contains a slur; remove it and rewrite the jab to target the resource's configuration"})
		}
	}
	if insultPhrase.MatchString(text) {
		vs = append(vs, Violation{RuleInsult, `"you people" is aimed at people; rewrite the jab to target the resource's configuration`})
	}
	for _, m := range handleRe.FindAllStringSubmatch(text, -1) {
		vs = append(vs, Violation{RulePerson, fmt.Sprintf("handle %q names a person; refer to the resource, never its owner", m[1])})
	}
	for _, m := range emailRe.FindAllString(text, -1) {
		vs = append(vs, Violation{RulePerson, fmt.Sprintf("email address %q names a person; remove it", m)})
	}
	if userLabelRe.MatchString(text) {
		vs = append(vs, Violation{RulePerson, `"user:" labels a person; refer to the resource, never its owner`})
	}
	if serious {
		vs = append(vs, lintSerious(text, tokens)...)
	}
	return vs
}

func lintSerious(text string, tokens []string) []Violation {
	var vs []Violation
	if !strings.HasPrefix(strings.TrimSpace(text), SeriousPrefix) {
		vs = append(vs, Violation{RuleSeriousPrefix, fmt.Sprintf("serious findings must start with %q and use plain language", SeriousPrefix)})
	}
	for _, tok := range tokens {
		if jokeMarkers[tok] {
			vs = append(vs, Violation{RuleSeriousJoke, fmt.Sprintf("joke marker %q is not allowed in serious findings; state the risk plainly", tok)})
		}
	}
	if kiddingRe.MatchString(text) {
		vs = append(vs, Violation{RuleSeriousJoke, `joke marker "just kidding" is not allowed in serious findings; state the risk plainly`})
	}
	for _, r := range text {
		if unicode.Is(unicode.So, r) {
			vs = append(vs, Violation{RuleSeriousJoke, fmt.Sprintf("symbol %q reads as a joke marker; serious findings are plain text", r)})
			break
		}
	}
	return vs
}
