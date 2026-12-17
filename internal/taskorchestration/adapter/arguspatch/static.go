package arguspatch

import (
	"encoding/json"

	app "github.com/abietic/switchback/internal/taskorchestration/application"
)

// StaticRequest follows the host bridge's key convention. Neither the
// attempt nor the subprocess stage path participates in delivery identity.
func StaticRequest(input app.PatchReviewInput, post string) ([]byte, error) {
	t := input.Target
	if !digest.MatchString(post) || !commit.MatchString(t.BaseCommit) || !digest.MatchString(t.BaseSourceSHA256) || !digest.MatchString(t.ArtifactSHA256) || t.TaskRevision == 0 ||
		!id.MatchString(t.TaskID) || !id.MatchString(t.ArtifactID) || !id.MatchString(t.WorkerRunID) ||
		(t.PreviousRunID == "") != (input.PreviousReviewID == "") {
		return nil, invalid
	}
	key, err := json.Marshal([]any{t.TaskID, t.TaskRevision, t.WorkerRunID, t.ArtifactID, false})
	if err != nil {
		return nil, err
	}
	return json.Marshal(request{
		SchemaVersion: "argus.patch_review_request.v1alpha1", IdempotencyKey: sum(key),
		TaskID: t.TaskID, TaskRevision: t.TaskRevision, WorkerRunID: t.WorkerRunID, ArtifactID: t.ArtifactID, ArtifactSHA256: t.ArtifactSHA256,
		BaseCommit: t.BaseCommit, BaseSourceSHA256: t.BaseSourceSHA256, SourceSHA256: post, Profile: "patch-static.v1", PreviousReviewID: input.PreviousReviewID,
	})
}

func VerifyStatic(input app.PatchReviewInput, post, policy string, stdout []byte) (app.VerifiedPatchReview, error) {
	var empty app.VerifiedPatchReview
	expected, err := StaticRequest(input, post)
	var got result
	if err != nil || json.Unmarshal(stdout, &got) != nil || got.RequestSHA256 != sum(expected) || got.PolicySHA256 != policy {
		return empty, invalid
	}
	raw, err := json.Marshal(envelope{Result: string(stdout), ResultSHA256: sum(stdout), PolicySHA256: policy, PostApplySHA256: post})
	if err != nil || len(raw) > 4<<20 {
		return empty, invalid
	}
	review, err := decodeReceipt(raw, input.Target)
	if err != nil {
		return empty, err
	}
	return app.VerifiedPatchReview{Review: review, Envelope: raw}, nil
}
