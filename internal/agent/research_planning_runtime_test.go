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
	for _, required := range []string{"2026-08-23", "does not create a date cutoff"} {
		if !strings.Contains(got, required) {
			t.Fatalf("planning context missing %q: %s", required, got)
		}
	}
	if strings.Contains(got, "Asia/Shanghai") || strings.Contains(got, "Shanghai") {
		t.Fatalf("planning context names the time zone: %s", got)
	}
	if got := researchPlanningContext(time.Date(2026, 8, 22, 23, 30, 0, 0, time.UTC), "America/Los_Angeles"); !strings.Contains(got, "2026-08-22") {
		t.Fatalf("planning context ignores the time zone's date: %s", got)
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

func TestPlannerAcceptsResearchQuestionsHoweverTheyLabelTheDecision(t *testing.T) {
	runtime := &ResearchPlanningRuntime{}
	plan := func(questions string) models.ModelDecision {
		return models.ModelDecision{Final: &models.FinalDraft{Text: `{"title":"t","objective":"o","scope":"s","research_questions":` + questions +
			`,"investigation_tracks":["i"],"source_strategy":["s"],"analysis_method":["a"],"deliverable_outline":["d"],"completion_criteria":["c"],"clarifying_questions":[]}`}}
	}
	for _, questions := range []string{
		`["Q1: Does it hurt? — Decides: whether to build retrieval — Settled by: an independent replication"]`,
		`["Q1: 中产有多少？——Decides：是否进入——Settled by：两个独立来源"]`,
		`["Q1: What are the approaches?","Q2: Does it hurt? — Decides: whether to build retrieval"]`,
	} {
		for _, planner := range []string{"research.planner@15", "research.planner@16", "research.planner@20"} {
			prepared, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: planner}, CheckpointPrefix{}, plan(questions))
			if err != nil || prepared.Final == nil || !strings.Contains(prepared.Final.Text, "research_questions") {
				t.Fatalf("%s rejected %s: %v", planner, questions, err)
			}
		}
	}
}

var _ ModelUsageRuntime = (*ResearchPlanningRuntime)(nil)

const submittedPlanArguments = `{"title":"T","objective":"O","scope":"S","research_questions":["Q1: q — Decides: d — Settled by: s"],"investigation_tracks":["I"],"source_strategy":["S"],"analysis_method":["A"],"deliverable_outline":["D"],"completion_criteria":["C"]}`

func TestPlannerV21TurnsASubmittedPlanIntoTheFinal(t *testing.T) {
	runtime := &ResearchPlanningRuntime{}
	v21 := Execution{AgentConfigID: "research.planner@21"}
	submit := func(actions ...models.ActionProposal) models.ModelDecision {
		return models.ModelDecision{Proposal: &models.ActionProposalBatch{Actions: actions}}
	}
	withExtras := strings.TrimSuffix(submittedPlanArguments, "}") + `,"clarifying_questions":["x"],"notes":"dropped"}`
	for name, decision := range map[string]models.ModelDecision{
		"alone":            submit(models.ActionProposal{Name: submitResearchPlanActionName, Input: json.RawMessage(submittedPlanArguments)}),
		"with a search":    submit(models.ActionProposal{Name: "web_search", Input: json.RawMessage(`{"queries":["x"]}`)}, models.ActionProposal{Name: submitResearchPlanActionName, Input: json.RawMessage(submittedPlanArguments)}),
		"with extra field": submit(models.ActionProposal{Name: submitResearchPlanActionName, Input: json.RawMessage(withExtras)}),
	} {
		prepared, err := runtime.PrepareDecisionResponse(context.Background(), v21, CheckpointPrefix{}, decision)
		if err != nil || prepared.Proposal != nil || prepared.Final == nil {
			t.Fatalf("%s: prepared=%+v err=%v", name, prepared, err)
		}
		if _, err := ValidateResearchPlanJSON(prepared.Final.Text); err != nil || !strings.Contains(prepared.Final.Text, `"clarifying_questions":[]`) || strings.Contains(prepared.Final.Text, "dropped") {
			t.Fatalf("%s: final=%s err=%v", name, prepared.Final.Text, err)
		}
	}

	_, err := runtime.PrepareDecisionResponse(context.Background(), v21, CheckpointPrefix{}, submit(models.ActionProposal{Name: submitResearchPlanActionName, Input: json.RawMessage(`{"title":"T","objective":"O"}`)}))
	if err == nil || !strings.Contains(err.Error(), "missing [analysis_method") || !strings.Contains(err.Error(), "call submit_research_plan again") {
		t.Fatalf("err=%v", err)
	}

	search := submit(models.ActionProposal{Name: "web_search", Input: json.RawMessage(`{"queries":["x"]}`)})
	if prepared, err := runtime.PrepareDecisionResponse(context.Background(), v21, CheckpointPrefix{}, search); err != nil || prepared.Proposal == nil {
		t.Fatalf("a search must pass through: prepared=%+v err=%v", prepared, err)
	}
}

func TestPlannerV21AcceptsAPlanWrittenAsTextWithTheSubmitFields(t *testing.T) {
	runtime := &ResearchPlanningRuntime{}
	prepared, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@21"}, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: "```json\n" + submittedPlanArguments + "\n```"}})
	if err != nil || prepared.Final == nil || !strings.Contains(prepared.Final.Text, `"clarifying_questions":[]`) {
		t.Fatalf("prepared=%+v err=%v", prepared, err)
	}
	_, err = runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@21"}, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: "# Phase 2 — Settle intent\n\nThe plan is…"}})
	if err == nil || !strings.Contains(err.Error(), "calling submit_research_plan") {
		t.Fatalf("err=%v", err)
	}
}

func TestPlannerBeforeV21NeverTreatsAToolCallAsThePlan(t *testing.T) {
	runtime := &ResearchPlanningRuntime{}
	decision := models.ModelDecision{Proposal: &models.ActionProposalBatch{Actions: []models.ActionProposal{{Name: submitResearchPlanActionName, Input: json.RawMessage(submittedPlanArguments)}}}}
	prepared, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@20"}, CheckpointPrefix{}, decision)
	if err != nil || prepared.Proposal == nil || prepared.Final != nil {
		t.Fatalf("prepared=%+v err=%v", prepared, err)
	}
	// A v20 text plan without clarifying_questions is still rejected, as
	// before.
	if _, err := runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@20"}, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: submittedPlanArguments}}); err == nil || !strings.Contains(err.Error(), "return only the plan object") {
		t.Fatalf("err=%v", err)
	}
}

func TestSubmitResearchPlanSchemaMatchesWhatTheRuntimeAccepts(t *testing.T) {
	action := NewSubmitResearchPlanAction()
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(action.Definition().InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if len(schema.Required) != 9 || len(schema.Properties) != 9 || schema.Properties["clarifying_questions"] != nil {
		t.Fatalf("schema=%+v", schema)
	}
	if err := action.ValidateInput(json.RawMessage(submittedPlanArguments)); err != nil {
		t.Fatal(err)
	}
}
