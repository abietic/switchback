package arguspatch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	app "github.com/abietic/switchback/internal/taskorchestration/application"
)

type targets map[string]app.PatchReviewTarget

func (m targets) PatchReviewTarget(_ context.Context, scope app.DeliveryReviewScope, key string) (app.PatchReviewTarget, error) {
	target, ok := m[key]
	if !ok || target.TaskID != scope.TaskID {
		return target, app.ErrDeliveryReviewUnavailable
	}
	return target, nil
}

func fixture(t app.PatchReviewTarget, prev string) result {
	return result{SchemaVersion: "argus.patch_review_result.v1alpha1", PolicySHA256: strings.Repeat("a", 64),
		HeadCommit: strings.Repeat("e", 40), SourceRunID: "source", FormalRunID: "formal",
		Request: request{SchemaVersion: "argus.patch_review_request.v1alpha1", IdempotencyKey: "key-" + t.ArtifactID,
			ArtifactID: t.ArtifactID, TaskID: t.TaskID, WorkerRunID: t.WorkerRunID, TaskRevision: t.TaskRevision, ArtifactSHA256: t.ArtifactSHA256,
			BaseCommit: t.BaseCommit, BaseSourceSHA256: t.BaseSourceSHA256, SourceSHA256: strings.Repeat("f", 64), Profile: "patch-pi.v1", PreviousReviewID: prev},
		Coverage: "partial", Assessment: "inconclusive", Dimensions: []string{"correctness"}, Findings: []finding{}, Recurring: []string{}, NotObserved: []string{}}
}

func stage(t *testing.T, dir, name string, r result, alter func(*envelope)) string {
	t.Helper()
	r.ReviewID = "patch-" + sum([]byte(r.Request.IdempotencyKey))
	req, _ := json.Marshal(r.Request)
	r.RequestSHA256 = sum(req)
	data, _ := json.Marshal(r)
	raw := append(data, '\n')
	e := envelope{Result: string(raw), ResultSHA256: sum(raw), PostApplySHA256: strings.Repeat("f", 64), PolicySHA256: strings.Repeat("a", 64)}
	if alter != nil {
		alter(&e)
	}
	b, _ := json.Marshal(e)
	if err := os.WriteFile(filepath.Join(dir, name+".json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	return r.ReviewID
}

func TestStaticReceiptBindsIndependentReplayAndExactRequest(t *testing.T) {
	target := app.PatchReviewTarget{TaskID: "task", ArtifactID: "patch", WorkerRunID: "run", TaskRevision: 4, BaseCommit: strings.Repeat("a", 40), BaseSourceSHA256: strings.Repeat("b", 64), ArtifactSHA256: strings.Repeat("c", 64)}
	input := app.PatchReviewInput{Target: target}
	post := strings.Repeat("d", 64)
	r := fixture(target, "")
	req, err := StaticRequest(input, post)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(req, &r.Request); err != nil {
		t.Fatal(err)
	}
	r.Dimensions = []string{}
	r.FormalRunID = ""
	r.RequestSHA256 = sum(req)
	r.ReviewID = "patch-" + sum([]byte(r.Request.IdempotencyKey))
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	line := append(encoded, '\n')
	got, err := VerifyStatic(input, post, r.PolicySHA256, line)
	if err != nil || got.Review.ResultSHA256 != sum(line) || got.Review.Assessment != "inconclusive" {
		t.Fatalf("review=%+v err=%v", got.Review, err)
	}
	for _, bad := range [][]byte{encoded, append(line, '\n'), append([]byte(" "), line...)} {
		if _, err := VerifyStatic(input, post, r.PolicySHA256, bad); err == nil {
			t.Fatal("accepted noncanonical CLI output")
		}
	}
	if _, err := VerifyStatic(input, target.BaseSourceSHA256, r.PolicySHA256, line); err == nil {
		t.Fatal("accepted clean tree in place of post-apply digest")
	}
	if _, err := VerifyStatic(input, post, strings.Repeat("0", 64), line); err == nil {
		t.Fatal("accepted policy drift")
	}
	input.Target.TaskRevision++
	if _, err := VerifyStatic(input, post, r.PolicySHA256, line); err == nil {
		t.Fatal("accepted stale receipt")
	}
}

func TestFrozenPatchHistory(t *testing.T) {
	a := app.PatchReviewTarget{TaskID: "task", ArtifactID: "a", WorkerRunID: "run-1", TaskRevision: 4, BaseCommit: strings.Repeat("b", 40), BaseSourceSHA256: strings.Repeat("c", 64), ArtifactSHA256: strings.Repeat("d", 64)}
	b := a
	b.ArtifactID, b.WorkerRunID, b.TaskRevision, b.ArtifactSHA256 = "b", "run-2", 6, strings.Repeat("1", 64)
	b.PreviousRunID, b.TargetArtifactID, b.TargetSHA256 = a.WorkerRunID, a.ArtifactID, a.ArtifactSHA256
	dir := t.TempDir()
	reader := Reader{Targets: targets{"a": a, "b": b}, Directory: dir}
	scope := app.DeliveryReviewScope{TaskID: "task"}
	read := func(key string) (*app.PatchReview, error) {
		result, err := reader.ReadPatchReview(t.Context(), scope, key)
		return result.Receipt, err
	}
	if _, err := read("a"); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
		t.Fatal(err)
	}
	first := fixture(a, "")
	first.Coverage, first.Assessment = "complete", "findings"
	first.Findings = []finding{{ID: "first-finding", Fingerprint: strings.Repeat("2", 64), PatchFinding: app.PatchFinding{Path: "pkg/x.go", Side: "new", Line: 11, Severity: "high", Summary: "Check the return value."}}}
	prev := stage(t, dir, "a", first, nil)
	second := fixture(b, prev)
	stage(t, dir, "b", second, nil)
	old, err := read("a")
	if err != nil || old.Assessment != "findings" || len(old.Findings) != 1 || old.Findings[0].Line != 11 {
		t.Fatalf("first: %+v %v", old, err)
	}
	current, err := read("b")
	if err != nil || current.PreviousReviewID != old.ReviewID || current.Assessment != "inconclusive" || current.TaskRevision != 6 || len(current.Findings) != 0 {
		t.Fatalf("second: %+v %v", current, err)
	}
	raw, _ := json.Marshal(current)
	if strings.Contains(string(raw), "idempotency") || strings.Contains(string(raw), "formal") || strings.Contains(string(raw), "verdict") {
		t.Fatal("private fields or report verdict leaked")
	}
	for name, change := range map[string]func(*result){
		"task":                 func(r *result) { r.Request.TaskID = "other" },
		"accepted revision":    func(r *result) { r.Request.TaskRevision = 7 },
		"run":                  func(r *result) { r.Request.WorkerRunID = a.WorkerRunID },
		"artifact":             func(r *result) { r.Request.ArtifactID = a.ArtifactID },
		"patch":                func(r *result) { r.Request.ArtifactSHA256 = a.ArtifactSHA256 },
		"base":                 func(r *result) { r.Request.BaseCommit = strings.Repeat("3", 40) },
		"pre":                  func(r *result) { r.Request.BaseSourceSHA256 = r.Request.SourceSHA256 },
		"post":                 func(r *result) { r.Request.SourceSHA256 = r.Request.BaseSourceSHA256 },
		"predecessor":          func(r *result) { r.Request.PreviousReviewID = "patch-" + strings.Repeat("c", 64) },
		"policy":               func(r *result) { r.PolicySHA256 = strings.Repeat("4", 64) },
		"profile":              func(r *result) { r.Request.Profile = "patch-static.v1"; r.Dimensions = []string{}; r.FormalRunID = "" },
		"partial is not clean": func(r *result) { r.Assessment = "no_findings" },
		"unlocated":            func(r *result) { r.Findings = append([]finding(nil), first.Findings...); r.Findings[0].Line = 0 },
		"absolute path": func(r *result) {
			r.Findings = append([]finding(nil), first.Findings...)
			r.Findings[0].Path = "/private/path"
		},
		"invalid dimensions": func(r *result) { r.Dimensions = []string{"b", "a"} },
	} {
		t.Run(name, func(t *testing.T) {
			altered := second
			change(&altered)
			stage(t, dir, "b", altered, nil)
			if _, err := read("b"); !errors.Is(err, invalid) {
				t.Fatalf("accepted mismatch: %v", err)
			}
		})
	}
	for _, change := range []func(*envelope){
		func(e *envelope) { e.ResultSHA256 = strings.Repeat("b", 64) },
		func(e *envelope) {
			e.Result = strings.TrimSuffix(e.Result, "\n")
			e.ResultSHA256 = sum([]byte(e.Result))
		},
		func(e *envelope) {
			e.Result = strings.Replace(e.Result, "{", `{"coverage":"complete",`, 1)
			e.ResultSHA256 = sum([]byte(e.Result))
		},
	} {
		stage(t, dir, "b", second, change)
		if _, err := read("b"); !errors.Is(err, invalid) {
			t.Fatalf("accepted malformed CLI: %v", err)
		}
	}
	stage(t, dir, "b", second, nil)
	if err := os.Rename(filepath.Join(dir, "a.json"), filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	if _, err := read("b"); !errors.Is(err, app.ErrDeliveryReviewUnavailable) {
		t.Fatal("missing predecessor")
	}
	if err := os.Symlink("moved", filepath.Join(dir, "a.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := read("a"); !errors.Is(err, invalid) {
		t.Fatal("followed symlink")
	}
}
