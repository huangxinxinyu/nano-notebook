package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/huangxinxinyu/nano-notebook/internal/models"
)

func TestResearchPlanningContextSuppliesCurrentDateWithoutInventingScope(t *testing.T) {
	got := researchPlanningContext(time.Date(2026, 8, 22, 23, 30, 0, 0, time.UTC), "Asia/Shanghai")
	for _, required := range []string{"2026-08-23", "Asia/Shanghai", "does not create a date cutoff"} {
		if !strings.Contains(got, required) {
			t.Fatalf("planning context missing %q: %s", required, got)
		}
	}
}

func TestValidateResearchPlanJSONNormalizesScopeListFromModel(t *testing.T) {
	raw := `{
		"title":"Harness research",
		"objective":"Produce a decision report",
		"scope":["Current public implementations","DeepSeek, Claude Code, and Codex"],
		"research_questions":["How do their loops differ?"],
		"investigation_tracks":["Official source code"],
		"source_strategy":["Prefer current primary sources"],
		"analysis_method":["Compare shared dimensions"],
		"deliverable_outline":["Executive summary"],
		"completion_criteria":["Material claims are read-backed"],
		"clarifying_questions":[]
	}`

	canonical, err := ValidateResearchPlanJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	var plan map[string]any
	if err := json.Unmarshal(canonical, &plan); err != nil {
		t.Fatal(err)
	}
	if got, ok := plan["scope"].(string); !ok || got != "Current public implementations\nDeepSeek, Claude Code, and Codex" {
		t.Fatalf("scope=%#v", plan["scope"])
	}
}

func TestResearchPlannerFinalAcceptsAFencedOrIntroducedPlan(t *testing.T) {
	plan := `{"title":"T","objective":"O","scope":"S","research_questions":["Q"],"investigation_tracks":["I"],"source_strategy":["S"],"analysis_method":["A"],"deliverable_outline":["D"],"completion_criteria":["C"],"clarifying_questions":[]}`
	runtime := &ResearchPlanningRuntime{}
	for _, text := range []string{plan, "```json\n" + plan + "\n```", "以下是研究计划：\n\n" + plan} {
		prepared, err := runtime.PrepareDecisionResponse(context.Background(), Execution{}, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: text}})
		if err != nil || !strings.HasPrefix(prepared.Final.Text, "{") {
			t.Fatalf("text=%q prepared=%+v err=%v", text, prepared.Final, err)
		}
	}
	_, err := runtime.PrepareDecisionResponse(context.Background(), Execution{}, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: "我还需要再搜索一下。"}})
	if err == nil || !strings.Contains(err.Error(), `began with "我还需要再搜索一下。"`) {
		t.Fatalf("err=%v", err)
	}
}

func TestResearchPlanAcceptsCommonListShapesAndNamesTheRest(t *testing.T) {
	plan := func(analysis string) string {
		return `{"title":"T","objective":"O","scope":"S","research_questions":["Q"],"investigation_tracks":"One track","source_strategy":{"papers":"Read primary papers","docs":"Official docs"},"analysis_method":` + analysis + `,"deliverable_outline":["D"],"completion_criteria":["C"],"clarifying_questions":[]}`
	}
	canonical, err := ValidateResearchPlanJSON(plan(`[{"dimension":"cost","approach":"compare latency"},"Contrast failures"]`))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(canonical, &got)
	if tracks := got["investigation_tracks"].([]any); len(tracks) != 1 || tracks[0] != "One track" {
		t.Fatalf("tracks=%v", tracks)
	}
	if sources := got["source_strategy"].([]any); len(sources) != 1 || sources[0] != "docs: Official docs; papers: Read primary papers" {
		t.Fatalf("sources=%v", sources)
	}
	if methods := got["analysis_method"].([]any); len(methods) != 2 || methods[0] != "approach: compare latency; dimension: cost" {
		t.Fatalf("methods=%v", methods)
	}
	if _, err := ValidateResearchPlanJSON(plan(`42`)); err == nil || !strings.Contains(err.Error(), "analysis_method must be an array of strings, got a number") {
		t.Fatalf("err=%v", err)
	}
	if _, err := ValidateResearchPlanJSON(`{"title":"T","objective":"O"}`); err == nil || !strings.Contains(err.Error(), "missing [analysis_method") {
		t.Fatalf("err=%v", err)
	}
	broken := `{"title":"比较 "Fishing for Answers" 的结论","objective":"O"}`
	if _, err := ValidateResearchPlanJSON(broken); err == nil || !strings.Contains(err.Error(), "near") || !strings.Contains(err.Error(), "Fishing") {
		t.Fatalf("err=%v", err)
	}
}

func TestPlannerV16RequiresDecisionLinkedResearchQuestions(t *testing.T) {
	runtime := &ResearchPlanningRuntime{}
	plan := func(questions string) models.ModelDecision {
		return models.ModelDecision{Final: &models.FinalDraft{Text: `{"title":"t","objective":"o","scope":"s","research_questions":` + questions +
			`,"investigation_tracks":["i"],"source_strategy":["s"],"analysis_method":["a"],"deliverable_outline":["d"],"completion_criteria":["c"],"clarifying_questions":[]}`}}
	}
	loose := plan(`["Q1: What are the approaches?","Q2: Does it hurt? — Decides: whether to build retrieval"]`)
	if _, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@15"}, CheckpointPrefix{}, loose); err != nil {
		t.Fatalf("planner v15 was held to the decision test: %v", err)
	}
	_, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@16"}, CheckpointPrefix{}, loose)
	if err == nil || !strings.Contains(err.Error(), "Q1 lacks Decides: and Settled by:") || !strings.Contains(err.Error(), "Q2 lacks Settled by:") {
		t.Fatalf("err=%v", err)
	}
	linked := plan(`["Q1: Does it hurt? — Decides: whether to build retrieval — Settled by: an independent replication"]`)
	if _, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@16"}, CheckpointPrefix{}, linked); err != nil {
		t.Fatalf("linked plan rejected: %v", err)
	}
}

var _ ModelUsageRuntime = (*ResearchPlanningRuntime)(nil)
