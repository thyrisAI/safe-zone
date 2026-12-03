package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strings"

	"gorm.io/gorm"
	"thyris-sz/internal/auth"
	"thyris-sz/internal/guardrails"
	"thyris-sz/internal/models"
	"thyris-sz/internal/repository"
)

const policyAdminPermission = "guardrail-policies:admin"

type policySummary struct {
	Name     string `json:"name"`
	Revision int64  `json:"revision"`
	Enabled  bool   `json:"enabled"`
}

type policyConfig struct {
	policySummary
	Rules []guardrails.PolicyRule `json:"rules"`
}

type policyDecisionResponse struct {
	Decision guardrails.PolicyDecision  `json:"decision"`
	Risk     string                     `json:"risk"`
	Policy   string                     `json:"policy"`
	Revision int64                      `json:"revision,omitempty"`
	Stage    guardrails.PolicyStage     `json:"stage"`
	Reason   string                     `json:"reason,omitempty"`
	Findings []guardrails.PolicyFinding `json:"findings,omitempty"`
}

func RegisterGuardrailPolicies(mux *http.ServeMux) {
	mux.HandleFunc("GET /guardrail-policies", auth.RequireTokenPermission(policyAdminPermission, listGuardrailPolicies))
	mux.HandleFunc("GET /guardrail-policies/{name}", auth.RequireTokenPermission(policyAdminPermission, getGuardrailPolicy))
	mux.HandleFunc("PUT /guardrail-policies/{name}", auth.RequireTokenPermission(policyAdminPermission, putGuardrailPolicy))
	mux.HandleFunc("POST /guardrail-policies/{name}/inspect", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !guardrails.ValidPolicyName(name) {
			http.Error(w, "Invalid policy name", http.StatusBadRequest)
			return
		}
		auth.RequireTokenPermission("guardrail-policy:"+name+":inspect", inspectGuardrailPolicy)(w, r)
	})
}

func writePolicyJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func decodePolicyJSON(w http.ResponseWriter, r *http.Request, destination any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("expected a single JSON object")
	}
	return nil
}

func summarizePolicy(policy models.GuardrailPolicy) policySummary {
	return policySummary{Name: policy.Name, Revision: policy.Revision, Enabled: policy.Enabled}
}

func listGuardrailPolicies(w http.ResponseWriter, r *http.Request) {
	policies, err := repository.ListGuardrailPolicies(r.Context())
	if err != nil {
		http.Error(w, "Policy store unavailable", http.StatusServiceUnavailable)
		return
	}
	summaries := make([]policySummary, 0, len(policies))
	for _, policy := range policies {
		summaries = append(summaries, summarizePolicy(policy))
	}
	writePolicyJSON(w, http.StatusOK, summaries)
}

func getGuardrailPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := repository.GetGuardrailPolicy(r.Context(), r.PathValue("name"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		http.Error(w, "Policy not found", http.StatusNotFound)
		return
	}
	var rules []guardrails.PolicyRule
	if err != nil || json.Unmarshal([]byte(policy.RulesJSON), &rules) != nil {
		http.Error(w, "Policy store unavailable", http.StatusServiceUnavailable)
		return
	}
	writePolicyJSON(w, http.StatusOK, policyConfig{policySummary: summarizePolicy(policy), Rules: rules})
}

func putGuardrailPolicy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !guardrails.ValidPolicyName(name) {
		http.Error(w, "Invalid policy name", http.StatusBadRequest)
		return
	}
	var body struct {
		Revision *int64                  `json:"revision"`
		Enabled  *bool                   `json:"enabled"`
		Rules    []guardrails.PolicyRule `json:"rules"`
	}
	if err := decodePolicyJSON(w, r, &body, 2<<20); err != nil || body.Revision == nil ||
		*body.Revision < 0 || *body.Revision == math.MaxInt64 || body.Enabled == nil || body.Rules == nil {
		http.Error(w, "Expected revision, enabled, and rules", http.StatusBadRequest)
		return
	}
	if _, err := guardrails.CompilePolicyRules(body.Rules); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if *body.Enabled {
		active := false
		for _, rule := range body.Rules {
			active = active || rule.Enabled
		}
		if !active {
			http.Error(w, "An enabled policy requires at least one enabled rule", http.StatusBadRequest)
			return
		}
	}
	rules, err := json.Marshal(body.Rules)
	if err != nil {
		http.Error(w, "Could not encode policy rules", http.StatusInternalServerError)
		return
	}
	policy := models.GuardrailPolicy{
		Name: name, Revision: *body.Revision + 1, Enabled: *body.Enabled, RulesJSON: string(rules),
	}
	saved, err := repository.SaveGuardrailPolicy(r.Context(), *body.Revision, policy)
	if err != nil {
		http.Error(w, "Policy store unavailable", http.StatusServiceUnavailable)
		return
	}
	if !saved {
		http.Error(w, "Policy revision conflict", http.StatusConflict)
		return
	}
	recordManagement(r, models.AuditActionPolicySaved, fmt.Sprintf("%s revision %d", name, policy.Revision))
	status := http.StatusOK
	if *body.Revision == 0 {
		status = http.StatusCreated
	}
	writePolicyJSON(w, status, policyConfig{policySummary: summarizePolicy(policy), Rules: body.Rules})
}

func inspectGuardrailPolicy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Stage guardrails.PolicyStage `json:"stage"`
		Text  string                 `json:"text"`
	}
	if err := decodePolicyJSON(w, r, &body, 512<<10); err != nil || strings.TrimSpace(body.Text) == "" ||
		len(body.Text) > 64<<10 || (body.Stage != guardrails.PolicyInput && body.Stage != guardrails.PolicyOutput) {
		http.Error(w, "Expected model_input or model_output and non-empty text of up to 64 KiB", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	result := policyDecisionResponse{Policy: name, Stage: body.Stage, Decision: guardrails.PolicyUncertain, Risk: "UNCERTAIN"}
	policy, err := repository.GetGuardrailPolicy(r.Context(), name)
	if err != nil || !policy.Enabled {
		result.Reason = "policy_unavailable"
		writePolicyJSON(w, http.StatusServiceUnavailable, result)
		return
	}
	result.Revision = policy.Revision
	var rules []guardrails.PolicyRule
	if json.Unmarshal([]byte(policy.RulesJSON), &rules) != nil || rules == nil {
		result.Reason = "policy_invalid"
		writePolicyJSON(w, http.StatusServiceUnavailable, result)
		return
	}
	compiled, err := guardrails.CompilePolicyRules(rules)
	if err != nil {
		result.Reason = "policy_invalid"
		writePolicyJSON(w, http.StatusServiceUnavailable, result)
		return
	}
	decision, findings, err := compiled.Inspect(r.Context(), body.Stage, body.Text)
	if err != nil {
		result.Reason = "inspection_unavailable"
		writePolicyJSON(w, http.StatusServiceUnavailable, result)
		return
	}
	result.Decision, result.Findings = decision, findings
	switch decision {
	case guardrails.PolicyBlock:
		result.Risk = "UNSAFE"
	case guardrails.PolicyAllow:
		result.Risk = "SAFE"
	}
	log.Printf("[POLICY] inspected policy=%s revision=%d stage=%s decision=%s findings=%d", name, policy.Revision, body.Stage, decision, len(findings))
	writePolicyJSON(w, http.StatusOK, result)
}
