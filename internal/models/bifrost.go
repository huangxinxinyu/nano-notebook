package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type ModelRole string

const (
	RoleSystem    ModelRole = "system"
	RoleUser      ModelRole = "user"
	RoleAssistant ModelRole = "assistant"
	RoleAction    ModelRole = "action"
)

type ModelMessage struct {
	Role         ModelRole         `json:"role"`
	Content      string            `json:"content"`
	ActionCalls  []ModelActionCall `json:"-"`
	ActionCallID string            `json:"-"`
}

type ModelActionCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

type ActionDefinition struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

type ModelRequest struct {
	Model              string
	Messages           []ModelMessage
	ActionDefinitions  []ActionDefinition
	RequiredActionName string
	InvocationPolicy   ModelInvocationPolicy
	ContextTelemetry   ModelContextTelemetry
}

type ModelContextTelemetry struct {
	ProviderCapabilityIdentity string
	ContextPolicyIdentity      string
	ContextWindowTokens        int
	ProviderMaxInputTokens     int
	ProviderMaxOutputTokens    int
	PinnedMaxOutputTokens      int
	EstimationSafetyTokens     int
	HardInputTokens            int
	SafeInputTokens            int
	CompactionTriggerTokens    int
	InputTokens                int
	InputTokenSource           string
	ExactSuffixTokens          int
	CompactionID               string
	SummarizedThrough          string
	CompactionTriggerReason    string
	BeforeCompactionTokens     int
	AfterCompactionTokens      int
	OverflowRecoveryAttempt    int
	AgentStatusInjected        bool
	AgentStatusBytes           int
	AgentStatusTokens          int
	TodoRevision               int
	TodoPendingCount           int
	TodoInProgressCount        int
	TodoCompletedCount         int
	TodoCancelledCount         int
	MaxToolInputRepeatCount    int
	AgedResultCount            int
	AgedResultBytes            int
}

type ModelInvocationPolicy struct {
	Temperature     *float64
	MaxOutputTokens int
	Timeout         time.Duration
	EnableThinking  bool
}

type ErrorKind string

const (
	ErrorTimeout         ErrorKind = "model_timeout"
	ErrorUnavailable     ErrorKind = "model_unavailable"
	ErrorInvalidResponse ErrorKind = "model_invalid_response"
	ErrorContextOverflow ErrorKind = "model_context_overflow"
	// ErrorRejected is a provider refusal that repeating the request cannot
	// change, such as bad credentials, unpaid balance, or a content block.
	ErrorRejected ErrorKind = "model_request_rejected"
)

// defaultRateLimitBackoff spaces out retries of a 429 that names no
// Retry-After; the ordinary backoff would spend every Attempt within seconds.
const (
	defaultRateLimitBackoff = 15 * time.Second
	maxRateLimitBackoff     = 5 * time.Minute
)

type ModelError struct {
	Kind ErrorKind
	Err  error
	// RetryAfter is the provider's minimum wait before a retry, when known.
	RetryAfter time.Duration
}

func (e *ModelError) Error() string {
	return fmt.Sprintf("%s: %v", e.Kind, e.Err)
}

func (e *ModelError) Unwrap() error {
	return e.Err
}

// openRouterProviderRouting is OpenRouter's per-request provider preference.
type openRouterProviderRouting struct {
	Order          []string `json:"order,omitempty"`
	Only           []string `json:"only"`
	AllowFallbacks bool     `json:"allow_fallbacks"`
}

// openRouterProviderPins keeps DeepSeek on fp8 hosts. OpenRouter otherwise
// routes each request by price across hosts that differ in quantization and
// uptime. qwen/qwen-plus has only Alibaba as a host, so it needs no pin.
//
// Pro tries its hosts in order and moves to the next only when one fails, so
// calls stay on the first host and keep its prompt cache. It had a single
// host until StreamLake stopped serving Pro on 2026-12-03 and every Pro call
// came back 404 "No allowed providers are available". Baidu, SiliconFlow and
// DeepInfra were probed that day: each returns tool calls and no reasoning
// tokens with reasoning_effort "none". Flash keeps StreamLake first and falls
// back to Baidu and DeepInfra, probed the same way, so a host leaving Flash
// does not stop Research either.
var openRouterProviderPins = map[string]*openRouterProviderRouting{
	"openrouter/deepseek/deepseek-v4-pro": {
		Order: []string{"baidu", "siliconflow", "deepinfra"}, Only: []string{"baidu", "siliconflow", "deepinfra"}, AllowFallbacks: true,
	},
	"openrouter/deepseek/deepseek-v4-flash": {
		Order: []string{"streamlake", "baidu", "deepinfra"}, Only: []string{"streamlake", "baidu", "deepinfra"}, AllowFallbacks: true,
	},
}

type BifrostClient struct {
	baseURL             string
	httpClient          *http.Client
	maxCompletionTokens int
}

func NewBifrostClient(baseURL string, httpClient *http.Client, maxCompletionTokens int) *BifrostClient {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if maxCompletionTokens <= 0 {
		maxCompletionTokens = 2048
	}
	return &BifrostClient{
		baseURL:             strings.TrimRight(baseURL, "/"),
		httpClient:          httpClient,
		maxCompletionTokens: maxCompletionTokens,
	}
}

func (c *BifrostClient) Decide(ctx context.Context, request ModelRequest) (ModelOutcome, error) {
	if request.InvocationPolicy.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, request.InvocationPolicy.Timeout)
		defer cancel()
	}
	return c.request(ctx, request)
}

func (c *BifrostClient) request(ctx context.Context, request ModelRequest) (outcome ModelOutcome, resultErr error) {
	startedAt := time.Now()
	defer func() {
		outcome.Metadata.RequestedModel = request.Model
		outcome.Metadata.Latency = time.Since(startedAt)
		if resultErr != nil {
			outcome.Metadata.ResultKind = modelErrorResultKind(resultErr)
		}
	}()
	type providerToolCall struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	type providerMessage struct {
		Role       string             `json:"role"`
		Content    string             `json:"content,omitempty"`
		ToolCalls  []providerToolCall `json:"tool_calls,omitempty"`
		ToolCallID string             `json:"tool_call_id,omitempty"`
	}
	messages := make([]providerMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		provider := providerMessage{Content: message.Content}
		switch message.Role {
		case RoleSystem, RoleUser:
			if strings.TrimSpace(message.Content) == "" || len(message.ActionCalls) > 0 || message.ActionCallID != "" {
				return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid text model message")}
			}
			provider.Role = string(message.Role)
		case RoleAssistant:
			provider.Role = "assistant"
			if len(message.ActionCalls) == 0 {
				if strings.TrimSpace(message.Content) == "" || message.ActionCallID != "" {
					return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid assistant model message")}
				}
				break
			}
			if strings.TrimSpace(message.Content) != "" || message.ActionCallID != "" {
				return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("assistant proposal message has conflicting fields")}
			}
			provider.Content = ""
			provider.ToolCalls = make([]providerToolCall, 0, len(message.ActionCalls))
			for _, call := range message.ActionCalls {
				var input map[string]json.RawMessage
				if strings.TrimSpace(call.ID) == "" || strings.TrimSpace(call.Name) == "" || json.Unmarshal(call.Input, &input) != nil || input == nil {
					return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid assistant Action call")}
				}
				var canonical bytes.Buffer
				if err := json.Compact(&canonical, call.Input); err != nil {
					return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
				}
				var toolCall providerToolCall
				toolCall.ID = call.ID
				toolCall.Type = "function"
				toolCall.Function.Name = call.Name
				toolCall.Function.Arguments = canonical.String()
				provider.ToolCalls = append(provider.ToolCalls, toolCall)
			}
		case RoleAction:
			if strings.TrimSpace(message.ActionCallID) == "" || strings.TrimSpace(message.Content) == "" || len(message.ActionCalls) > 0 {
				return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid Action result message")}
			}
			provider.Role = "tool"
			provider.ToolCallID = message.ActionCallID
		default:
			return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("unsupported model message role")}
		}
		messages = append(messages, provider)
	}

	type providerTool struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	}
	tools := make([]providerTool, 0, len(request.ActionDefinitions))
	for _, definition := range request.ActionDefinitions {
		var schema map[string]json.RawMessage
		if strings.TrimSpace(definition.Name) == "" || strings.TrimSpace(definition.Description) == "" || json.Unmarshal(definition.InputSchema, &schema) != nil || schema == nil {
			return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid Action definition")}
		}
		var tool providerTool
		tool.Type = "function"
		tool.Function.Name = definition.Name
		tool.Function.Description = definition.Description
		tool.Function.Parameters = definition.InputSchema
		tools = append(tools, tool)
	}
	var toolChoice any
	if len(tools) > 0 {
		toolChoice = "auto"
	}
	if requiredName := strings.TrimSpace(request.RequiredActionName); requiredName != "" {
		found := false
		for _, tool := range tools {
			if tool.Function.Name == requiredName {
				found = true
				break
			}
		}
		if !found {
			return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("required Action is not defined")}
		}
		toolChoice = map[string]any{
			"type":     "function",
			"function": map[string]string{"name": requiredName},
		}
	}
	maxCompletionTokens := request.InvocationPolicy.MaxOutputTokens
	if maxCompletionTokens <= 0 {
		maxCompletionTokens = c.maxCompletionTokens
	}
	// DeepSeek V4 on OpenRouter reasons unless told not to: with no switch,
	// reasoning was 62% of Pro and 51% of Flash output tokens. Bifrost passes
	// reasoning_effort through, and "none" turns reasoning off. The nested
	// reasoning {"enabled": false} and DeepSeek's thinking {"type": "disabled"}
	// do not; Bifrost rewrites or drops them. Other models get no switch.
	var reasoningEffort string
	if _, ok := openRouterProviderPins[request.Model]; ok && !request.InvocationPolicy.EnableThinking {
		reasoningEffort = "none"
	}
	body, err := json.Marshal(struct {
		Model               string                     `json:"model"`
		Messages            []providerMessage          `json:"messages"`
		Stream              bool                       `json:"stream"`
		Temperature         *float64                   `json:"temperature,omitempty"`
		MaxCompletionTokens int                        `json:"max_completion_tokens"`
		Tools               []providerTool             `json:"tools,omitempty"`
		ToolChoice          any                        `json:"tool_choice,omitempty"`
		Provider            *openRouterProviderRouting `json:"provider,omitempty"`
		ReasoningEffort     string                     `json:"reasoning_effort,omitempty"`
	}{
		Model:               request.Model,
		Messages:            messages,
		Stream:              false,
		Temperature:         request.InvocationPolicy.Temperature,
		MaxCompletionTokens: maxCompletionTokens,
		Tools:               tools,
		ToolChoice:          toolChoice,
		Provider:            openRouterProviderPins[request.Model],
		ReasoningEffort:     reasoningEffort,
	})
	if err != nil {
		return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("X-Request-ID", uuid.NewString())
	// Bifrost forwards fields it does not model, such as OpenRouter's
	// provider routing, only when this header is set.
	httpRequest.Header.Set("x-bf-passthrough-extra-params", "true")
	response, err := c.httpClient.Do(httpRequest)
	if err != nil {
		kind := ErrorUnavailable
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			kind = ErrorTimeout
		}
		return ModelOutcome{}, &ModelError{Kind: kind, Err: err}
	}
	defer response.Body.Close()

	const maxResponseBytes = 2 << 20
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	if len(responseBody) > maxResponseBytes {
		return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost response too large")}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if providerContextOverflow(response.StatusCode, responseBody) {
			return ModelOutcome{}, &ModelError{Kind: ErrorContextOverflow, Err: errors.New("Provider context limit exceeded")}
		}
		return ModelOutcome{}, providerStatusError(response, responseBody)
	}
	var decoded struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Choices  []struct {
			Message struct {
				Role      string  `json:"role"`
				Content   *string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     *int64 `json:"prompt_tokens"`
			CompletionTokens *int64 `json:"completion_tokens"`
			TotalTokens      *int64 `json:"total_tokens"`
			PromptDetails    struct {
				CachedTokens *int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
			CompletionDetails struct {
				ReasoningTokens *int64 `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
		GatewayRetries   *int64   `json:"gateway_retries"`
		GatewayFallbacks *int64   `json:"gateway_fallbacks"`
		Cost             *float64 `json:"cost"`
		CostCurrency     string   `json:"cost_currency"`
		CostSource       string   `json:"cost_source"`
	}
	if err := json.Unmarshal(responseBody, &decoded); err != nil {
		return ModelOutcome{}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
	}
	// A rejected response still spent these tokens, so they stay on the outcome.
	usage := ModelCallMetadata{
		InputTokens:  decoded.Usage.PromptTokens,
		OutputTokens: decoded.Usage.CompletionTokens,
		TotalTokens:  decoded.Usage.TotalTokens,
		CachedTokens: decoded.Usage.PromptDetails.CachedTokens,
	}
	for _, choice := range decoded.Choices {
		if choice.Message.Role != "assistant" {
			continue
		}
		if len(choice.Message.ToolCalls) > 0 && choice.FinishReason == "length" {
			return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("the response reached the output limit before its tool call finished; split the work into smaller tool calls")}
		}
		decision := ModelDecision{}
		// A model may return non-empty prose alongside tool_calls (e.g. a
		// spoken-aloud "let me check that" preamble) — this is a legitimate,
		// common response shape, not evidence of a malformed reply. When
		// tool_calls are present they are authoritative: the accompanying
		// text is discarded rather than treated as a competing Final draft,
		// matching how most tool-calling model APIs are consumed elsewhere.
		leakedToolCalls := false
		if len(choice.Message.ToolCalls) == 0 && choice.Message.Content != nil && strings.TrimSpace(*choice.Message.Content) != "" {
			actions, leaked, leakErr := leakedDSMLToolCalls(*choice.Message.Content)
			switch {
			case leakErr != nil:
				return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: leakErr}
			case leaked:
				// Tool calls written as text are still tool calls. The
				// caller checks them against the tools this decision
				// offered, as it does for tool_calls.
				for _, action := range actions {
					if requiredName := strings.TrimSpace(request.RequiredActionName); requiredName != "" && action.Name != requiredName {
						return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost proposal violated required Action")}
					}
				}
				decision.Proposal = &ActionProposalBatch{Actions: actions}
				leakedToolCalls = true
			default:
				decision.Final = &FinalDraft{Text: *choice.Message.Content}
			}
		}
		if len(choice.Message.ToolCalls) > 0 {
			actions := make([]ActionProposal, 0, len(choice.Message.ToolCalls))
			providerCallIDs := make(map[string]struct{}, len(choice.Message.ToolCalls))
			for _, call := range choice.Message.ToolCalls {
				var input map[string]json.RawMessage
				providerCallID := strings.TrimSpace(call.ID)
				_, duplicateID := providerCallIDs[providerCallID]
				reason := ""
				switch {
				case providerCallID == "":
					reason = "a tool call has no id"
				case duplicateID:
					reason = "two tool calls share the id " + providerCallID
				case call.Type != "function":
					reason = fmt.Sprintf("tool call type is %q, not \"function\"", call.Type)
				case strings.TrimSpace(call.Function.Name) == "":
					reason = "a tool call has no function name"
				default:
					if err := json.Unmarshal([]byte(call.Function.Arguments), &input); err != nil {
						reason = fmt.Sprintf("arguments of %s are not one JSON object (%d bytes): %v; %s", call.Function.Name, len(call.Function.Arguments), err, strictJSONArgumentsHint)
					} else if input == nil {
						reason = fmt.Sprintf("arguments of %s are null", call.Function.Name)
					}
				}
				if reason != "" {
					return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("invalid Bifrost tool call: " + reason)}
				}
				if requiredName := strings.TrimSpace(request.RequiredActionName); requiredName != "" && call.Function.Name != requiredName {
					return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost proposal violated required Action")}
				}
				providerCallIDs[providerCallID] = struct{}{}
				var canonical bytes.Buffer
				if err := json.Compact(&canonical, []byte(call.Function.Arguments)); err != nil {
					return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
				}
				actions = append(actions, ActionProposal{Name: call.Function.Name, Input: json.RawMessage(canonical.Bytes())})
			}
			decision.Proposal = &ActionProposalBatch{Actions: actions}
		}
		if err := decision.Validate(); err != nil {
			return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
		}
		requiredActionStopped := strings.TrimSpace(request.RequiredActionName) != "" && choice.FinishReason == "stop"
		if decision.Proposal != nil && choice.FinishReason != "tool_calls" && !requiredActionStopped && !leakedToolCalls {
			return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost Action proposal has inconsistent finish reason")}
		}
		if decision.Final != nil && (strings.TrimSpace(choice.FinishReason) == "" || choice.FinishReason == "tool_calls") {
			return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost Final Draft has inconsistent finish reason")}
		}
		resultKind := ModelResultFinalDraft
		if decision.Proposal != nil {
			resultKind = ModelResultActionProposal
		}
		metadata := ModelCallMetadata{
			RequestedModel:   request.Model,
			SelectedProvider: strings.TrimSpace(decoded.Provider),
			SelectedModel:    strings.TrimSpace(decoded.Model),
			ResultKind:       resultKind,
			FinishReason:     choice.FinishReason,
			InputTokens:      decoded.Usage.PromptTokens,
			OutputTokens:     decoded.Usage.CompletionTokens,
			TotalTokens:      decoded.Usage.TotalTokens,
			CachedTokens:     decoded.Usage.PromptDetails.CachedTokens,
			ReasoningTokens:  decoded.Usage.CompletionDetails.ReasoningTokens,
			GatewayRetries:   decoded.GatewayRetries,
			GatewayFallbacks: decoded.GatewayFallbacks,
		}
		if decoded.Cost != nil && strings.TrimSpace(decoded.CostCurrency) != "" && strings.TrimSpace(decoded.CostSource) != "" {
			metadata.Cost = ModelCost{Known: true, Amount: decoded.Cost, Currency: decoded.CostCurrency, Source: decoded.CostSource}
		}
		if err := metadata.Validate(); err != nil {
			return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: err}
		}
		return ModelOutcome{ModelDecision: decision, Metadata: metadata}, nil
	}
	return ModelOutcome{Metadata: usage}, &ModelError{Kind: ErrorInvalidResponse, Err: errors.New("Bifrost response has no assistant decision")}
}

// providerErrorExcerpt keeps the start of a provider error body for logs, so
// a deterministic rejection such as a content-safety block is diagnosable.
func providerErrorExcerpt(body []byte) string {
	text := strings.Join(strings.Fields(string(body)), " ")
	if runes := []rune(text); len(runes) > 300 {
		text = string(runes[:300]) + "…"
	}
	return text
}

// providerStatusError separates refusals that will repeat from failures worth
// another Attempt, and carries how long a rate limit asks the caller to wait.
// strictJSONArgumentsHint is returned with malformed tool arguments so the
// retry knows what to change. Unescaped ASCII quotes inside Chinese text and
// arrays sent as JSON strings are the failures seen from DeepSeek V4 Pro.
const strictJSONArgumentsHint = "write arrays and objects as JSON values, not as strings, and never put an unescaped double quote inside a string (quote Chinese terms with 「」)"

func providerStatusError(response *http.Response, body []byte) *ModelError {
	cause := fmt.Errorf("Bifrost status %d: %s", response.StatusCode, providerErrorExcerpt(body))
	switch status := response.StatusCode; {
	case status == http.StatusTooManyRequests:
		return &ModelError{Kind: ErrorUnavailable, Err: cause, RetryAfter: retryAfter(response.Header.Get("Retry-After"), time.Now())}
	case status == http.StatusRequestTimeout || status == http.StatusConflict || status == http.StatusTooEarly:
		return &ModelError{Kind: ErrorUnavailable, Err: cause}
	case status >= 400 && status < 500:
		return &ModelError{Kind: ErrorRejected, Err: cause}
	default:
		return &ModelError{Kind: ErrorUnavailable, Err: cause}
	}
}

func retryAfter(value string, now time.Time) time.Duration {
	wait := defaultRateLimitBackoff
	if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && seconds > 0 {
		wait = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(value); err == nil && at.After(now) {
		wait = at.Sub(now)
	}
	return min(wait, maxRateLimitBackoff)
}

func providerContextOverflow(statusCode int, body []byte) bool {
	if statusCode != http.StatusBadRequest && statusCode != http.StatusRequestEntityTooLarge {
		return false
	}
	value := strings.ToLower(string(body))
	for _, marker := range []string{"context_length_exceeded", "context window", "maximum context", "too many tokens"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

func modelErrorResultKind(err error) ModelResultKind {
	var modelErr *ModelError
	if errors.As(err, &modelErr) {
		switch modelErr.Kind {
		case ErrorTimeout:
			return ModelResultTimeout
		case ErrorUnavailable, ErrorRejected:
			return ModelResultUnavailable
		}
	}
	return ModelResultInvalid
}
