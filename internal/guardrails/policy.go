package guardrails

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

type PolicyStage string

const (
	PolicyInput  PolicyStage = "model_input"
	PolicyOutput PolicyStage = "model_output"
	PolicyBoth   PolicyStage = "both"
)

type PolicyDecision string

const (
	PolicyAllow     PolicyDecision = "ALLOW"
	PolicyBlock     PolicyDecision = "BLOCK"
	PolicyUncertain PolicyDecision = "UNCERTAIN"
)

const maxPolicyRules = 96

var policyNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
var policyLabelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)

func ValidPolicyName(name string) bool {
	return policyNamePattern.MatchString(name)
}

type PolicyRule struct {
	ID         string         `json:"id"`
	Category   string         `json:"category"`
	Stage      PolicyStage    `json:"stage"`
	Action     PolicyDecision `json:"action"`
	Pattern    string         `json:"pattern"`
	MinMatches int            `json:"min_matches,omitempty"`
	Enabled    bool           `json:"enabled"`
}

type PolicyFinding struct {
	RuleID   string         `json:"rule_id"`
	Category string         `json:"category"`
	Action   PolicyDecision `json:"action"`
}

type compiledPolicyRule struct {
	PolicyRule
	pattern *regexp.Regexp
}

type CompiledRules []compiledPolicyRule

func CompilePolicyRules(rules []PolicyRule) (CompiledRules, error) {
	if len(rules) > maxPolicyRules {
		return nil, fmt.Errorf("at most %d rules are supported", maxPolicyRules)
	}
	ids := make(map[string]bool, len(rules))
	compiled := make(CompiledRules, 0, len(rules))
	for index, rule := range rules {
		if !policyNamePattern.MatchString(rule.ID) || !policyLabelPattern.MatchString(rule.Category) || ids[rule.ID] {
			return nil, fmt.Errorf("rule %d must have a unique ID and a valid category", index+1)
		}
		ids[rule.ID] = true
		if rule.Stage != PolicyInput && rule.Stage != PolicyOutput && rule.Stage != PolicyBoth {
			return nil, fmt.Errorf("rule %q has an invalid stage", rule.ID)
		}
		if rule.Action != PolicyBlock && rule.Action != PolicyUncertain {
			return nil, fmt.Errorf("rule %q must use BLOCK or UNCERTAIN", rule.ID)
		}
		if rule.MinMatches < 0 || rule.MinMatches > 32 || rule.Pattern == "" || len(rule.Pattern) > 2048 {
			return nil, fmt.Errorf("rule %q has an invalid pattern length or match threshold", rule.ID)
		}
		pattern, err := regexp.Compile(rule.Pattern)
		if err != nil || pattern.MatchString("") {
			return nil, fmt.Errorf("rule %q must use a valid regular expression that does not match empty text", rule.ID)
		}
		compiled = append(compiled, compiledPolicyRule{PolicyRule: rule, pattern: pattern})
	}
	return compiled, nil
}

func (rules CompiledRules) Inspect(ctx context.Context, stage PolicyStage, input string) (PolicyDecision, []PolicyFinding, error) {
	if stage != PolicyInput && stage != PolicyOutput {
		return PolicyUncertain, nil, errors.New("invalid inspection stage")
	}
	decision := PolicyAllow
	findings := make([]PolicyFinding, 0)
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return PolicyUncertain, nil, err
		}
		if !rule.Enabled || (rule.Stage != stage && rule.Stage != PolicyBoth) {
			continue
		}
		threshold := max(1, rule.MinMatches)
		matches := rule.pattern.FindAllStringIndex(input, threshold)
		if len(matches) < threshold {
			continue
		}
		findings = append(findings, PolicyFinding{RuleID: rule.ID, Category: rule.Category, Action: rule.Action})
		if decision != PolicyBlock {
			decision = rule.Action
		}
	}
	return decision, findings, ctx.Err()
}
