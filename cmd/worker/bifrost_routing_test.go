package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
)

// unroutableDefaultModels are Worker defaults that no committed Bifrost config
// serves yet. Each entry is a known product gap; remove it once a provider
// routes the model.
var unroutableDefaultModels = map[string]string{
	"openai/whisper-1": "no openai provider in Bifrost; audio Sources fail transcription",
}

// A model missing from a Bifrost key's allowlist fails every call with an
// immediate 400, so the Worker's defaults, the retrieval models it bootstraps
// and every model pinned by the default release must be routable.
func TestWorkerDefaultModelsAreRoutableThroughBifrost(t *testing.T) {
	for _, name := range []string{"NANO_CHAT_MODEL", "NANO_RESEARCH_MODEL", "NANO_SOURCE_VISION_MODEL", "NANO_SOURCE_TRANSCRIPTION_MODEL", "NANO_AGENT_RELEASE", "NANO_RETRIEVAL_BOOTSTRAP_CONFIG_PATH"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	config, err := loadWorkerConfig()
	if err != nil {
		t.Fatal(err)
	}
	models := map[string]string{
		config.LeaderModel:              "NANO_CHAT_MODEL default",
		config.ResearchModel:            "NANO_RESEARCH_MODEL default",
		config.SourceVisionModel:        "NANO_SOURCE_VISION_MODEL default",
		config.SourceTranscriptionModel: "NANO_SOURCE_TRANSCRIPTION_MODEL default",
	}

	payload, err := os.ReadFile(filepathFromRepo(config.RetrievalBootstrapConfigPath))
	if err != nil {
		t.Fatal(err)
	}
	var pinned struct {
		Index struct {
			EmbeddingModel string `json:"embedding_model"`
			RerankerID     string `json:"reranker_id"`
		} `json:"index"`
	}
	if err := json.Unmarshal(payload, &pinned); err != nil {
		t.Fatal(err)
	}
	models[pinned.Index.EmbeddingModel] = "retrieval embedding model"
	models[pinned.Index.RerankerID] = "retrieval reranker"

	catalog, err := agentcatalog.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	release, ok := catalog.ResolveRelease(config.AgentRelease)
	if !ok {
		t.Fatalf("release %s not in catalog", config.AgentRelease)
	}
	seen := map[agentcatalog.Reference]bool{}
	var walk func(agentcatalog.Reference)
	walk = func(reference agentcatalog.Reference) {
		if seen[reference] {
			return
		}
		seen[reference] = true
		definition, ok := catalog.ResolveDefinition(reference)
		if !ok {
			t.Fatalf("definition %s not in catalog", reference)
		}
		policies := []agentcatalog.Reference{definition.ModelPolicy}
		if definition.SubagentModelPolicy != nil {
			policies = append(policies, *definition.SubagentModelPolicy)
		}
		for _, policyReference := range policies {
			policy, ok := catalog.ResolveModelPolicy(policyReference)
			if !ok {
				t.Fatalf("model policy %s not in catalog", policyReference)
			}
			models[policy.ProviderModel] = "model policy " + policyReference.String() + " in " + release.Reference().String()
		}
		for _, child := range definition.Children {
			walk(child)
		}
	}
	for _, root := range release.Roots {
		walk(root)
	}

	for _, path := range []string{"config.json", "config.prod.json"} {
		allowed := loadBifrostAllowlist(t, filepathFromRepo(filepath.Join("infra", "bifrost", path)))
		for model, origin := range models {
			routable := allowed[model]
			if gap, known := unroutableDefaultModels[model]; known {
				if routable {
					t.Errorf("%s now routes %s (%s); remove it from unroutableDefaultModels", path, model, gap)
				}
				continue
			}
			if !routable {
				t.Errorf("%s does not route %s (%s); add it to the provider key's models", path, model, origin)
			}
		}
	}
}

// loadBifrostAllowlist returns every "<provider>/<model>" a config routes.
// Bifrost strips the provider prefix before matching a key's models list.
func loadBifrostAllowlist(t *testing.T, path string) map[string]bool {
	t.Helper()
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Providers map[string]struct {
			Keys []struct {
				Models []string `json:"models"`
			} `json:"keys"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(payload, &config); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	allowed := map[string]bool{}
	for provider, settings := range config.Providers {
		for _, key := range settings.Keys {
			for _, model := range key.Models {
				allowed[provider+"/"+model] = true
			}
		}
	}
	return allowed
}

// filepathFromRepo resolves a repo-relative path from this package directory.
func filepathFromRepo(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join("..", "..", path)
}
