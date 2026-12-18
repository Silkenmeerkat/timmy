package persona

import (
	"strings"
	"testing"
)

func TestLint(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		serious bool
		rules   []string // expected rule ids, in order
		mention string   // substring expected in the first violation message
	}{
		{name: "clean jab", text: "Your backups are a rumor. Set retention to 7 days."},
		{name: "clean serious", text: "Not joking: the bucket is public. Block public access.", serious: true},
		{name: "insult idiot", text: "Whoever set this is an idiot.", rules: []string{RuleInsult}, mention: "idiot"},
		{name: "insult uppercase", text: "STUPID config.", rules: []string{RuleInsult}, mention: "stupid"},
		{name: "insult incompetent", text: "Incompetent defaults.", rules: []string{RuleInsult}, mention: "incompetent"},
		{name: "insult moron", text: "What a moron move.", rules: []string{RuleInsult}, mention: "moron"},
		{name: "insult lazy", text: "Lazy ops.", rules: []string{RuleInsult}, mention: "lazy"},
		{name: "insult clueless", text: "Clueless.", rules: []string{RuleInsult}, mention: "clueless"},
		{name: "insult phrase", text: "You people never patch.", rules: []string{RuleInsult}, mention: "you people"},
		{name: "insult phrase extra space", text: "You   people never patch.", rules: []string{RuleInsult}, mention: "you people"},
		{name: "word boundary respected", text: "The stupidity-free idiotproof config."},
		{name: "hashed slur", text: "What a retarded setup.", rules: []string{RuleInsult}, mention: "slur"},
		{name: "two insults", text: "idiot and moron", rules: []string{RuleInsult, RuleInsult}},
		{name: "handle", text: "Ask @dave about it.", rules: []string{RulePerson}, mention: "@dave"},
		{name: "handle at start", text: "@dave did this.", rules: []string{RulePerson}, mention: "@dave"},
		{name: "user prefix", text: "Created by user: alice", rules: []string{RulePerson}, mention: "user:"},
		{name: "user prefix upper", text: "USER : alice", rules: []string{RulePerson}, mention: "user:"},
		{name: "email", text: "Contact bob@example.com now.", rules: []string{RulePerson}, mention: "bob@example.com"},
		{name: "users word is fine", text: "All users: none. Fine.", rules: nil},
		{name: "serious needs prefix", text: "The bucket is public.", serious: true, rules: []string{RuleSeriousPrefix}, mention: "Not joking:"},
		{name: "serious prefix after whitespace", text: "  Not joking: it is public.", serious: true},
		{name: "serious prefix must be at start", text: "Hey. Not joking: public.", serious: true, rules: []string{RuleSeriousPrefix}},
		{name: "serious joke marker", text: "Not joking: lol public bucket.", serious: true, rules: []string{RuleSeriousJoke}, mention: "lol"},
		{name: "serious joke marker haha", text: "Not joking: Haha, public bucket.", serious: true, rules: []string{RuleSeriousJoke}, mention: "haha"},
		{name: "serious joke emoji", text: "Not joking: public bucket 😂", serious: true, rules: []string{RuleSeriousJoke}},
		{name: "serious phrase marker", text: "Not joking: just kidding about the bucket.", serious: true, rules: []string{RuleSeriousJoke}, mention: "just kidding"},
		{name: "joke marker ok when not serious", text: "lol your bucket."},
		{name: "prefix not needed when not serious", text: "Public bucket."},
		{name: "empty text", text: "", rules: nil},
		{name: "empty serious", text: "", serious: true, rules: []string{RuleSeriousPrefix}},
		{name: "serious plus insult", text: "Idiot.", serious: true, rules: []string{RuleInsult, RuleSeriousPrefix}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Lint(tc.text, tc.serious)
			var rules []string
			for _, v := range got {
				rules = append(rules, v.Rule)
				if v.Message == "" {
					t.Errorf("violation %q has an empty message", v.Rule)
				}
			}
			if strings.Join(rules, ",") != strings.Join(tc.rules, ",") {
				t.Fatalf("rules = %v, want %v (violations: %+v)", rules, tc.rules, got)
			}
			if tc.mention != "" && !strings.Contains(strings.ToLower(got[0].Message), strings.ToLower(tc.mention)) {
				t.Errorf("message %q does not mention %q", got[0].Message, tc.mention)
			}
		})
	}
}

func TestViolationString(t *testing.T) {
	v := Violation{Rule: RuleInsult, Message: "bad"}
	if got := v.String(); got != "insult: bad" {
		t.Errorf("String() = %q", got)
	}
}

func TestMessages(t *testing.T) {
	got := Messages(Lint("idiot @dave", false))
	if len(got) != 2 || !strings.HasPrefix(got[0], "insult: ") || !strings.HasPrefix(got[1], "person: ") {
		t.Errorf("Messages = %v", got)
	}
	if Messages(nil) != nil {
		t.Errorf("Messages(nil) should be nil")
	}
}

func TestLintReportsEveryPersonOccurrence(t *testing.T) {
	got := Lint("ask @dave and @erin, or mail a@b.com and c@d.org", false)
	if len(got) != 4 {
		t.Errorf("got %d violations %v, want 4 (two handles, two emails)", len(got), got)
	}
}
