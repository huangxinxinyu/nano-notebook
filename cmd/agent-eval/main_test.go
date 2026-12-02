package main

import (
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/agentcatalog"
)

func TestAgentEvalDefaultsToCurrentAgentRelease(t *testing.T) {
	if _, ok := agentcatalog.MustLoadEmbedded().ResolveRelease(agentcatalog.MustParseReference(defaultAgentRelease)); !ok || defaultAgentRelease != agentcatalog.DefaultRelease {
		t.Fatalf("default Agent release=%q", defaultAgentRelease)
	}
}
