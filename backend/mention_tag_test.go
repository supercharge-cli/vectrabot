package main

import "testing"

// A tag is only the agent's name, without braces. A name with spaces must not
// swallow the words that follow it, or "ask @Code Review what changed" would
// match a longer name than the person meant.
func TestMentionInMatchesNamesWithSpaces(t *testing.T) {
	review := mention{ID: "r", Name: "Code Review", Kind: "Bot"}
	code := mention{ID: "c", Name: "Code", Kind: "Bot"}
	cases := []struct {
		text  string
		who   mention
		match bool
	}{
		{"ask @Code Review what changed", review, true},
		{"ask @Code Review what changed", code, false},
		{"@code review please", review, true},
		{"mention @CodeReview not this", review, false},
		{"nothing tagged here", review, false},
		{"ask @{Code Review} the old way", review, true},
		{"ask @Code Review, then stop", review, true},
	}
	all := []mention{review, code}
	for _, c := range cases {
		if got := mentionIn(c.text, c.who, all); got != c.match {
			t.Errorf("mentionIn(%q, %q) = %v, want %v", c.text, c.who.Name, got, c.match)
		}
	}
}

// The label the picker shows is the bare tag, so the composer never inserts
// braces a person would have to read around.
func TestMentionLabelsHaveNoBraces(t *testing.T) {
	h := newBotHub(t.TempDir(), openBotStore(t.TempDir(), nil), newEventHub())
	for _, m := range h.mentions() {
		if len(m.Label) < 2 || m.Label[0] != '@' {
			t.Fatalf("label %q does not start with @", m.Label)
		}
		if containsAny(m.Label, "{", "}") {
			t.Fatalf("label %q keeps braces", m.Label)
		}
	}
}

func containsAny(s string, parts ...string) bool {
	for _, p := range parts {
		for i := 0; i+len(p) <= len(s); i++ {
			if s[i:i+len(p)] == p {
				return true
			}
		}
	}
	return false
}
