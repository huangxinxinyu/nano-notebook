package sourceprojection

import (
	"context"
	"errors"
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/models"
	"github.com/huangxinxinyu/nano-notebook/internal/retrieval"
	"github.com/huangxinxinyu/nano-notebook/internal/sourceprocessing"
)

type failingEmbedder struct{ err error }

func (e failingEmbedder) Embed(context.Context, models.EmbeddingRequest) (models.EmbeddingOutcome, error) {
	return models.EmbeddingOutcome{}, e.err
}

// A slow or unreachable provider must leave the job for retry; only an
// answer that can never succeed fails the Source as projection_invalid.
func TestEmbedLeavesTransientProviderFailuresRetryable(t *testing.T) {
	t.Parallel()

	version := retrieval.IndexVersion{Config: retrieval.IndexConfig{
		EmbeddingModel: "gemini/gemini-embedding-2", EmbeddingDimensions: 3,
		EmbeddingProfileID: retrieval.EmbeddingProfileGeminiRetrievalV1,
	}}
	for _, test := range []struct {
		kind      models.ErrorKind
		permanent bool
	}{
		{models.ErrorTimeout, false},
		{models.ErrorUnavailable, false},
		{models.ErrorInvalidResponse, true},
		{models.ErrorRejected, true},
	} {
		projection := &Projection{embedder: failingEmbedder{err: &models.ModelError{Kind: test.kind, Err: errors.New("provider")}}}
		_, err := projection.embed(context.Background(), version, "Title", []string{"text"})
		if err == nil || errors.Is(err, sourceprocessing.ErrProjectionInvalid) != test.permanent {
			t.Fatalf("%s: err=%v, want permanent=%v", test.kind, err, test.permanent)
		}
	}
}
