package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/models"
)

// markdownPlan is shaped like the 2026-12-03 DRB task 2 plan whose JSON
// objective DeepSeek V4 Pro left unquoted: Chinese text, an English quote,
// and ASCII double quotes that would have needed escaping in JSON.
const markdownPlan = `# 中国金融细分领域上升空间分析

## Objective
系统分析中国金融行业未来3-5年的发展趋势，比较投行、PE/VC、固收等细分领域的"上升空间"。

## Scope
覆盖投行、PE/VC、固收、资管、金融科技。
Prior: none stated
Assumption: 以2025-2026年数据为主。

## Research questions
1. Q1: 各细分领域2025-2026年的业务规模如何变化？ — Decides: 排序依据 — Settled by: 官方统计
2. Q2: 哪些领域的人才需求在增长？
   — Decides: 职业选择 — Settled by: 招聘平台数据

## Investigation tracks
- Track A — 政策驱动
  - 子项：监管方向
- Track B — 市场驱动

## Source strategy
- 官方政策文件、券商研报

## Analysis method
交叉验证：至少三类来源。

分歧点标注：明确标注分歧来源。

## Deliverable outline
1. 宏观背景
2. 细分领域逐一分析

## Completion criteria
- 每个领域至少一项2025-2026年的数据点
`

func TestResearchPlanFromMarkdownReadsEverySection(t *testing.T) {
	raw, err := ResearchPlanFromMarkdown(markdownPlan)
	if err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Title               string   `json:"title"`
		Objective           string   `json:"objective"`
		Scope               string   `json:"scope"`
		ResearchQuestions   []string `json:"research_questions"`
		InvestigationTracks []string `json:"investigation_tracks"`
		AnalysisMethod      []string `json:"analysis_method"`
		DeliverableOutline  []string `json:"deliverable_outline"`
		ClarifyingQuestions []string `json:"clarifying_questions"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Title != "中国金融细分领域上升空间分析" || !strings.Contains(plan.Objective, `"上升空间"`) ||
		!strings.Contains(plan.Scope, "Prior: none stated\nAssumption:") || plan.ClarifyingQuestions == nil {
		t.Fatalf("plan=%+v", plan)
	}
	if len(plan.ResearchQuestions) != 2 || !strings.HasPrefix(plan.ResearchQuestions[1], "Q2: 哪些领域的人才需求在增长？ — Decides: 职业选择") {
		t.Fatalf("questions=%q", plan.ResearchQuestions)
	}
	if len(plan.InvestigationTracks) != 2 || plan.InvestigationTracks[0] != "Track A — 政策驱动 子项：监管方向" {
		t.Fatalf("tracks=%q", plan.InvestigationTracks)
	}
	if len(plan.AnalysisMethod) != 2 || len(plan.DeliverableOutline) != 2 {
		t.Fatalf("method=%q outline=%q", plan.AnalysisMethod, plan.DeliverableOutline)
	}
}

func TestResearchPlanFromMarkdownAcceptsChineseAndNumberedHeadings(t *testing.T) {
	text := "```markdown\n# 标题\n\n## 一、研究目标\n目标\n## 2. 范围：\n范围\n## 研究问题\n- Q1: 问题\n## 调查方向\n- 方向\n## 来源策略\n- 来源\n## 分析方法\n- 方法\n## 报告大纲\n- 大纲\n### 附注\n- 也属于大纲\n## 完成标准\n- 标准\n```"
	raw, err := ResearchPlanFromMarkdown(text)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"deliverable_outline":["大纲","附注","也属于大纲"]`) || !strings.Contains(string(raw), `"title":"标题"`) {
		t.Fatalf("plan=%s", raw)
	}
}

func TestResearchPlanFromMarkdownNamesMissingSections(t *testing.T) {
	_, err := ResearchPlanFromMarkdown("# T\n## Objective\nO\n## Research questions\n- Q1: q\n")
	if err == nil || !strings.Contains(err.Error(), "## Scope") || !strings.Contains(err.Error(), "## Completion criteria") || strings.Contains(err.Error(), "## Objective") {
		t.Fatalf("err=%v", err)
	}
}

func TestPlannerV22TurnsAProposedMarkdownPlanIntoTheFinal(t *testing.T) {
	runtime := &ResearchPlanningRuntime{}
	v22 := Execution{AgentConfigID: "research.planner@22"}
	arguments, _ := json.Marshal(map[string]string{"plan": markdownPlan})
	decision := models.ModelDecision{Proposal: &models.ActionProposalBatch{Actions: []models.ActionProposal{
		{Name: "web_search", Input: json.RawMessage(`{"queries":["x"]}`)},
		{Name: proposeResearchPlanActionName, Input: arguments},
	}}}
	prepared, err := runtime.PrepareDecisionResponse(context.Background(), v22, CheckpointPrefix{}, decision)
	if err != nil || prepared.Proposal != nil || prepared.Final == nil {
		t.Fatalf("prepared=%+v err=%v", prepared, err)
	}
	if _, err := ValidateResearchPlanJSON(prepared.Final.Text); err != nil {
		t.Fatal(err)
	}

	// Once the tools are closed the plan arrives as Markdown text.
	prepared, err = runtime.PrepareDecisionResponse(context.Background(), v22, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: markdownPlan}})
	if err != nil || prepared.Final == nil || !strings.HasPrefix(prepared.Final.Text, "{") {
		t.Fatalf("prepared=%+v err=%v", prepared, err)
	}
	prepared, err = runtime.PrepareDecisionResponse(context.Background(), v22, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: submittedPlanArguments}})
	if err != nil || prepared.Final == nil {
		t.Fatalf("a plan object must still be read: prepared=%+v err=%v", prepared, err)
	}
	_, err = runtime.PrepareDecisionResponse(context.Background(), v22, CheckpointPrefix{}, models.ModelDecision{Final: &models.FinalDraft{Text: "I will search more first."}})
	if err == nil || !strings.Contains(err.Error(), "calling propose_research_plan") {
		t.Fatalf("err=%v", err)
	}

	// v21 is unchanged: a propose call is not its plan.
	prepared, err = runtime.PrepareDecisionResponse(context.Background(), Execution{AgentConfigID: "research.planner@21"}, CheckpointPrefix{}, decision)
	if err != nil || prepared.Proposal == nil {
		t.Fatalf("v21 prepared=%+v err=%v", prepared, err)
	}
}

func TestAskMemberReadsMarkdownQuestions(t *testing.T) {
	action := NewAskMemberAction(nil).(*requestUserInputAction)
	if name := action.Definition().Name; name != askMemberActionName {
		t.Fatalf("name=%s", name)
	}
	text := `## 范围
这次报告要比较哪些细分领域？请选择"主要领域"或其他。
- 全部主要领域 — 在同一维度上比较
- [x] 只看投行和PE：更深更窄
- 只看金融科技 (recommended)

## Audience
Who reads the report?
- Me
- My team
`
	arguments, _ := json.Marshal(map[string]string{"questions": text})
	input, err := action.decode(arguments)
	if err != nil {
		t.Fatal(err)
	}
	if len(input.Questions) != 2 {
		t.Fatalf("questions=%+v", input.Questions)
	}
	first, second := input.Questions[0], input.Questions[1]
	if first.ID != "q1" || first.Header != "范围" || !strings.Contains(first.Question, `"主要领域"`) || first.Recommended != 1 ||
		first.Options[1].Label != "只看投行和PE" || first.Options[1].Description != "更深更窄" || first.Options[2].Label != "只看金融科技" {
		t.Fatalf("first=%+v", first)
	}
	if second.ID != "q2" || second.Recommended != 0 || second.Options[0].Description != "" {
		t.Fatalf("second=%+v", second)
	}
}

func TestAskMemberSendsBackAQuestionWithOneOption(t *testing.T) {
	action := NewAskMemberAction(nil).(*requestUserInputAction)
	arguments, _ := json.Marshal(map[string]string{"questions": "## Scope\nWhich?\n- Only one\n"})
	if _, err := action.decode(arguments); err == nil || !strings.Contains(err.Error(), "2 to 4 options") {
		t.Fatalf("err=%v", err)
	}
	arguments, _ = json.Marshal(map[string]string{"questions": "Which scope?\n- A\n- B\n"})
	if _, err := action.decode(arguments); err == nil || !strings.Contains(err.Error(), "## heading") {
		t.Fatalf("err=%v", err)
	}
}

func TestAskMemberShortensLongTextInsteadOfSendingItBack(t *testing.T) {
	long := strings.Repeat("很长的选项", 40)
	arguments, _ := json.Marshal(map[string]string{"questions": "## 一个远远超过二十四个字符的问题标题需要截断才行\n问题？\n- " + long + "\n- 短选项 — " + strings.Repeat("说明", 200) + "\n"})
	input, err := NewAskMemberAction(nil).(*requestUserInputAction).decode(arguments)
	if err != nil {
		t.Fatal(err)
	}
	question := input.Questions[0]
	if len([]rune(question.Header)) > 24 || len([]rune(question.Options[0].Label)) > 60 || len([]rune(question.Options[1].Description)) > 300 {
		t.Fatalf("question=%+v", question)
	}
}
