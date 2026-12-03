package guardrails

import (
	"context"
	"testing"
)

func TestNamedPolicyStagesAndDecisionPriority(t *testing.T) {
	rules, err := CompilePolicyRules([]PolicyRule{
		{ID: "review", Category: "REVIEW", Stage: PolicyBoth, Action: PolicyUncertain, Enabled: true, Pattern: "review"},
		{ID: "passport", Category: "PII", Stage: PolicyInput, Action: PolicyBlock, Enabled: true, Pattern: `\bU[0-9]{8}\b`},
		{ID: "repeated-output", Category: "PII", Stage: PolicyOutput, Action: PolicyBlock, Enabled: true, Pattern: "secret", MinMatches: 2},
		{ID: "disabled", Category: "PII", Stage: PolicyBoth, Action: PolicyBlock, Pattern: "travel"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		stage    PolicyStage
		input    string
		decision PolicyDecision
		findings int
	}{
		{"general question", PolicyInput, "where do I find my passport number before travel?", PolicyAllow, 0},
		{"block beats uncertainty", PolicyInput, "review U00000000", PolicyBlock, 2},
		{"input rule skipped on output", PolicyOutput, "review U00000000", PolicyUncertain, 1},
		{"below threshold", PolicyOutput, "secret", PolicyAllow, 0},
		{"meets threshold", PolicyOutput, "secret secret", PolicyBlock, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, findings, err := rules.Inspect(context.Background(), tc.stage, tc.input)
			if err != nil || decision != tc.decision || len(findings) != tc.findings {
				t.Fatalf("got %s with %d findings and error %v", decision, len(findings), err)
			}
		})
	}
}

func TestCompilePolicyRejectsInvalidRegexAndDuplicateRules(t *testing.T) {
	rule := PolicyRule{ID: "rule", Category: "PII", Stage: PolicyBoth, Action: PolicyBlock, Pattern: "["}
	if _, err := CompilePolicyRules([]PolicyRule{rule}); err == nil {
		t.Fatal("invalid pattern was accepted")
	}
	rule.Pattern = "test"
	if _, err := CompilePolicyRules([]PolicyRule{rule, rule}); err == nil {
		t.Fatal("duplicate rule ID was accepted")
	}
}
