package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
	"github.com/huangxinxinyu/nano-notebook/internal/models"
	"github.com/jackc/pgx/v5/pgxpool"
)

// From planner v22 the plan and the planning questions are Markdown, each
// passed as one string argument. DeepSeek V4 Pro broke the JSON of the
// nested v21 arguments: on 2026-12-02 and 03 it left an objective string
// unquoted three times, dropped a closing bracket, and wrote 15
// request_user_input calls whose questions were doubled as escaped JSON. Over
// the same days it wrote 72 write_research_file calls above 3 KB, each one
// long string, and broke none. The runtime reads the Markdown into the same
// plan and question objects as before, so storage and the UI are unchanged.

const (
	proposeResearchPlanActionName = "propose_research_plan"
	askMemberActionName           = "ask_member"
	researchPlanMarkdownVersion   = 22
)

func isResearchPlanMarkdownExecution(execution Execution) bool {
	reference, err := agentcatalog.ParseReference(execution.AgentConfigID)
	return err == nil && reference.Identity == "research.planner" && reference.Version >= researchPlanMarkdownVersion
}

type proposeResearchPlanAction struct{}

func NewProposeResearchPlanAction() Action { return proposeResearchPlanAction{} }

func (proposeResearchPlanAction) CrashReplaySafe() bool { return true }

func (proposeResearchPlanAction) Available(Execution) (bool, string) { return true, "" }

func (proposeResearchPlanAction) Definition() models.ActionDefinition {
	return models.ActionDefinition{
		Name:        proposeResearchPlanActionName,
		Description: "Show the finished Research Plan to the Member. This ends planning: call it alone, once the plan is decision complete. The plan is one Markdown document with the section headings the instructions name.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["plan"],"properties":{"plan":{"type":"string","minLength":1,"description":"The whole plan as Markdown: # title, then ## Objective, ## Scope, ## Research questions, ## Investigation tracks, ## Source strategy, ## Analysis method, ## Deliverable outline, ## Completion criteria."}}}`),
	}
}

func (proposeResearchPlanAction) ValidateInput(raw json.RawMessage) error {
	_, err := researchPlanFromProposal(raw)
	return err
}

func (proposeResearchPlanAction) Execute(context.Context, ActionRequest) (ActionResult, error) {
	return ActionResult{}, errors.New("propose_research_plan ends planning before it is executed")
}

func researchPlanFromProposal(raw json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Plan string `json:"plan"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("propose_research_plan takes one argument, plan, a Markdown string: %v", err)
	}
	return ResearchPlanFromMarkdown(input.Plan)
}

// proposedResearchPlan returns the plan from the last propose_research_plan
// call in a proposal; other calls in the batch are dropped, as for v21.
func proposedResearchPlan(proposal *models.ActionProposalBatch) (json.RawMessage, bool, error) {
	if proposal == nil {
		return nil, false, nil
	}
	for index := len(proposal.Actions) - 1; index >= 0; index-- {
		if proposal.Actions[index].Name == proposeResearchPlanActionName {
			plan, err := researchPlanFromProposal(proposal.Actions[index].Input)
			return plan, true, err
		}
	}
	return nil, false, nil
}

type researchPlanSection struct {
	key   string
	label string
	list  bool
}

var researchPlanSections = []researchPlanSection{
	{"objective", "Objective", false},
	{"scope", "Scope", false},
	{"research_questions", "Research questions", true},
	{"investigation_tracks", "Investigation tracks", true},
	{"source_strategy", "Source strategy", true},
	{"analysis_method", "Analysis method", true},
	{"deliverable_outline", "Deliverable outline", true},
	{"completion_criteria", "Completion criteria", true},
}

var researchPlanListKeys = func() map[string]bool {
	keys := map[string]bool{}
	for _, section := range researchPlanSections {
		keys[section.key] = section.list
	}
	return keys
}()

// researchPlanHeadingAliases maps normalized headings to plan fields. The
// prompt asks for the English headings; the Chinese ones are what a plan
// written in Chinese is likely to use instead.
var researchPlanHeadingAliases = map[string]string{
	"title": "title", "标题": "title",
	"objective": "objective", "goal": "objective", "目标": "objective", "研究目标": "objective",
	"scope": "scope", "范围": "scope", "研究范围": "scope",
	"research questions": "research_questions", "questions": "research_questions", "研究问题": "research_questions",
	"investigation tracks": "investigation_tracks", "tracks": "investigation_tracks", "调查方向": "investigation_tracks", "研究方向": "investigation_tracks", "调研路径": "investigation_tracks",
	"source strategy": "source_strategy", "sources": "source_strategy", "来源策略": "source_strategy", "信息来源": "source_strategy",
	"analysis method": "analysis_method", "method": "analysis_method", "分析方法": "analysis_method",
	"deliverable outline": "deliverable_outline", "outline": "deliverable_outline", "报告大纲": "deliverable_outline", "交付大纲": "deliverable_outline", "交付物大纲": "deliverable_outline",
	"completion criteria": "completion_criteria", "完成标准": "completion_criteria",
}

var (
	markdownHeadingPattern  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	markdownListItemPattern = regexp.MustCompile(`^(\s*)(?:[-*+]|\d{1,3}[.)、]|[一二三四五六七八九十]+、)\s+(.*)$`)
	headingNumberPattern    = regexp.MustCompile(`^(?:\d{1,3}[.)、]?|[一二三四五六七八九十]+[、.])\s*`)
)

func normalizePlanHeading(text string) string {
	text = strings.TrimSpace(strings.Trim(strings.TrimSpace(text), "*_"))
	text = headingNumberPattern.ReplaceAllString(text, "")
	text = strings.TrimRight(text, ":：")
	return strings.ToLower(strings.TrimSpace(text))
}

// ResearchPlanFromMarkdown reads a v22 plan into the stored plan object. It
// accepts whatever it can map: numbered or Chinese headings, bullets or
// numbered items, a section written as paragraphs. Content under a heading
// it does not know stays with the section above it. It sends the plan back
// only when a section is missing, naming the headings to add.
func ResearchPlanFromMarkdown(text string) (json.RawMessage, error) {
	text = stripMarkdownFence(text)
	title := ""
	bodies := map[string][]string{}
	current := ""
	for _, line := range strings.Split(text, "\n") {
		if match := markdownHeadingPattern.FindStringSubmatch(line); match != nil {
			key, known := researchPlanHeadingAliases[normalizePlanHeading(match[2])]
			if len(match[1]) == 1 && title == "" && (!known || key == "title") {
				title = strings.TrimSpace(match[2])
				current = ""
				continue
			}
			if known {
				current = key
				continue
			}
			if current == "" {
				continue
			}
			// An unknown subheading stays in the section above: as its own
			// item in a list section, as a line in a text section.
			line = match[2]
			if researchPlanListKeys[current] {
				line = "- " + line
			}
		}
		if current != "" {
			bodies[current] = append(bodies[current], line)
		}
	}
	if body := strings.TrimSpace(strings.Join(bodies["title"], "\n")); body != "" {
		title = body
	}
	plan := map[string]any{"clarifying_questions": []string{}}
	var missing []string
	for _, section := range researchPlanSections {
		lines := bodies[section.key]
		if section.list {
			items := markdownListItems(lines)
			if len(items) == 0 {
				missing = append(missing, "## "+section.label)
			}
			plan[section.key] = items
			continue
		}
		value := strings.TrimSpace(strings.Join(lines, "\n"))
		if value == "" {
			missing = append(missing, "## "+section.label)
		}
		plan[section.key] = value
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the plan has no content under %s; add each heading with its content and propose the whole plan again", strings.Join(missing, ", "))
	}
	if title == "" {
		title = shortenRunes(firstLine(plan["objective"].(string)), 80)
	}
	plan["title"] = strings.Trim(title, "*_ ")
	encoded, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	return ValidateResearchPlanJSON(string(encoded))
}

// markdownListItems turns a section into items: one per top-level bullet or
// numbered line, with continuation lines and nested bullets joined into the
// item above. A section with no list markers gives one item per paragraph.
func markdownListItems(lines []string) []string {
	var items []string
	hasMarkers := false
	for _, line := range lines {
		if match := markdownListItemPattern.FindStringSubmatch(line); match != nil && len(match[1]) < 2 {
			hasMarkers = true
			break
		}
	}
	current := ""
	flush := func() {
		if value := strings.TrimSpace(current); value != "" {
			items = append(items, value)
		}
		current = ""
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !hasMarkers {
			if trimmed == "" {
				flush()
				continue
			}
			current = joinItemText(current, trimmed)
			continue
		}
		if match := markdownListItemPattern.FindStringSubmatch(line); match != nil && len(match[1]) < 2 {
			flush()
			current = strings.TrimSpace(match[2])
			continue
		}
		if trimmed == "" {
			continue
		}
		if match := markdownListItemPattern.FindStringSubmatch(line); match != nil {
			trimmed = strings.TrimSpace(match[2])
		}
		current = joinItemText(current, trimmed)
	}
	flush()
	return items
}

func joinItemText(current, next string) string {
	if current == "" {
		return next
	}
	return current + " " + next
}

func stripMarkdownFence(text string) string {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "```") {
		return text
	}
	if newline := strings.Index(text, "\n"); newline >= 0 {
		text = text[newline+1:]
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "```"))
}

func firstLine(text string) string {
	if newline := strings.Index(text, "\n"); newline >= 0 {
		return text[:newline]
	}
	return text
}

// shortenRunes cuts text to max runes, marking the cut with an ellipsis.
func shortenRunes(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max-1]) + "…"
}

// ask_member is request_user_input with the questions written as Markdown.
// It suspends the planning Run and returns the answers the same way.
func NewAskMemberAction(pool *pgxpool.Pool) Action {
	return &requestUserInputAction{pool: pool, markdown: true}
}

var (
	optionCheckboxPattern    = regexp.MustCompile(`^\[([ xX])\]\s*(.*)$`)
	optionRecommendedPattern = regexp.MustCompile(`\s*[(（\[【]\s*(?i:recommended|推荐)\s*[)）\]】]\s*`)
	optionSeparators         = []string{" — ", "——", " -- ", " – ", "：", ": "}
)

// planningQuestionsFromMarkdown reads ask_member questions: each starts at a
// heading, the short header; the text below it is the question, and its
// bullets are the options. "[x]" or "(recommended)" marks the recommended
// option, otherwise the first is. Text after " — " or a colon in an option is
// its description. Ids are q1, q2, q3 in order. Too-long text is shortened
// rather than sent back; only a question with fewer than two options is.
func planningQuestionsFromMarkdown(text string) ([]planningQuestion, error) {
	text = stripMarkdownFence(text)
	var questions []planningQuestion
	var current *planningQuestion
	var questionLines []string
	finish := func() {
		if current == nil {
			return
		}
		current.Question = strings.TrimSpace(strings.Join(questionLines, " "))
		if current.Question == "" {
			current.Question, current.Header = current.Header, ""
		}
		questions = append(questions, *current)
		current, questionLines = nil, nil
	}
	for _, line := range strings.Split(text, "\n") {
		if match := markdownHeadingPattern.FindStringSubmatch(line); match != nil {
			finish()
			current = &planningQuestion{Header: strings.Trim(strings.TrimSpace(match[2]), "*_ "), Recommended: -1}
			continue
		}
		trimmed := strings.TrimSpace(line)
		if current == nil || trimmed == "" {
			continue
		}
		if match := markdownListItemPattern.FindStringSubmatch(line); match != nil {
			option, recommended := planningOptionFromMarkdown(match[2])
			if option.Label == "" {
				continue
			}
			if recommended && current.Recommended < 0 {
				current.Recommended = len(current.Options)
			}
			current.Options = append(current.Options, option)
			continue
		}
		questionLines = append(questionLines, trimmed)
	}
	finish()
	if len(questions) == 0 {
		return nil, errors.New("write each question as a ## heading, the question below it, and its options as - bullets")
	}
	if len(questions) > planningQuestionMax {
		questions = questions[:planningQuestionMax]
	}
	for index := range questions {
		question := &questions[index]
		question.ID = fmt.Sprintf("q%d", index+1)
		question.Question = shortenRunes(question.Question, 500)
		question.Header = shortenRunes(question.Header, 24)
		if len(question.Options) > planningOptionMax {
			question.Options = question.Options[:planningOptionMax]
		}
		if len(question.Options) < planningOptionMin {
			return nil, fmt.Errorf("question %d has %d options; give each question 2 to 4 options as - bullets", index+1, len(question.Options))
		}
		if question.Recommended < 0 || question.Recommended >= len(question.Options) {
			question.Recommended = 0
		}
		seen := map[string]int{}
		for optionIndex := range question.Options {
			option := &question.Options[optionIndex]
			seen[option.Label]++
			if seen[option.Label] > 1 {
				option.Label = fmt.Sprintf("%s (%d)", shortenRunes(option.Label, 150), seen[option.Label])
			}
		}
	}
	return questions, nil
}

func planningOptionFromMarkdown(text string) (planningQuestionOption, bool) {
	text = strings.TrimSpace(text)
	recommended := false
	if match := optionCheckboxPattern.FindStringSubmatch(text); match != nil {
		recommended = match[1] != " "
		text = strings.TrimSpace(match[2])
	}
	if optionRecommendedPattern.MatchString(text) {
		recommended = true
		text = strings.TrimSpace(optionRecommendedPattern.ReplaceAllString(text, " "))
	}
	text = strings.Trim(text, "*_ ")
	label, description := text, ""
	for _, separator := range optionSeparators {
		if index := strings.Index(text, separator); index > 0 {
			label, description = text[:index], text[index+len(separator):]
			break
		}
	}
	label = strings.Trim(strings.TrimSpace(label), "*_ ")
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(label) > 160 {
		label, description = shortenRunes(label, 60), strings.TrimSpace(text)
	}
	return planningQuestionOption{Label: label, Description: shortenRunes(description, 300)}, recommended
}

// prepareMarkdownPlanDecision is PrepareDecisionResponse for planner v22. A
// propose_research_plan call is the plan Final, as submit_research_plan is
// for v21. A Final written as text is read as the Markdown plan, which is
// what the planner writes once its tools are closed; one that starts with {
// is still read as a plan object.
func prepareMarkdownPlanDecision(decision models.ModelDecision) (models.ModelDecision, error) {
	plan, proposed, err := proposedResearchPlan(decision.Proposal)
	if err != nil {
		return models.ModelDecision{}, fmt.Errorf("%w; call propose_research_plan again with the whole plan", err)
	}
	if proposed {
		return models.ModelDecision{Final: &models.FinalDraft{Text: string(plan)}}, nil
	}
	if decision.Final == nil {
		return decision, nil
	}
	text := strings.TrimSpace(decision.Final.Text)
	if strings.HasPrefix(text, "{") {
		plan, err = researchPlanFromSubmission(json.RawMessage(researchPlanCandidate(text)))
	} else {
		plan, err = ResearchPlanFromMarkdown(text)
	}
	if err != nil {
		return models.ModelDecision{}, fmt.Errorf("%w; your message began with %q. Hand the plan over by calling propose_research_plan; if no tool is offered, write only the Markdown plan", err, researchPlanResponseHead(text))
	}
	prepared := decision
	final := *decision.Final
	final.Text = string(plan)
	prepared.Final = &final
	return prepared, nil
}
