package agentcatalog

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedCatalogContainsSprint11ProductionAgents(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	definitions := catalog.Definitions()
	if got, want := len(definitions), 102; got != want {
		t.Fatalf("definitions=%d want=%d", got, want)
	}
	want := map[string]struct {
		executor string
		model    string
		tools    []string
		children []string
	}{
		"chat.leader@1": {
			executor: "chat_leader", model: "agent.chat-default@1",
			tools: []string{"calculate", "current_time", "search_evidence"}, children: []string{"research.source-discovery@1"},
		},
		"chat.leader@2": {
			executor: "chat_leader", model: "agent.chat-default@1",
			tools: []string{"calculate", "current_time", "search_evidence"}, children: []string{"research.source-discovery@1"},
		},
		"chat.leader@3": {
			executor: "chat_leader", model: "agent.chat-default@1",
			tools: []string{"calculate", "current_time", "search_evidence"}, children: []string{"research.source-discovery@1"},
		},
		"chat.leader@4": {
			executor: "chat_leader", model: "agent.chat-default@1",
			tools: []string{"calculate", "current_time", "rewrite_todo_list", "search_evidence", "update_todo_status"}, children: []string{"research.source-discovery@1"},
		},
		"chat.leader@5": {
			executor: "chat_leader", model: "agent.chat-default@2",
			tools: []string{"calculate", "current_time", "rewrite_todo_list", "search_evidence", "update_todo_status"}, children: []string{"research.source-discovery@2"},
		},
		"chat.leader@7": {
			executor: "chat_leader", model: "agent.chat-default@2",
			tools: []string{"calculate", "current_time", "discover_sources", "read_source", "rewrite_todo_list", "search_evidence", "search_text", "update_todo_status"},
		},
		"chat.leader@8": {
			executor: "chat_leader", model: "agent.chat-default@2",
			tools: []string{"calculate", "current_time", "discover_sources", "read_source", "rewrite_todo_list", "search_evidence", "search_text", "update_todo_status"},
		},
		"chat.leader@6": {
			executor: "chat_leader", model: "agent.chat-default@2",
			tools: []string{"calculate", "current_time", "discover_sources", "rewrite_todo_list", "search_evidence", "update_todo_status"},
		},
		"research.source-discovery@1": {
			executor: "research", model: "agent.research-default@1",
			tools: []string{"web_search"},
		},
		"research.source-discovery@2": {
			executor: "research", model: "agent.research-default@2",
			tools: []string{"web_search"},
		},
		"research.planner@1": {
			executor: "research_planner", model: "agent.deep-research-default@1",
			tools: []string{"read_skill"},
		},
		"research.planner@5": {
			executor: "research_planner", model: "agent.deep-research-default@1",
			tools: []string{"read_skill"},
		},
		"research.planner@6": {
			executor: "research_planner", model: "agent.deep-research-default@3",
			tools: []string{"read_skill"},
		},
		"research.planner@7": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill"},
		},
		"research.planner@8": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill", "web_search"},
		},
		"research.planner@9": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@10": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@13": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@14": {
			executor: "research_planner", model: "agent.deep-research-deepseek@1",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@15": {
			executor: "research_planner", model: "agent.deep-research-deepseek@1",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@16": {
			executor: "research_planner", model: "agent.deep-research-deepseek@1",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.executor@45": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@44": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@43": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@42": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@41": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@40": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@39": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@38": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@37": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@36": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@35": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@34": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@33": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@32": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@31": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@30": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@29": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@28": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@27": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.planner@12": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@11": {
			executor: "research_planner", model: "agent.deep-research-default@6",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.executor@26": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@25": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@24": {
			executor: "research_root", model: "agent.deep-research-deepseek@1",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@23": {
			executor: "research_root", model: "agent.deep-research-default@7",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@22": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@21": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@1": {
			executor: "research_root", model: "agent.deep-research-default@1",
			tools: []string{"read_url", "search_evidence", "web_search"},
		},
		"research.executor@6": {
			executor: "research_root", model: "agent.deep-research-default@2",
			tools: []string{"assemble_research_report", "list_research_files", "read_research_file", "read_url", "search_evidence", "web_search", "write_research_file"},
		},
		"research.executor@7": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "list_research_files", "read_research_file", "read_url", "search_evidence", "web_search", "write_research_file"},
		},
		"research.executor@8": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "list_research_files", "read_document_pages", "read_research_file", "read_url", "search_evidence", "web_search", "write_research_file"},
		},
		"research.executor@9": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "list_research_files", "read_research_file", "read_url", "save_url_as_source", "search_evidence", "web_search", "write_research_file"},
		},
		"research.executor@10": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@11": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@12": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@13": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@14": {
			executor: "research_root", model: "agent.deep-research-default@4",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_tool_result", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@15": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_tool_result", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@16": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_tool_result", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@17": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_research_files", "read_research_file", "read_tool_result", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "update_todo_status", "web_search", "write_research_file"},
		},
		"research.executor@18": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_tool_result", "read_url", "rewrite_todo_list", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@19": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_tool_result", "read_url", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@20": {
			executor: "research_root", model: "agent.deep-research-default@5",
			tools: []string{"assemble_research_report", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"studio.report@1": {
			executor: "studio_structured_output", model: "agent.studio-default@1",
			tools: []string{"search_evidence"},
		},
		"studio.report@2": {
			executor: "studio_structured_output", model: "agent.studio-default@2",
			tools: []string{"search_evidence"},
		},
		"studio.flashcards@1": {
			executor: "studio_structured_output", model: "agent.studio-default@1",
			tools: []string{"search_evidence"},
		},
		"studio.flashcards@2": {
			executor: "studio_structured_output", model: "agent.studio-default@2",
			tools: []string{"search_evidence"},
		},
		"studio.mind-map@1": {
			executor: "studio_structured_output", model: "agent.studio-default@1",
			tools: []string{"search_evidence"},
		},
		"studio.mind-map@2": {
			executor: "studio_structured_output", model: "agent.studio-default@2",
			tools: []string{"search_evidence"},
		},
		"studio.data-table@1": {
			executor: "studio_structured_output", model: "agent.studio-default@1",
			tools: []string{"search_evidence"},
		},
		"studio.data-table@2": {
			executor: "studio_structured_output", model: "agent.studio-default@2",
			tools: []string{"search_evidence"},
		},
		"chat.leader@9": {
			executor: "chat_leader", model: "agent.chat-default@3",
			tools: []string{"calculate", "current_time", "discover_sources", "read_source", "rewrite_todo_list", "search_evidence", "search_text", "update_todo_status"},
		},
		"research.planner@17": {
			executor: "research_planner", model: "agent.deep-research-deepseek@2",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.executor@46": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@2",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"studio.report@3": {
			executor: "studio_structured_output", model: "agent.studio-default@3",
			tools: []string{"search_evidence"},
		},
		"studio.flashcards@3": {
			executor: "studio_structured_output", model: "agent.studio-default@3",
			tools: []string{"search_evidence"},
		},
		"studio.mind-map@3": {
			executor: "studio_structured_output", model: "agent.studio-default@3",
			tools: []string{"search_evidence"},
		},
		"studio.data-table@3": {
			executor: "studio_structured_output", model: "agent.studio-default@3",
			tools: []string{"search_evidence"},
		},
		"chat.leader@10": {
			executor: "chat_leader", model: "agent.chat-default@4",
			tools: []string{"calculate", "current_time", "discover_sources", "read_source", "rewrite_todo_list", "search_evidence", "search_text", "update_todo_status"},
		},
		"research.planner@22": {
			executor: "research_planner", model: "agent.deep-research-deepseek@3",
			tools: []string{"ask_member", "propose_research_plan", "read_skill", "web_search"},
		},
		"research.planner@21": {
			executor: "research_planner", model: "agent.deep-research-deepseek@3",
			tools: []string{"read_skill", "request_user_input", "submit_research_plan", "web_search"},
		},
		"research.planner@18": {
			executor: "research_planner", model: "agent.deep-research-deepseek@3",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@19": {
			executor: "research_planner", model: "agent.deep-research-deepseek@3",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.planner@20": {
			executor: "research_planner", model: "agent.deep-research-deepseek@3",
			tools: []string{"read_skill", "request_user_input", "web_search"},
		},
		"research.executor@47": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@48": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@50": {
			executor: "research_root", model: "agent.deep-research-deepseek@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@51": {
			executor: "research_root", model: "agent.deep-research-deepseek@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@52": {
			executor: "research_root", model: "agent.deep-research-deepseek-flash@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@53": {
			executor: "research_root", model: "agent.deep-research-deepseek@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@54": {
			executor: "research_root", model: "agent.deep-research-deepseek@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"research.executor@49": {
			executor: "research_root", model: "agent.deep-research-deepseek@3",
			tools: []string{"assemble_research_report", "complete_research", "edit_research_file", "inspect_source", "list_agents", "list_research_files", "read_research_file", "read_skill", "read_source", "read_tool_result", "read_url", "record_claim", "rewrite_todo_list", "run_python", "save_url_as_source", "search_evidence", "search_text", "spawn_agent", "update_todo_status", "wait_agent", "web_search", "write_research_file"},
		},
		"studio.report@4": {
			executor: "studio_structured_output", model: "agent.studio-default@4",
			tools: []string{"search_evidence"},
		},
		"studio.flashcards@4": {
			executor: "studio_structured_output", model: "agent.studio-default@4",
			tools: []string{"search_evidence"},
		},
		"studio.mind-map@4": {
			executor: "studio_structured_output", model: "agent.studio-default@4",
			tools: []string{"search_evidence"},
		},
		"studio.data-table@4": {
			executor: "studio_structured_output", model: "agent.studio-default@4",
			tools: []string{"search_evidence"},
		},
		"chat.leader@11": {
			executor: "chat_leader", model: "agent.chat-default@5",
			tools: []string{"calculate", "current_time", "discover_sources", "read_source", "rewrite_todo_list", "search_evidence", "search_text", "update_todo_status"},
		},
		"studio.report@5": {
			executor: "studio_structured_output", model: "agent.studio-default@5",
			tools: []string{"search_evidence"},
		},
		"studio.flashcards@5": {
			executor: "studio_structured_output", model: "agent.studio-default@5",
			tools: []string{"search_evidence"},
		},
		"studio.mind-map@5": {
			executor: "studio_structured_output", model: "agent.studio-default@5",
			tools: []string{"search_evidence"},
		},
		"studio.data-table@5": {
			executor: "studio_structured_output", model: "agent.studio-default@5",
			tools: []string{"search_evidence"},
		},
	}
	for _, definition := range definitions {
		key := definition.Reference().String()
		expected, ok := want[key]
		if !ok {
			t.Fatalf("unexpected Definition %s", key)
		}
		if definition.Executor != expected.executor || definition.ModelPolicy.String() != expected.model {
			t.Fatalf("definition=%+v", definition)
		}
		if strings.Join(definition.Tools, ",") != strings.Join(expected.tools, ",") {
			t.Fatalf("tools for %s=%v want=%v", key, definition.Tools, expected.tools)
		}
		children := make([]string, 0, len(definition.Children))
		for _, child := range definition.Children {
			children = append(children, child.String())
		}
		if strings.Join(children, ",") != strings.Join(expected.children, ",") {
			t.Fatalf("children for %s=%v want=%v", key, children, expected.children)
		}
		if len(definition.SHA256) != 64 || definition.SourcePath == "" {
			t.Fatalf("immutable identity missing for %s: %+v", key, definition)
		}
	}
	if got, want := len(catalog.ModelPolicies()), 25; got != want {
		t.Fatalf("model policies=%d want=%d", got, want)
	}
	if got, want := len(catalog.Contracts()), 12; got != want {
		t.Fatalf("contracts=%d want=%d", got, want)
	}
	manifest, ok := catalog.ResolveRelease(MustParseReference("nano.default@1"))
	if !ok || manifest.Roots["chat"].String() != "chat.leader@1" || len(manifest.SHA256) != 64 {
		t.Fatalf("manifest=%+v ok=%v", manifest, ok)
	}
	manifestV2, ok := catalog.ResolveRelease(MustParseReference("nano.default@2"))
	if !ok {
		t.Fatal("nano.default@2 is missing")
	}
	wantRoots := map[string]string{
		"chat":              "chat.leader@1",
		"studio_report":     "studio.report@1",
		"studio_flashcards": "studio.flashcards@1",
		"studio_mind_map":   "studio.mind-map@1",
		"studio_data_table": "studio.data-table@1",
	}
	if len(manifestV2.Roots) != len(wantRoots) {
		t.Fatalf("v2 roots=%v want=%v", manifestV2.Roots, wantRoots)
	}
	for name, wantReference := range wantRoots {
		if got := manifestV2.Roots[name].String(); got != wantReference {
			t.Fatalf("v2 root %s=%q want=%q", name, got, wantReference)
		}
	}
	manifestV5, ok := catalog.ResolveRelease(MustParseReference("nano.default@5"))
	if !ok || manifestV5.Roots["research_planner"].String() != "research.planner@1" || manifestV5.Roots["research"].String() != "research.executor@1" || manifestV5.Roots["chat"].String() != "chat.leader@3" {
		t.Fatalf("v5 manifest=%+v ok=%v", manifestV5, ok)
	}
	manifestV12, ok := catalog.ResolveRelease(MustParseReference("nano.default@12"))
	if !ok || manifestV12.Roots["research_planner"].String() != "research.planner@5" || manifestV12.Roots["research"].String() != "research.executor@6" || manifestV12.Roots["chat"].String() != "chat.leader@3" {
		t.Fatalf("v12 manifest=%+v ok=%v", manifestV12, ok)
	}
	manifestV13, ok := catalog.ResolveRelease(MustParseReference("nano.default@13"))
	if !ok || manifestV13.Roots["research_planner"].String() != "research.planner@6" || manifestV13.Roots["research"].String() != "research.executor@7" ||
		manifestV13.Roots["chat"].String() != "chat.leader@3" || manifestV13.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v13 manifest=%+v ok=%v", manifestV13, ok)
	}
	manifestV14, ok := catalog.ResolveRelease(MustParseReference("nano.default@14"))
	if !ok || manifestV14.Roots["research_planner"].String() != "research.planner@6" || manifestV14.Roots["research"].String() != "research.executor@8" ||
		manifestV14.Roots["chat"].String() != "chat.leader@3" || manifestV14.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v14 manifest=%+v ok=%v", manifestV14, ok)
	}
	manifestV15, ok := catalog.ResolveRelease(MustParseReference("nano.default@15"))
	if !ok || manifestV15.Roots["chat"].String() != "chat.leader@4" || manifestV15.Roots["research_planner"].String() != "research.planner@6" ||
		manifestV15.Roots["research"].String() != "research.executor@8" || manifestV15.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v15 manifest=%+v ok=%v", manifestV15, ok)
	}
	manifestV16, ok := catalog.ResolveRelease(MustParseReference("nano.default@16"))
	if !ok || manifestV16.Roots["chat"].String() != "chat.leader@4" || manifestV16.Roots["research_planner"].String() != "research.planner@6" ||
		manifestV16.Roots["research"].String() != "research.executor@9" || manifestV16.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v16 manifest=%+v ok=%v", manifestV16, ok)
	}
	manifestV17, ok := catalog.ResolveRelease(MustParseReference("nano.default@17"))
	if !ok || manifestV17.Roots["chat"].String() != "chat.leader@4" || manifestV17.Roots["research_planner"].String() != "research.planner@6" ||
		manifestV17.Roots["research"].String() != "research.executor@10" || manifestV17.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v17 manifest=%+v ok=%v", manifestV17, ok)
	}
	manifestV18, ok := catalog.ResolveRelease(MustParseReference("nano.default@18"))
	if !ok || manifestV18.Roots["chat"].String() != "chat.leader@4" || manifestV18.Roots["research_planner"].String() != "research.planner@6" ||
		manifestV18.Roots["research"].String() != "research.executor@11" || manifestV18.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v18 manifest=%+v ok=%v", manifestV18, ok)
	}
	manifestV19, ok := catalog.ResolveRelease(MustParseReference("nano.default@19"))
	if !ok || manifestV19.Roots["research"].String() != "research.executor@12" {
		t.Fatalf("v19 manifest=%+v ok=%v", manifestV19, ok)
	}
	manifestV20, ok := catalog.ResolveRelease(MustParseReference("nano.default@20"))
	if !ok || manifestV20.Roots["research"].String() != "research.executor@13" {
		t.Fatalf("v20 manifest=%+v ok=%v", manifestV20, ok)
	}
	manifestV21, ok := catalog.ResolveRelease(MustParseReference("nano.default@21"))
	if !ok || manifestV21.Roots["chat"].String() != "chat.leader@4" || manifestV21.Roots["research_planner"].String() != "research.planner@6" ||
		manifestV21.Roots["research"].String() != "research.executor@14" || manifestV21.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v21 manifest=%+v ok=%v", manifestV21, ok)
	}
	manifestV22, ok := catalog.ResolveRelease(MustParseReference("nano.default@22"))
	if !ok || manifestV22.Roots["chat"].String() != "chat.leader@4" || manifestV22.Roots["research_planner"].String() != "research.planner@6" ||
		manifestV22.Roots["research"].String() != "research.executor@15" || manifestV22.Roots["studio_report"].String() != "studio.report@1" {
		t.Fatalf("v22 manifest=%+v ok=%v", manifestV22, ok)
	}
	manifestV23, ok := catalog.ResolveRelease(MustParseReference("nano.default@23"))
	if !ok || manifestV23.Roots["chat"].String() != "chat.leader@5" || manifestV23.Roots["research_planner"].String() != "research.planner@7" ||
		manifestV23.Roots["research"].String() != "research.executor@15" || manifestV23.Roots["studio_report"].String() != "studio.report@2" {
		t.Fatalf("v23 manifest=%+v ok=%v", manifestV23, ok)
	}
	manifestV24, ok := catalog.ResolveRelease(MustParseReference("nano.default@24"))
	if !ok || manifestV24.Roots["chat"].String() != "chat.leader@6" || manifestV24.Roots["research_planner"].String() != "research.planner@7" ||
		manifestV24.Roots["research"].String() != "research.executor@15" || manifestV24.Roots["studio_report"].String() != "studio.report@2" {
		t.Fatalf("v24 manifest=%+v ok=%v", manifestV24, ok)
	}
	manifestV25, ok := catalog.ResolveRelease(MustParseReference("nano.default@25"))
	if !ok || manifestV25.Roots["chat"].String() != "chat.leader@6" || manifestV25.Roots["research_planner"].String() != "research.planner@7" ||
		manifestV25.Roots["research"].String() != "research.executor@16" || manifestV25.Roots["studio_report"].String() != "studio.report@2" {
		t.Fatalf("v25 manifest=%+v ok=%v", manifestV25, ok)
	}
	manifestV26, ok := catalog.ResolveRelease(MustParseReference("nano.default@26"))
	if !ok || manifestV26.Roots["research"].String() != "research.executor@17" {
		t.Fatalf("v26 manifest=%+v ok=%v", manifestV26, ok)
	}
	chatV4, ok := catalog.ResolveDefinition(MustParseReference("chat.leader@4"))
	if !ok || chatV4.Limits.LegacyPlanMutations != 12 || chatV4.Limits.ActionDecisions != 4 || chatV4.Limits.ModelCalls != 17 || chatV4.Prompts["chat_composer_bare"].String() != "agent.chat-composer-bare@3" || chatV4.Prompts["chat_composer_grounded"].String() != "agent.chat-composer-grounded@4" {
		t.Fatalf("chat v4=%+v ok=%v", chatV4, ok)
	}
	researchPolicy, ok := catalog.ResolveModelPolicy(MustParseReference("agent.deep-research-default@2"))
	if !ok || researchPolicy.TimeoutMS != 200000 || researchPolicy.MaxOutputTokens != 16384 {
		t.Fatalf("research policy=%+v ok=%v", researchPolicy, ok)
	}
	research, ok := catalog.ResolveDefinition(MustParseReference("research.executor@1"))
	if !ok || research.Limits.ModelCalls < 100 || research.Limits.Actions < 80 || research.Limits.ActionBatch < 4 {
		t.Fatalf("research definition=%+v ok=%v", research, ok)
	}
	researchV6, ok := catalog.ResolveDefinition(MustParseReference("research.executor@6"))
	if !ok || researchV6.Prompts["executor"].String() != "agent.deep-research-executor@4" || researchV6.Prompts["reporter"].String() != "agent.deep-research-reporter@3" {
		t.Fatalf("research v6 prompts=%+v ok=%v", researchV6.Prompts, ok)
	}
	researchV11, ok := catalog.ResolveDefinition(MustParseReference("research.executor@11"))
	if !ok || researchV11.Prompts["archival_compactor"].String() != "agent.deep-research-archival-compactor@2" || researchV11.Prompts["task_memory_compactor"].String() != "agent.deep-research-task-memory-compactor@2" {
		t.Fatalf("research v11 prompts=%+v ok=%v", researchV11.Prompts, ok)
	}
	researchV12, ok := catalog.ResolveDefinition(MustParseReference("research.executor@12"))
	if !ok || researchV12.Prompts["archival_compactor"].String() != "agent.deep-research-archival-compactor@3" || researchV12.Prompts["task_memory_compactor"].String() != "agent.deep-research-task-memory-compactor@3" {
		t.Fatalf("research v12 prompts=%+v ok=%v", researchV12.Prompts, ok)
	}
	researchV13, ok := catalog.ResolveDefinition(MustParseReference("research.executor@13"))
	if !ok || researchV13.Prompts["archival_compactor"].String() != "agent.deep-research-archival-compactor@3" || researchV13.Prompts["task_memory_compactor"].String() != "agent.deep-research-task-memory-compactor@4" {
		t.Fatalf("research v13 prompts=%+v ok=%v", researchV13.Prompts, ok)
	}
	researchV14, ok := catalog.ResolveDefinition(MustParseReference("research.executor@14"))
	if !ok || researchV14.Prompts["archival_compactor"].String() != "agent.deep-research-archival-compactor@3" ||
		researchV14.Prompts["task_memory_compactor"].String() != "agent.deep-research-task-memory-compactor@4" {
		t.Fatalf("research v14 prompts=%+v ok=%v", researchV14.Prompts, ok)
	}
	researchV15, ok := catalog.ResolveDefinition(MustParseReference("research.executor@15"))
	if !ok || researchV15.ModelPolicy.String() != "agent.deep-research-default@5" {
		t.Fatalf("research v15=%+v ok=%v", researchV15, ok)
	}
	researchV16, ok := catalog.ResolveDefinition(MustParseReference("research.executor@16"))
	if !ok || researchV16.ModelPolicy.String() != "agent.deep-research-default@5" || researchV16.Limits.ActionBatch != 8 {
		t.Fatalf("research v16=%+v ok=%v", researchV16, ok)
	}
	researchV17, ok := catalog.ResolveDefinition(MustParseReference("research.executor@17"))
	if !ok || len(researchV17.Skills) != 1 || researchV17.Skills[0].String() != "skill.research-workflow@2" {
		t.Fatalf("research v17=%+v ok=%v", researchV17, ok)
	}
	planner, ok := catalog.ResolveDefinition(MustParseReference("research.planner@1"))
	if !ok || len(planner.Skills) != 1 || planner.Skills[0].String() != "skill.grill-me@1" {
		t.Fatalf("planner definition=%+v ok=%v", planner, ok)
	}
}

func TestReferenceRejectsMutableOrNonCanonicalSelectors(t *testing.T) {
	for _, value := range []string{"", "latest", "chat.leader", "chat.leader@latest", "Chat.leader@1", "chat.leader@0", "chat.leader@01", "chat/leader@1", " chat.leader@1"} {
		if _, err := ParseReference(value); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	reference, err := ParseReference("chat.leader@12")
	if err != nil || reference.Identity != "chat.leader" || reference.Version != 12 || reference.String() != "chat.leader@12" {
		t.Fatalf("reference=%+v err=%v", reference, err)
	}
}

func TestLoadFSRejectsUnknownFieldsTrailingJSONAndIdentityConflicts(t *testing.T) {
	valid := minimalCatalogFS()
	tests := []struct {
		name   string
		mutate func(fstest.MapFS)
		want   string
	}{
		{
			name: "unknown definition field",
			mutate: func(files fstest.MapFS) {
				files["definitions/agent.test.v1.json"] = mapFile(`{"identity":"agent.test","version":1,"executor":"test","model_policy":"model.test@1","prompts":{"main":"prompt.test@1"},"contracts":{"input":"input.test@1","result":"result.test@1"},"tools":["tool"],"children":[],"limits":{"model_calls":1,"actions":1,"action_batch":1,"context_bytes":1024,"result_bytes":1024,"attempts":1},"unknown":true}`)
			},
			want: "unknown field",
		},
		{
			name: "trailing JSON",
			mutate: func(files fstest.MapFS) {
				files["model-policies/model.test.v1.json"] = mapFile(`{"identity":"model.test","version":1,"provider_model":"provider/model","temperature":0,"max_output_tokens":128,"timeout_ms":1000}{}`)
			},
			want: "trailing",
		},
		{
			name: "path identity conflict",
			mutate: func(files fstest.MapFS) {
				files["definitions/agent.test.v2.json"] = files["definitions/agent.test.v1.json"]
			},
			want: "path",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := cloneMapFS(valid)
			test.mutate(files)
			if _, err := LoadFS(files); err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(test.want)) {
				t.Fatalf("err=%v want substring %q", err, test.want)
			}
		})
	}
}

func TestCatalogRejectsUnresolvedAndCyclicConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(fstest.MapFS)
		want   string
	}{
		{
			name: "missing model policy",
			mutate: func(files fstest.MapFS) {
				delete(files, "model-policies/model.test.v1.json")
			},
			want: "model policy",
		},
		{
			name: "missing contract",
			mutate: func(files fstest.MapFS) {
				delete(files, "contracts/result.test.v1.schema.json")
			},
			want: "contract",
		},
		{
			name: "self cycle",
			mutate: func(files fstest.MapFS) {
				files["definitions/agent.test.v1.json"] = mapFile(`{"identity":"agent.test","version":1,"executor":"test","model_policy":"model.test@1","prompts":{"main":"prompt.test@1"},"contracts":{"input":"input.test@1","result":"result.test@1"},"tools":["tool"],"children":["agent.test@1"],"limits":{"model_calls":1,"actions":1,"action_batch":1,"context_bytes":1024,"result_bytes":1024,"attempts":1},"delegation":{"description":"call test agent"}}`)
			},
			want: "cycle",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := cloneMapFS(minimalCatalogFS())
			test.mutate(files)
			if _, err := LoadFS(files); err == nil || !strings.Contains(strings.ToLower(err.Error()), test.want) {
				t.Fatalf("err=%v want substring %q", err, test.want)
			}
		})
	}
}

func TestValidateBindingsAllowsOnlyCapabilityNarrowing(t *testing.T) {
	catalog, err := LoadFS(minimalCatalogFS())
	if err != nil {
		t.Fatal(err)
	}
	bindings := Bindings{
		Prompts: map[Reference]bool{MustParseReference("prompt.test@1"): true},
		Tools:   map[string]ToolCapability{"tool": {Scheduling: ToolOrderedSync}},
		Executors: map[string]ExecutorCapability{
			"test": {
				PromptPurposes: map[string]bool{"main": true}, Tools: map[string]bool{"tool": true},
				Contracts: map[Reference]bool{MustParseReference("input.test@1"): true, MustParseReference("result.test@1"): true},
				MaxLimits: Limits{ModelCalls: 2, Actions: 2, ActionBatch: 2, ContextBytes: 2048, ResultBytes: 2048, Attempts: 2},
			},
		},
	}
	if err := catalog.ValidateBindings(bindings); err != nil {
		t.Fatal(err)
	}

	bad := bindings
	bad.Executors = map[string]ExecutorCapability{
		"test": {
			PromptPurposes: map[string]bool{"main": true}, Tools: map[string]bool{"other": true},
			Contracts: map[Reference]bool{MustParseReference("input.test@1"): true, MustParseReference("result.test@1"): true},
			MaxLimits: Limits{ModelCalls: 1, Actions: 1, ActionBatch: 1, ContextBytes: 1024, ResultBytes: 1024, Attempts: 1},
		},
	}
	if err := catalog.ValidateBindings(bad); err == nil || !strings.Contains(strings.ToLower(err.Error()), "tool") {
		t.Fatalf("capability expansion err=%v", err)
	}
}

func TestValidateBindingsAcceptsParallelToolScheduling(t *testing.T) {
	catalog, err := LoadFS(minimalCatalogFS())
	if err != nil {
		t.Fatal(err)
	}
	bindings := Bindings{
		Prompts: map[Reference]bool{MustParseReference("prompt.test@1"): true},
		Tools:   map[string]ToolCapability{"tool": {Scheduling: ToolParallel}},
		Executors: map[string]ExecutorCapability{
			"test": {
				PromptPurposes: map[string]bool{"main": true}, Tools: map[string]bool{"tool": true},
				Contracts: map[Reference]bool{MustParseReference("input.test@1"): true, MustParseReference("result.test@1"): true},
				MaxLimits: Limits{ModelCalls: 1, Actions: 1, ActionBatch: 1, ContextBytes: 1024, ResultBytes: 1024, Attempts: 1},
			},
		},
	}
	if err := catalog.ValidateBindings(bindings); err != nil {
		t.Fatal(err)
	}

	bindings.Tools = map[string]ToolCapability{"tool": {Scheduling: ToolExclusiveDelegation}}
	if err := catalog.ValidateBindings(bindings); err == nil || !strings.Contains(strings.ToLower(err.Error()), "scheduling") {
		t.Fatalf("exclusive_delegation on a regular tool binding err=%v", err)
	}
}

func TestDefinitionSkillBindingsAreImmutableAndCapabilityNarrowed(t *testing.T) {
	files := minimalCatalogFS()
	files["definitions/agent.test.v1.json"] = mapFile(`{"identity":"agent.test","version":1,"executor":"test","model_policy":"model.test@1","prompts":{"main":"prompt.test@1"},"contracts":{"input":"input.test@1","result":"result.test@1"},"skills":["skill.grill-me@1"],"tools":["tool"],"children":[],"limits":{"model_calls":1,"actions":1,"action_batch":1,"context_bytes":1024,"result_bytes":1024,"attempts":1},"delegation":{"description":"call test agent"}}`)
	catalog, err := LoadFS(files)
	if err != nil {
		t.Fatal(err)
	}
	definition, ok := catalog.ResolveDefinition(MustParseReference("agent.test@1"))
	if !ok || len(definition.Skills) != 1 || definition.Skills[0].String() != "skill.grill-me@1" {
		t.Fatalf("definition=%+v ok=%v", definition, ok)
	}
	definition.Skills[0] = MustParseReference("mutated.skill@1")
	again, _ := catalog.ResolveDefinition(MustParseReference("agent.test@1"))
	if got := again.Skills[0].String(); got != "skill.grill-me@1" {
		t.Fatalf("catalog leaked mutable Skills slice: %s", got)
	}

	bindings := Bindings{
		Prompts: map[Reference]bool{MustParseReference("prompt.test@1"): true},
		Skills:  map[Reference]bool{MustParseReference("skill.grill-me@1"): true},
		Tools:   map[string]ToolCapability{"tool": {Scheduling: ToolOrderedSync}},
		Executors: map[string]ExecutorCapability{
			"test": {
				PromptPurposes: map[string]bool{"main": true}, Skills: map[Reference]bool{MustParseReference("skill.grill-me@1"): true}, Tools: map[string]bool{"tool": true},
				Contracts: map[Reference]bool{MustParseReference("input.test@1"): true, MustParseReference("result.test@1"): true},
				MaxLimits: Limits{ModelCalls: 1, Actions: 1, ActionBatch: 1, ContextBytes: 1024, ResultBytes: 1024, Attempts: 1},
			},
		},
	}
	if err := catalog.ValidateBindings(bindings); err != nil {
		t.Fatal(err)
	}
	delete(bindings.Executors["test"].Skills, MustParseReference("skill.grill-me@1"))
	if err := catalog.ValidateBindings(bindings); err == nil || !strings.Contains(strings.ToLower(err.Error()), "skill") {
		t.Fatalf("executor skill expansion err=%v", err)
	}
}

func TestDefinitionRejectsDuplicateSkills(t *testing.T) {
	files := minimalCatalogFS()
	files["definitions/agent.test.v1.json"] = mapFile(`{"identity":"agent.test","version":1,"executor":"test","model_policy":"model.test@1","prompts":{"main":"prompt.test@1"},"contracts":{"input":"input.test@1","result":"result.test@1"},"skills":["skill.grill-me@1","skill.grill-me@1"],"tools":["tool"],"children":[],"limits":{"model_calls":1,"actions":1,"action_batch":1,"context_bytes":1024,"result_bytes":1024,"attempts":1},"delegation":{"description":"call test agent"}}`)
	if _, err := LoadFS(files); err == nil || !strings.Contains(strings.ToLower(err.Error()), "skill") {
		t.Fatalf("duplicate skill err=%v", err)
	}
}

func TestGeneratedDelegationToolNameIsDeterministicAndBounded(t *testing.T) {
	reference := MustParseReference("research.source-discovery@1")
	name, err := DelegationToolName(reference)
	if err != nil {
		t.Fatal(err)
	}
	if name != "delegate.research.source-discovery.v1" {
		t.Fatalf("name=%q", name)
	}
	if _, err := DelegationToolName(Reference{Identity: strings.Repeat("a", 120), Version: 1}); err == nil {
		t.Fatal("accepted overlong generated MCP Tool name")
	}
}

func minimalCatalogFS() fstest.MapFS {
	return fstest.MapFS{
		"definitions/agent.test.v1.json":               mapFile(`{"identity":"agent.test","version":1,"executor":"test","model_policy":"model.test@1","prompts":{"main":"prompt.test@1"},"contracts":{"input":"input.test@1","result":"result.test@1"},"tools":["tool"],"children":[],"limits":{"model_calls":1,"actions":1,"action_batch":1,"context_bytes":1024,"result_bytes":1024,"attempts":1},"delegation":{"description":"call test agent"}}`),
		"model-policies/model.test.v1.json":            mapFile(`{"identity":"model.test","version":1,"provider_model":"provider/model","temperature":0,"max_output_tokens":128,"timeout_ms":1000}`),
		"provider-capabilities/provider.model.v1.json": mapFile(`{"identity":"provider.model","version":1,"provider_model":"provider/model","resolved_model":"model-1","context_window_tokens":1000,"max_input_tokens":900,"max_output_tokens":200,"tokenizer_identity":"test-tokenizer","tokenizer_version":"1","invocation_mode":"non_thinking"}`),
		"model-context-policies/context.test.v1.json":  mapFile(`{"identity":"context.test","version":1,"invocation_model_policy":"model.test@1","provider_capability":"provider.model@1","pinned_max_output_tokens":128,"soft_input_limit_tokens":700,"estimation_safety_tokens":100,"keep_recent_tokens":200,"summary_max_output_tokens":100,"overflow_retry_limit":1}`),
		"contracts/input.test.v1.schema.json":          mapFile(`{"identity":"input.test","version":1,"schema":{"type":"object","additionalProperties":false}}`),
		"contracts/result.test.v1.schema.json":         mapFile(`{"identity":"result.test","version":1,"schema":{"type":"object","additionalProperties":false}}`),
		"releases/nano.test.v1.json":                   mapFile(`{"identity":"nano.test","version":1,"roots":{"test":"agent.test@1"}}`),
	}
}

func mapFile(value string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(value), Mode: fs.FileMode(0o644)}
}

func cloneMapFS(source fstest.MapFS) fstest.MapFS {
	cloned := make(fstest.MapFS, len(source))
	for path, file := range source {
		copy := *file
		copy.Data = append([]byte(nil), file.Data...)
		cloned[path] = &copy
	}
	return cloned
}

func TestRetiredSourceDiscoveryDefinitionsStayArchivedAndResolvable(t *testing.T) {
	catalog := MustLoadEmbedded()
	for _, version := range []int{1, 2} {
		definition, ok := catalog.ResolveDefinition(Reference{Identity: "research.source-discovery", Version: version})
		if !ok || !definition.Archived || !strings.HasPrefix(definition.SourcePath, "definitions/") {
			t.Fatalf("historical child definition lost compatibility: %+v ok=%v", definition, ok)
		}
	}
	current, _ := catalog.ResolveRelease(MustParseReference(DefaultRelease))
	for _, root := range current.Roots {
		definition, _ := catalog.ResolveDefinition(root)
		if definition.Archived || len(definition.Children) != 0 {
			t.Fatalf("current release still uses fixed subagents: %+v", definition)
		}
	}
}

func TestReleaseV52PinsSourceTextTools(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@52"))
	if !ok || release.Roots["research"].String() != "research.executor@39" || release.Roots["chat"].String() != "chat.leader@7" ||
		release.Roots["research_planner"].String() != "research.planner@15" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@39"))
	if !ok || executor.Prompts["executor"].String() != "agent.deep-research-executor@16" || executor.Limits.InputTokens != 10_000_000 {
		t.Fatalf("executor=%+v ok=%v", executor, ok)
	}
	chat, ok := catalog.ResolveDefinition(MustParseReference("chat.leader@7"))
	if !ok || chat.Prompts["chat_composer_grounded"].String() != "agent.chat-composer-grounded@6" {
		t.Fatalf("chat=%+v ok=%v", chat, ok)
	}
}

func TestReleaseV53PinsCardFilteringAndEditTool(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@53"))
	if !ok || release.Roots["research"].String() != "research.executor@40" || release.Roots["chat"].String() != "chat.leader@7" ||
		release.Roots["research_planner"].String() != "research.planner@15" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@40"))
	if !ok || executor.Prompts["executor"].String() != "agent.deep-research-executor@17" || executor.Limits.InputTokens != 10_000_000 ||
		len(executor.Skills) != 2 || executor.Skills[1].String() != "skill.source-reading@3" {
		t.Fatalf("executor=%+v ok=%v", executor, ok)
	}
}

func TestReleaseV54SizesTheResearchTreeFromObservedRuns(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@54"))
	if !ok || release.Roots["research"].String() != "research.executor@41" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@41"))
	if !ok || executor.Limits.ModelCalls != 200 || executor.Limits.Actions != 360 || executor.Limits.InputTokens != 10_000_000 {
		t.Fatalf("executor=%+v ok=%v", executor, ok)
	}
}

func TestReleaseV55PinsTheCompletionDeclaration(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@55"))
	if !ok || release.Roots["research"].String() != "research.executor@42" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@42"))
	if !ok || executor.Prompts["executor"].String() != "agent.deep-research-executor@18" || executor.Limits.ModelCalls != 200 {
		t.Fatalf("executor=%+v ok=%v", executor, ok)
	}
}

func TestReleaseV56PinsDecisionLinkedPlanningAndTestedQuestions(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@56"))
	if !ok || release.Roots["research"].String() != "research.executor@43" || release.Roots["research_planner"].String() != "research.planner@16" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	planner, ok := catalog.ResolveDefinition(MustParseReference("research.planner@16"))
	if !ok || planner.Prompts["planner"].String() != "agent.deep-research-planner@14" {
		t.Fatalf("planner=%+v ok=%v", planner, ok)
	}
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@43"))
	if !ok || executor.Prompts["executor"].String() != "agent.deep-research-executor@19" {
		t.Fatalf("executor=%+v ok=%v", executor, ok)
	}
	skills := map[string]bool{}
	for _, skill := range executor.Skills {
		skills[skill.String()] = true
	}
	if !skills["skill.source-reading@4"] {
		t.Fatalf("executor skills=%v", executor.Skills)
	}
}

func TestReleaseV57AgesToolResultsAndBoundsTheLedger(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@57"))
	if !ok || release.Roots["research"].String() != "research.executor@44" || release.Roots["chat"].String() != "chat.leader@8" ||
		release.Roots["research_planner"].String() != "research.planner@16" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	// The new Definitions change only the runtime's context projection; they
	// keep the previous prompts, tools, Skills, policies, and limits.
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@44"))
	previous, _ := catalog.ResolveDefinition(MustParseReference("research.executor@43"))
	if !ok || executor.Prompts["executor"].String() != "agent.deep-research-executor@19" || executor.ModelPolicy != previous.ModelPolicy ||
		strings.Join(executor.Tools, ",") != strings.Join(previous.Tools, ",") || executor.Limits != previous.Limits || len(executor.Skills) != len(previous.Skills) {
		t.Fatalf("executor=%+v previous=%+v ok=%v", executor, previous, ok)
	}
	chat, ok := catalog.ResolveDefinition(MustParseReference("chat.leader@8"))
	previousChat, _ := catalog.ResolveDefinition(MustParseReference("chat.leader@7"))
	if !ok || chat.ModelPolicy != previousChat.ModelPolicy || strings.Join(chat.Tools, ",") != strings.Join(previousChat.Tools, ",") ||
		chat.Limits != previousChat.Limits || chat.Prompts["chat_composer_grounded"].String() != "agent.chat-composer-grounded@6" {
		t.Fatalf("chat=%+v previous=%+v ok=%v", chat, previousChat, ok)
	}
}

func TestReleaseV58FixesTheResearchRequestPrefix(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@58"))
	if !ok || release.Roots["research"].String() != "research.executor@45" || release.Roots["chat"].String() != "chat.leader@8" {
		t.Fatalf("release=%+v ok=%v", release, ok)
	}
	executor, ok := catalog.ResolveDefinition(MustParseReference("research.executor@45"))
	previous, _ := catalog.ResolveDefinition(MustParseReference("research.executor@44"))
	if !ok || executor.Prompts["executor"] != previous.Prompts["executor"] || executor.ModelPolicy != previous.ModelPolicy ||
		strings.Join(executor.Tools, ",") != strings.Join(previous.Tools, ",") || executor.Limits != previous.Limits {
		t.Fatalf("executor=%+v previous=%+v ok=%v", executor, previous, ok)
	}
}

func TestReleaseV61BoundsPlannerScoutingAndKeepsEveryOtherRoot(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@61"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@60"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		if root == "research_planner" {
			if reference.String() != "research.planner@19" {
				t.Fatalf("planner root=%s", reference)
			}
			continue
		}
		if reference != previous.Roots[root] {
			t.Fatalf("%s changed: %s -> %s", root, previous.Roots[root], reference)
		}
	}
	planner, ok := catalog.ResolveDefinition(MustParseReference("research.planner@19"))
	prior, priorOK := catalog.ResolveDefinition(MustParseReference("research.planner@18"))
	if !ok || !priorOK || planner.Prompts["planner"].String() != "agent.deep-research-planner@15" ||
		planner.ModelPolicy != prior.ModelPolicy || planner.Limits != prior.Limits {
		t.Fatalf("planner=%+v prior=%+v", planner, prior)
	}
}

func TestDefaultReleaseIsTheNewestEmbeddedRelease(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	pinned := MustParseReference(DefaultRelease)
	if _, ok := catalog.ResolveRelease(pinned); !ok {
		t.Fatalf("default release %s is not embedded", DefaultRelease)
	}
	for _, release := range catalog.Releases() {
		if reference := release.Reference(); reference.Identity == pinned.Identity && reference.Version > pinned.Version {
			t.Fatalf("%s exists but the default is still %s; move DefaultRelease when adding a release", reference, DefaultRelease)
		}
	}
}

func TestReleaseV62AsksPlannerForStrictJSONAndKeepsEveryOtherRoot(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@62"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@61"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		if want := previous.Roots[root]; root != "research_planner" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	planner, ok := catalog.ResolveDefinition(release.Roots["research_planner"])
	prior, priorOK := catalog.ResolveDefinition(previous.Roots["research_planner"])
	if !ok || !priorOK || planner.Version != 20 || planner.Prompts["planner"].String() != "agent.deep-research-planner@16" ||
		planner.ModelPolicy != prior.ModelPolicy || planner.Limits != prior.Limits {
		t.Fatalf("planner=%+v prior=%+v", planner, prior)
	}
}

func TestReleaseV63ReplaysRepeatedURLReadsAndKeepsEveryOtherRoot(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@63"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@62"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		if want := previous.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(previous.Roots["research"])
	if !ok || !priorOK || executor.Version != 48 || executor.ModelPolicy != prior.ModelPolicy || executor.Limits != prior.Limits ||
		strings.Join(executor.Tools, ",") != strings.Join(prior.Tools, ",") || len(executor.Prompts) != len(prior.Prompts) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
	for role, prompt := range prior.Prompts {
		if executor.Prompts[role] != prompt {
			t.Fatalf("prompt %s changed: %s -> %s", role, prompt, executor.Prompts[role])
		}
	}
}

func TestReleaseDRB1RunsResearchRootOnProSubagentsOnFlashAndKeepsEveryOtherRoot(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.drb@1"))
	base, baseOK := catalog.ResolveRelease(MustParseReference("nano.default@63"))
	if !ok || !baseOK || len(release.Roots) != len(base.Roots) {
		t.Fatalf("release=%+v base=%+v", release, base)
	}
	for root, reference := range release.Roots {
		if want := base.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(base.Roots["research"])
	if !ok || !priorOK || executor.Version != 49 || executor.ModelPolicy != MustParseReference("agent.deep-research-deepseek@3") ||
		executor.SubagentModelPolicy == nil || *executor.SubagentModelPolicy != prior.ModelPolicy ||
		executor.Limits != prior.Limits || strings.Join(executor.Tools, ",") != strings.Join(prior.Tools, ",") ||
		fmt.Sprint(executor.Skills) != fmt.Sprint(prior.Skills) || len(executor.Prompts) != len(prior.Prompts) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
	for role, prompt := range prior.Prompts {
		if executor.Prompts[role] != prompt {
			t.Fatalf("prompt %s changed: %s -> %s", role, prompt, executor.Prompts[role])
		}
	}
}

func TestReleaseV64HandsThePlanOverThroughATool(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@64"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@63"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		if want := previous.Roots[root]; root != "research_planner" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	planner, ok := catalog.ResolveDefinition(release.Roots["research_planner"])
	prior, priorOK := catalog.ResolveDefinition(previous.Roots["research_planner"])
	if !ok || !priorOK || planner.Version != 21 || planner.Prompts["planner"].String() != "agent.deep-research-planner@17" ||
		planner.ModelPolicy != prior.ModelPolicy || planner.Limits != prior.Limits || fmt.Sprint(planner.Skills) != fmt.Sprint(prior.Skills) ||
		strings.Join(planner.Tools, ",") != "read_skill,request_user_input,submit_research_plan,web_search" {
		t.Fatalf("planner=%+v prior=%+v", planner, prior)
	}
}

func TestReleaseV65EndsSubagentsWhoseBudgetIsSpent(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@65"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@64"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		if want := previous.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(previous.Roots["research"])
	if !ok || !priorOK || executor.Version != 52 || executor.ModelPolicy != prior.ModelPolicy || executor.Limits != prior.Limits ||
		strings.Join(executor.Tools, ",") != strings.Join(prior.Tools, ",") || fmt.Sprint(executor.Skills) != fmt.Sprint(prior.Skills) ||
		fmt.Sprint(executor.Prompts) != fmt.Sprint(prior.Prompts) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
}

func TestReleaseV66HandsThePlanOverAsMarkdown(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@66"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@65"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		if want := previous.Roots[root]; root != "research_planner" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	planner, ok := catalog.ResolveDefinition(release.Roots["research_planner"])
	prior, priorOK := catalog.ResolveDefinition(previous.Roots["research_planner"])
	if !ok || !priorOK || planner.Version != 22 || planner.Prompts["planner"].String() != "agent.deep-research-planner@18" ||
		planner.ModelPolicy != prior.ModelPolicy || planner.Limits != prior.Limits || fmt.Sprint(planner.Skills) != fmt.Sprint(prior.Skills) ||
		strings.Join(planner.Tools, ",") != "ask_member,propose_research_plan,read_skill,web_search" {
		t.Fatalf("planner=%+v prior=%+v", planner, prior)
	}
}

func TestReleaseDRB2WritesTheReportOnceAfterResearchAndKeepsEverythingElse(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.drb@2"))
	base, baseOK := catalog.ResolveRelease(MustParseReference("nano.drb@1"))
	if !ok || !baseOK || len(release.Roots) != len(base.Roots) {
		t.Fatalf("release=%+v base=%+v", release, base)
	}
	for root, reference := range release.Roots {
		if want := base.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(base.Roots["research"])
	if !ok || !priorOK || executor.Version != 50 || executor.ModelPolicy != prior.ModelPolicy ||
		executor.SubagentModelPolicy == nil || prior.SubagentModelPolicy == nil || *executor.SubagentModelPolicy != *prior.SubagentModelPolicy ||
		executor.Limits != prior.Limits || strings.Join(executor.Tools, ",") != strings.Join(prior.Tools, ",") ||
		fmt.Sprint(executor.Skills) != fmt.Sprint(prior.Skills) || len(executor.Prompts) != len(prior.Prompts) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
	for role, prompt := range prior.Prompts {
		want := prompt
		if role == "executor" {
			want = MustParseReference("agent.deep-research-executor@20")
		}
		if executor.Prompts[role] != want {
			t.Fatalf("prompt %s: got %s, want %s", role, executor.Prompts[role], want)
		}
	}
}

func TestReleaseDRB3OnlyCapsScoutsOverDRB2(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.drb@3"))
	base, baseOK := catalog.ResolveRelease(MustParseReference("nano.drb@2"))
	if !ok || !baseOK || len(release.Roots) != len(base.Roots) {
		t.Fatalf("release=%+v base=%+v", release, base)
	}
	for root, reference := range release.Roots {
		if want := base.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(base.Roots["research"])
	if !ok || !priorOK || executor.Version != 51 || prior.Version != 50 {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
	// The scout cap is runtime behavior keyed on the version; the
	// Definition itself must not change.
	executor.Version, executor.SHA256, executor.SourcePath = prior.Version, prior.SHA256, prior.SourcePath
	if fmt.Sprintf("%+v", executor) != fmt.Sprintf("%+v", prior) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
}

func TestReleaseDRB4OnlyRenumbersTheExecutorOverDRB3(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.drb@4"))
	base, baseOK := catalog.ResolveRelease(MustParseReference("nano.drb@3"))
	if !ok || !baseOK || len(release.Roots) != len(base.Roots) {
		t.Fatalf("release=%+v base=%+v", release, base)
	}
	for root, reference := range release.Roots {
		if want := base.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(base.Roots["research"])
	if !ok || !priorOK || executor.Version != 53 || prior.Version != 51 {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
	// Waiting for Source imports is runtime behavior keyed on the version;
	// the Definition itself must not change.
	executor.Version, executor.SHA256, executor.SourcePath = prior.Version, prior.SHA256, prior.SourcePath
	if fmt.Sprintf("%+v", executor) != fmt.Sprintf("%+v", prior) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
}

func TestReleaseDRB5RaisesBudgetsAndPromptOverDRB4(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.drb@5"))
	base, baseOK := catalog.ResolveRelease(MustParseReference("nano.drb@4"))
	if !ok || !baseOK || len(release.Roots) != len(base.Roots) {
		t.Fatalf("release=%+v base=%+v", release, base)
	}
	for root, reference := range release.Roots {
		if want := base.Roots[root]; root != "research" && reference != want {
			t.Fatalf("%s changed: %s -> %s", root, want, reference)
		}
	}
	executor, ok := catalog.ResolveDefinition(release.Roots["research"])
	prior, priorOK := catalog.ResolveDefinition(base.Roots["research"])
	if !ok || !priorOK || executor.Version != 54 || prior.Version != 53 {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
	// DRB task 59 on executor 53 spent the whole tree budget (360 Actions,
	// 191 of 200 model calls, 10.8M input tokens) and starved its last readers.
	if executor.Prompts["executor"].String() != "agent.deep-research-executor@21" ||
		executor.Limits.Actions != 600 || executor.Limits.ModelCalls != 300 || executor.Limits.InputTokens != 16_000_000 {
		t.Fatalf("executor=%+v", executor)
	}
	executor.Version, executor.SHA256, executor.SourcePath = prior.Version, prior.SHA256, prior.SourcePath
	executor.Prompts = prior.Prompts
	executor.Limits.Actions, executor.Limits.ModelCalls, executor.Limits.InputTokens = prior.Limits.Actions, prior.Limits.ModelCalls, prior.Limits.InputTokens
	if fmt.Sprintf("%+v", executor) != fmt.Sprintf("%+v", prior) {
		t.Fatalf("executor=%+v prior=%+v", executor, prior)
	}
}

func TestReleaseV67MovesChatAndStudioToFlashAndKeepsResearch(t *testing.T) {
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(MustParseReference("nano.default@67"))
	previous, previousOK := catalog.ResolveRelease(MustParseReference("nano.default@66"))
	if !ok || !previousOK || len(release.Roots) != len(previous.Roots) {
		t.Fatalf("release=%+v previous=%+v", release, previous)
	}
	for root, reference := range release.Roots {
		want := previous.Roots[root]
		if root != "chat" && !strings.HasPrefix(root, "studio_") {
			if reference != want {
				t.Fatalf("%s changed: %s -> %s", root, want, reference)
			}
			continue
		}
		definition, ok := catalog.ResolveDefinition(reference)
		prior, priorOK := catalog.ResolveDefinition(want)
		if !ok || !priorOK || definition.Version != prior.Version+1 || definition.Executor != prior.Executor ||
			fmt.Sprint(definition.Prompts) != fmt.Sprint(prior.Prompts) || fmt.Sprint(definition.Contracts) != fmt.Sprint(prior.Contracts) ||
			strings.Join(definition.Tools, ",") != strings.Join(prior.Tools, ",") || definition.Limits != prior.Limits {
			t.Fatalf("%s: definition=%+v prior=%+v", root, definition, prior)
		}
		policy, ok := catalog.ResolveModelPolicy(definition.ModelPolicy)
		priorPolicy, priorPolicyOK := catalog.ResolveModelPolicy(prior.ModelPolicy)
		if !ok || !priorPolicyOK || policy.ProviderModel != "openrouter/deepseek/deepseek-v4-flash" ||
			policy.Temperature != priorPolicy.Temperature || policy.MaxOutputTokens != priorPolicy.MaxOutputTokens ||
			policy.TimeoutMS <= 73_255 {
			t.Fatalf("%s: policy=%+v prior=%+v", root, policy, priorPolicy)
		}
		resolved, err := catalog.ResolveModelContextPolicy(policy.Reference())
		if err != nil || resolved.Capability.ProviderModel != policy.ProviderModel || resolved.Capability.InvocationMode != "non_thinking" {
			t.Fatalf("%s: context=%+v err=%v", root, resolved, err)
		}
	}
}
