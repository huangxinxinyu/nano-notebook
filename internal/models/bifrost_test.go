package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBifrostClientReturnsANonStreamingFinalDecision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("request = %s %s, want POST /v1/chat/completions", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Request-ID") == "" {
			t.Fatal("Bifrost correlation request ID is missing")
		}
		var request struct {
			Model               string         `json:"model"`
			Messages            []ModelMessage `json:"messages"`
			Stream              bool           `json:"stream"`
			MaxCompletionTokens int            `json:"max_completion_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "aliyun/qwen-flash" || request.Stream || request.MaxCompletionTokens != 2048 {
			t.Fatalf("unexpected Bifrost request: %+v", request)
		}
		if len(request.Messages) != 2 || request.Messages[0].Role != "system" || request.Messages[1].Content != "What is a KV cache?" {
			t.Fatalf("unexpected messages: %+v", request.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"choices":[{"index":0,"message":{"role":"assistant","content":"A KV cache reuses attention keys and values."},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":18,"completion_tokens":9,"total_tokens":27}
		}`))
	}))
	defer server.Close()

	client := NewBifrostClient(server.URL, server.Client(), 2048)
	outcome, err := client.Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash",
		Messages: []ModelMessage{
			{Role: "system", Content: "Answer directly."},
			{Role: "user", Content: "What is a KV cache?"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Final == nil || outcome.Final.Text != "A KV cache reuses attention keys and values." || outcome.Proposal != nil {
		t.Fatalf("final decision = %+v err=%v", outcome.ModelDecision, err)
	}
	metadata := outcome.Metadata
	if metadata.RequestedModel != "aliyun/qwen-flash" || metadata.ResultKind != ModelResultFinalDraft || metadata.FinishReason != "stop" || metadata.InputTokens == nil || *metadata.InputTokens != 18 || metadata.OutputTokens == nil || *metadata.OutputTokens != 9 || metadata.TotalTokens == nil || *metadata.TotalTokens != 27 || metadata.Cost.Known || metadata.Cost.Amount != nil || metadata.Latency <= 0 {
		t.Fatalf("normalized metadata = %+v", metadata)
	}
}

func TestBifrostClientAppliesPerRequestInvocationPolicy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Temperature         *float64 `json:"temperature"`
			MaxCompletionTokens int      `json:"max_completion_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Temperature == nil || *request.Temperature != 0 || request.MaxCompletionTokens != 321 {
			t.Fatalf("invocation request=%+v", request)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	temperature := 0.0
	outcome, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "openrouter/qwen/qwen-plus", Messages: []ModelMessage{{Role: RoleUser, Content: "Decide."}},
		InvocationPolicy: ModelInvocationPolicy{
			Temperature: &temperature, MaxOutputTokens: 321, Timeout: 2 * time.Second,
		},
	})
	if err != nil || outcome.Final == nil || outcome.Final.Text != "Done." {
		t.Fatalf("outcome=%+v err=%v", outcome, err)
	}
}

func TestBifrostClientPinsDeepSeekToFP8OpenRouterHosts(t *testing.T) {
	for model, wantPin := range map[string]string{
		"openrouter/deepseek/deepseek-v4-flash": `{"order":["baidu","siliconflow","deepinfra"],"only":["baidu","siliconflow","deepinfra"],"allow_fallbacks":true}`,
		"openrouter/deepseek/deepseek-v4-pro":   `{"order":["baidu","siliconflow","deepinfra"],"only":["baidu","siliconflow","deepinfra"],"allow_fallbacks":true}`,
		"openrouter/qwen/qwen-plus":             "",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if r.Header.Get("x-bf-passthrough-extra-params") != "true" {
				t.Fatalf("%s: passthrough header missing", model)
			}
			if _, ok := request["enable_thinking"]; ok {
				t.Fatalf("%s: enable_thinking sent", model)
			}
			if got := string(request["provider"]); got != wantPin {
				t.Fatalf("%s: provider=%s want %s", model, got, wantPin)
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`))
		}))
		_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
			Model: model, Messages: []ModelMessage{{Role: RoleUser, Content: "Decide."}},
			InvocationPolicy: ModelInvocationPolicy{EnableThinking: true},
		})
		server.Close()
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
	}
}

func TestBifrostClientTurnsDeepSeekReasoningOffUnlessThePolicyEnablesThinking(t *testing.T) {
	for _, tc := range []struct {
		model    string
		thinking bool
		want     string
	}{
		{"openrouter/deepseek/deepseek-v4-pro", false, `"none"`},
		{"openrouter/deepseek/deepseek-v4-flash", false, `"none"`},
		{"openrouter/deepseek/deepseek-v4-flash", true, ""},
		{"openrouter/qwen/qwen-plus", false, ""},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if got := string(request["reasoning_effort"]); got != tc.want {
				t.Fatalf("%s thinking=%t: reasoning_effort=%s want %s", tc.model, tc.thinking, got, tc.want)
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`))
		}))
		_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
			Model: tc.model, Messages: []ModelMessage{{Role: RoleUser, Content: "Decide."}},
			InvocationPolicy: ModelInvocationPolicy{EnableThinking: tc.thinking},
		})
		server.Close()
		if err != nil {
			t.Fatalf("%s: %v", tc.model, err)
		}
	}
}

func TestBifrostClientEnforcesPerRequestInvocationTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Too late."},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-plus", Messages: []ModelMessage{{Role: RoleUser, Content: "Wait."}},
		InvocationPolicy: ModelInvocationPolicy{Timeout: 20 * time.Millisecond},
	})
	requireModelErrorKind(t, err, ErrorTimeout)
}

func TestBifrostTreatsJSONLookingAssistantContentAsPlainText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if _, exists := request["response_format"]; exists {
			t.Fatalf("conversational request enabled response_format: %s", request["response_format"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"text\":\"literal user-facing JSON\"}"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	outcome, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model:    "composer",
		Messages: []ModelMessage{{Role: RoleSystem, Content: "Answer in plain text."}, {Role: RoleUser, Content: "Show JSON."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Final == nil || outcome.Final.Text != `{"text":"literal user-facing JSON"}` {
		t.Fatalf("outcome=%+v", outcome)
	}
}

func TestBifrostClientEncodesDefinitionsAndDecodesOrderedActionProposals(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Tools []struct {
				Type     string `json:"type"`
				Function struct {
					Name        string          `json:"name"`
					Description string          `json:"description"`
					Parameters  json.RawMessage `json:"parameters"`
				} `json:"function"`
			} `json:"tools"`
			ToolChoice string `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Tools) != 2 || request.ToolChoice != "auto" || request.Tools[0].Type != "function" || request.Tools[0].Function.Name != "calculate" || request.Tools[1].Function.Name != "current_time" {
			t.Fatalf("encoded tools = %+v choice=%q", request.Tools, request.ToolChoice)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[
				{"id":"provider-call-a","type":"function","function":{"name":"current_time","arguments":"{\"time_zone\":\"Asia/Shanghai\"}"}},
				{"id":"provider-call-b","type":"function","function":{"name":"calculate","arguments":"{\"operation\":\"subtract\",\"operands\":[\"12.5\",\"3.2\"]}"}}
			]},"finish_reason":"tool_calls"}]
		}`))
	}))
	defer server.Close()

	client := NewBifrostClient(server.URL, server.Client(), 2048)
	decision, err := client.Decide(context.Background(), ModelRequest{
		Model:    "aliyun/qwen-flash",
		Messages: []ModelMessage{{Role: RoleUser, Content: "Compare time and calculate."}},
		ActionDefinitions: []ActionDefinition{
			{Name: "calculate", Description: "Perform bounded decimal arithmetic.", InputSchema: json.RawMessage(`{"type":"object"}`)},
			{Name: "current_time", Description: "Read the current time.", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Proposal == nil || decision.Final != nil || len(decision.Proposal.Actions) != 2 {
		t.Fatalf("decision = %+v", decision)
	}
	first, second := decision.Proposal.Actions[0], decision.Proposal.Actions[1]
	if first.Name != "current_time" || string(first.Input) != `{"time_zone":"Asia/Shanghai"}` || second.Name != "calculate" || string(second.Input) != `{"operation":"subtract","operands":["12.5","3.2"]}` {
		t.Fatalf("ordered actions = %+v", decision.Proposal.Actions)
	}
}

func TestBifrostClientForcesASpecificAction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ToolChoice struct {
				Type     string `json:"type"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.ToolChoice.Type != "function" || request.ToolChoice.Function.Name != "search_evidence" {
			t.Fatalf("tool choice = %+v", request.ToolChoice)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"search-call","type":"function","function":{"name":"search_evidence","arguments":"{\"query\":\"degree requirements\",\"purpose\":\"answer\"}"}}]},"finish_reason":"tool_calls"}]}`))
	}))
	defer server.Close()

	outcome, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "composer", RequiredActionName: "search_evidence",
		Messages: []ModelMessage{{Role: RoleUser, Content: "What are the requirements?"}},
		ActionDefinitions: []ActionDefinition{{
			Name: "search_evidence", Description: "Search selected Sources.", InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
	})
	if err != nil || outcome.Proposal == nil || outcome.Proposal.Actions[0].Name != "search_evidence" {
		t.Fatalf("outcome=%+v err=%v", outcome, err)
	}
}

func TestBifrostClientRejectsAProviderProposalThatViolatesTheRequiredAction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"wrong-call","type":"function","function":{"name":"calculate","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))
	}))
	defer server.Close()

	_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "composer", RequiredActionName: "search_evidence",
		Messages: []ModelMessage{{Role: RoleUser, Content: "What are the requirements?"}},
		ActionDefinitions: []ActionDefinition{
			{Name: "search_evidence", Description: "Search selected Sources.", InputSchema: json.RawMessage(`{"type":"object"}`)},
			{Name: "calculate", Description: "Calculate values.", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
	})
	requireModelErrorKind(t, err, ErrorInvalidResponse)
}

func TestBifrostClientAcceptsARequiredActionWhenTheGatewayReportsStop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"search-call","type":"function","function":{"name":"search_evidence","arguments":"{\"query\":\"degree requirements\",\"purpose\":\"answer\"}"}}]},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	outcome, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "composer", RequiredActionName: "search_evidence",
		Messages: []ModelMessage{{Role: RoleUser, Content: "What are the requirements?"}},
		ActionDefinitions: []ActionDefinition{{
			Name: "search_evidence", Description: "Search selected Sources.", InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
	})
	if err != nil || outcome.Proposal == nil || outcome.Proposal.Actions[0].Name != "search_evidence" {
		t.Fatalf("outcome=%+v err=%v", outcome, err)
	}
}

func TestBifrostClientNormalizesOptionalGatewayMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"provider":"aliyun","model":"qwen-flash","gateway_retries":1,"gateway_fallbacks":0,
			"cost":0.0025,"cost_currency":"USD","cost_source":"gateway",
			"choices":[{"message":{"role":"assistant","content":"Done."},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25,
				"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":{"reasoning_tokens":2}}
		}`))
	}))
	defer server.Close()
	outcome, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Decide."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := outcome.Metadata
	if m.SelectedProvider != "aliyun" || m.SelectedModel != "qwen-flash" || m.CachedTokens == nil || *m.CachedTokens != 4 || m.ReasoningTokens == nil || *m.ReasoningTokens != 2 || m.GatewayRetries == nil || *m.GatewayRetries != 1 || m.GatewayFallbacks == nil || *m.GatewayFallbacks != 0 || !m.Cost.Known || m.Cost.Amount == nil || *m.Cost.Amount != 0.0025 || m.Cost.Currency != "USD" || m.Cost.Source != "gateway" {
		t.Fatalf("normalized optional metadata = %+v", m)
	}
}

func TestBifrostClientEncodesProposalAndActionResultMessages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role       string `json:"role"`
				Content    string `json:"content"`
				ToolCallID string `json:"tool_call_id"`
				ToolCalls  []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Messages) != 4 {
			t.Fatalf("messages = %+v", request.Messages)
		}
		proposal := request.Messages[2]
		if proposal.Role != "assistant" || len(proposal.ToolCalls) != 1 || proposal.ToolCalls[0].ID != "decision:1/action:0" || proposal.ToolCalls[0].Function.Name != "current_time" || proposal.ToolCalls[0].Function.Arguments != `{"time_zone":"UTC"}` {
			t.Fatalf("proposal message = %+v", proposal)
		}
		result := request.Messages[3]
		if result.Role != "tool" || result.ToolCallID != "decision:1/action:0" || result.Content != `{"status":"succeeded","output":{"time_zone":"UTC"}}` {
			t.Fatalf("result message = %+v", result)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Done."},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	client := NewBifrostClient(server.URL, server.Client(), 2048)
	decision, err := client.Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash",
		Messages: []ModelMessage{
			{Role: RoleSystem, Content: "Use Actions when needed."},
			{Role: RoleUser, Content: "What time is it?"},
			{Role: RoleAssistant, ActionCalls: []ModelActionCall{{ID: "decision:1/action:0", Name: "current_time", Input: json.RawMessage(`{"time_zone":"UTC"}`)}}},
			{Role: RoleAction, ActionCallID: "decision:1/action:0", Content: `{"status":"succeeded","output":{"time_zone":"UTC"}}`},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Final == nil || decision.Final.Text != "Done." {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestBifrostClientDecodesOneActionProposal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"provider-only","type":"function","function":{"name":"current_time","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))
	}))
	defer server.Close()
	decision, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Current time?"}},
	})
	if err != nil || decision.Proposal == nil || len(decision.Proposal.Actions) != 1 || decision.Proposal.Actions[0].Name != "current_time" || string(decision.Proposal.Actions[0].Input) != `{}` {
		t.Fatalf("one Action decision = %+v err=%v", decision, err)
	}
}

func TestBifrostClientDiscardsProseAlongsideToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Let me check that for you.","tool_calls":[{"id":"call-a","type":"function","function":{"name":"current_time","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))
	}))
	defer server.Close()
	decision, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Current time?"}},
	})
	if err != nil || decision.Proposal == nil || decision.Final != nil || len(decision.Proposal.Actions) != 1 || decision.Proposal.Actions[0].Name != "current_time" {
		t.Fatalf("decision = %+v err=%v", decision, err)
	}
}

func TestBifrostClientRejectsInvalidDecisions(t *testing.T) {
	tests := []struct {
		name     string
		response string
	}{
		{name: "malformed arguments", response: `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"bad","type":"function","function":{"name":"calculate","arguments":"{"}}]}}]}`},
		{name: "neither variant", response: `{"choices":[{"message":{"role":"assistant","content":null}}]}`},
		{name: "final with tool-call finish reason", response: `{"choices":[{"message":{"role":"assistant","content":"Contradictory final."},"finish_reason":"tool_calls"}]}`},
		{name: "proposal with stop finish reason", response: `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call-a","type":"function","function":{"name":"current_time","arguments":"{}"}}]},"finish_reason":"stop"}]}`},
		{name: "empty Provider call ID", response: `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"","type":"function","function":{"name":"current_time","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`},
		{name: "duplicate Provider call ID", response: `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"same","type":"function","function":{"name":"current_time","arguments":"{}"}},{"id":"same","type":"function","function":{"name":"calculate","arguments":"{\"operation\":\"add\",\"operands\":[\"1\",\"2\"]}"}}]},"finish_reason":"tool_calls"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.response))
			}))
			defer server.Close()
			_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
				Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Decide."}},
			})
			requireModelErrorKind(t, err, ErrorInvalidResponse)
		})
	}
}

func TestBifrostClientRejectsUnsupportedMessageRoleBeforeRequest(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer server.Close()
	_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: ModelRole("developer"), Content: "unsupported"}},
	})
	requireModelErrorKind(t, err, ErrorInvalidResponse)
	if called {
		t.Fatal("unsupported role reached Bifrost")
	}
}

func TestBifrostClientRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), (2<<20)+1))
	}))
	defer server.Close()
	_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Too large."}},
	})
	requireModelErrorKind(t, err, ErrorInvalidResponse)
}

func TestBifrostClientMapsNonSuccessStatusToUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "provider unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Unavailable."}},
	})
	requireModelErrorKind(t, err, ErrorUnavailable)
}

func TestBifrostClientClassifiesProviderContextOverflow(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"context_length_exceeded","message":"private detail"}}`))
	}))
	defer server.Close()
	_, err := NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-plus", Messages: []ModelMessage{{Role: RoleUser, Content: "Overflow."}},
	})
	requireModelErrorKind(t, err, ErrorContextOverflow)
	if strings.Contains(err.Error(), "private detail") {
		t.Fatalf("Provider body leaked through classified error: %v", err)
	}
}

func requireModelErrorKind(t *testing.T, err error, want ErrorKind) {
	t.Helper()
	var modelErr *ModelError
	if !errors.As(err, &modelErr) || modelErr.Kind != want {
		t.Fatalf("error = %v, want ModelError kind %q", err, want)
	}
}

func decideAgainstStatus(t *testing.T, status int, headers map[string]string, body string) (ModelOutcome, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for key, value := range headers {
			w.Header().Set(key, value)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return NewBifrostClient(server.URL, server.Client(), 2048).Decide(context.Background(), ModelRequest{
		Model: "aliyun/qwen-flash", Messages: []ModelMessage{{Role: RoleUser, Content: "Hello."}},
	})
}

func TestBifrostClientSeparatesPermanentRejectionFromRateLimit(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusNotFound} {
		_, err := decideAgainstStatus(t, status, nil, `{"error":"no"}`)
		requireModelErrorKind(t, err, ErrorRejected)
	}
	_, err := decideAgainstStatus(t, http.StatusTooManyRequests, map[string]string{"Retry-After": "40"}, `{"error":"slow"}`)
	requireModelErrorKind(t, err, ErrorUnavailable)
	var modelErr *ModelError
	if !errors.As(err, &modelErr) || modelErr.RetryAfter != 40*time.Second {
		t.Fatalf("err=%#v", err)
	}
	_, err = decideAgainstStatus(t, http.StatusTooManyRequests, nil, `{"error":"slow"}`)
	if !errors.As(err, &modelErr) || modelErr.RetryAfter != defaultRateLimitBackoff {
		t.Fatalf("err=%#v", err)
	}
}

func TestBifrostClientNamesATruncatedToolCallAndKeepsItsUsage(t *testing.T) {
	outcome, err := decideAgainstStatus(t, http.StatusOK, nil, `{
		"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"write","arguments":"{\"content\":\"cut"}}]},"finish_reason":"length"}],
		"usage":{"prompt_tokens":500,"completion_tokens":2048,"total_tokens":2548}
	}`)
	requireModelErrorKind(t, err, ErrorInvalidResponse)
	if !strings.Contains(err.Error(), "output limit") {
		t.Fatalf("err=%v", err)
	}
	if outcome.Metadata.InputTokens == nil || *outcome.Metadata.InputTokens != 500 {
		t.Fatalf("metadata=%+v", outcome.Metadata)
	}
}

func TestBifrostClientExplainsMalformedToolArgumentsForTheRetry(t *testing.T) {
	_, err := decideAgainstStatus(t, http.StatusOK, nil, `{
		"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"request_user_input","arguments":"{\"questions\":[{\"label\":\"辨析\"4亿中产\"的口径\"}]}"}}]},"finish_reason":"tool_calls"}],
		"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}
	}`)
	requireModelErrorKind(t, err, ErrorInvalidResponse)
	for _, want := range []string{"arguments of request_user_input are not one JSON object", "invalid character", "「」"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err=%v missing %q", err, want)
		}
	}
}

// The two shapes below are DeepSeek V4 responses logged by Bifrost on
// 2026-12-02: a Flash reader and the Pro planner, each with the tool call
// written into content and finish_reason "stop".
func TestBifrostClientDecodesToolCallsWrittenAsDSMLText(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []ActionProposal
	}{
		{
			name:    "single bars, string parameters",
			content: "\n\n<｜DSML｜tool_calls>\n<｜DSML｜invoke name=\"read_url\">\n<｜DSML｜parameter name=\"url\" string=\"true\">https://example.com/a?x=1&y=2</｜DSML｜parameter>\n</｜DSML｜invoke>\n<｜DSML｜invoke name=\"inspect_source\">\n<｜DSML｜parameter name=\"source_id\" string=\"true\">src_70a2f394</｜DSML｜parameter>\n</｜DSML｜invoke>\n</｜DSML｜tool_calls>",
			want: []ActionProposal{
				{Name: "read_url", Input: json.RawMessage(`{"url":"https://example.com/a?x=1&y=2"}`)},
				{Name: "inspect_source", Input: json.RawMessage(`{"source_id":"src_70a2f394"}`)},
			},
		},
		{
			name:    "double bars, JSON parameter",
			content: "<｜｜DSML｜｜tool_calls>\n<｜｜DSML｜｜invoke name=\"request_user_input\">\n<｜｜DSML｜｜parameter name=\"questions\" string=\"false\">[{\"id\": \"depth\", \"question\": \"交付物的形式？\", \"options\": [{\"label\": \"报告\"}, {\"label\": \"矩阵表\"}], \"recommended\": 0}]</｜｜DSML｜｜parameter>\n</｜｜DSML｜｜invoke>\n</｜｜DSML｜｜tool_calls>",
			want: []ActionProposal{
				{Name: "request_user_input", Input: json.RawMessage(`{"questions":[{"id":"depth","question":"交付物的形式？","options":[{"label":"报告"},{"label":"矩阵表"}],"recommended":0}]}`)},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			content, _ := json.Marshal(test.content)
			decision, err := decideAgainstStatus(t, http.StatusOK, nil, `{"choices":[{"message":{"role":"assistant","content":`+string(content)+`},"finish_reason":"stop"}]}`)
			if err != nil || decision.Final != nil || decision.Proposal == nil || len(decision.Proposal.Actions) != len(test.want) {
				t.Fatalf("decision=%+v err=%v", decision, err)
			}
			for index, want := range test.want {
				got := decision.Proposal.Actions[index]
				if got.Name != want.Name || string(got.Input) != string(want.Input) {
					t.Fatalf("action %d = %s %s, want %s %s", index, got.Name, got.Input, want.Name, want.Input)
				}
			}
		})
	}
}

func TestBifrostClientKeepsDSMLInsideProseAsFinalAndRejectsUnreadableDSML(t *testing.T) {
	prose := "The model wrote <｜DSML｜tool_calls> inside an answer."
	content, _ := json.Marshal(prose)
	decision, err := decideAgainstStatus(t, http.StatusOK, nil, `{"choices":[{"message":{"role":"assistant","content":`+string(content)+`},"finish_reason":"stop"}]}`)
	if err != nil || decision.Final == nil || decision.Final.Text != prose {
		t.Fatalf("decision=%+v err=%v", decision, err)
	}
	broken, _ := json.Marshal("<｜DSML｜tool_calls>\n<｜DSML｜invoke name=\"web_search\">\n<｜DSML｜parameter name=\"queries\" string=\"false\">[\"a\" \"b\"]</｜DSML｜parameter>\n</｜DSML｜invoke>\n</｜DSML｜tool_calls>")
	_, err = decideAgainstStatus(t, http.StatusOK, nil, `{"choices":[{"message":{"role":"assistant","content":`+string(broken)+`},"finish_reason":"stop"}]}`)
	requireModelErrorKind(t, err, ErrorInvalidResponse)
	if !strings.Contains(err.Error(), "parameter queries of web_search") {
		t.Fatalf("err=%v", err)
	}
}
