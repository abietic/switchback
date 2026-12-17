package gatewayhttp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contractsv1 "github.com/abietic/switchback/internal/contracts/v1"
	taskapp "github.com/abietic/switchback/internal/taskorchestration/application"
)

func TestDeliveryReviewRouteRequiresReviewerAndUsesDeploymentScope(t *testing.T) {
	token := strings.Repeat("x", 40)
	store := &deliveryReviewTestStore{}
	handler, err := NewHandlerWithOptions(HandlerOptions{
		Actor:    FixedActor{TenantID: "tenant-local", UserID: "user-local"},
		Commands: unavailableCommands{},
		DeliveryReview: DeliveryReviewOptions{
			Store: store, WorkspaceID: "workspace-local", TokenSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(token))),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/tasks/task-example/delivery-review"
	sha := strings.Repeat("a", 64)
	input := contractsv1.DeliveryReview{
		SchemaVersion: contractsv1.DeliveryReviewSchemaVersion, ExpectedTaskRevision: 4,
		WorkerRunID: "run-example", ArtifactID: "artifact-example", ReviewRunID: "review-example",
		ArtifactSHA256: sha, ReviewResultSHA256: sha, Verdict: "passed", Findings: []contractsv1.DeliveryFinding{},
	}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, path, nil))
	if get.Code != http.StatusOK || get.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("GET response = %d %s %s", get.Code, get.Header().Get("Cache-Control"), get.Body)
	}
	for _, item := range []struct {
		name, payload string
		bearers       []string
		want          int
	}{
		{"missing token", string(payload), nil, http.StatusUnauthorized},
		{"wrong token", string(payload), []string{"Bearer " + strings.Repeat("z", 40)}, http.StatusUnauthorized},
		{"duplicate authorization", string(payload), []string{"Bearer " + token, "Bearer " + token}, http.StatusUnauthorized},
		{"caller-supplied actor", strings.TrimSuffix(string(payload), "}") + `,"user_id":"someone-else"}`, []string{"Bearer " + token}, http.StatusBadRequest},
		{"verified reviewer", string(payload), []string{"Bearer " + token}, http.StatusOK},
	} {
		t.Run(item.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(item.payload))
			for _, bearer := range item.bearers {
				request.Header.Add("Authorization", bearer)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != item.want {
				t.Fatalf("POST response = %d %s, want %d", response.Code, response.Body, item.want)
			}
		})
	}
	want := taskapp.DeliveryReviewScope{Actor: taskapp.Actor{TenantID: "tenant-local", UserID: "user-local"}, WorkspaceID: "workspace-local", TaskID: "task-example"}
	const artifactPath = "/api/v1/tasks/task-example/artifacts/artifact-example/delivery-review"
	historic := httptest.NewRecorder()
	handler.ServeHTTP(historic, httptest.NewRequest(http.MethodGet, artifactPath, nil))
	if historic.Code != http.StatusOK || store.artifactID != "artifact-example" {
		t.Fatalf("artifact review path: %d %s", historic.Code, historic.Body)
	}
	if store.read != want || store.write != want || store.writes != 1 {
		t.Fatalf("unexpected store calls: %+v", store)
	}
	store.progress = &taskapp.ArtifactReviewProgress{State: "retrying", ArtifactID: "artifact-example", WorkerRunID: "run-example", ArtifactSHA256: sha}
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, httptest.NewRequest(http.MethodGet, artifactPath, nil))
	var missing struct {
		Code         string                          `json:"code"`
		ReviewStatus *taskapp.ArtifactReviewProgress `json:"review_status"`
	}
	if err := json.Unmarshal(status.Body.Bytes(), &missing); err != nil || status.Code != http.StatusNotFound ||
		status.Header().Get("Cache-Control") != "private, no-store" || missing.Code != "target_unavailable" ||
		missing.ReviewStatus == nil || *missing.ReviewStatus != *store.progress {
		t.Fatalf("status response: %d %s (%v)", status.Code, status.Body, err)
	}
}

type deliveryReviewTestStore struct {
	read, write taskapp.DeliveryReviewScope
	writes      int
	artifactID  string
	progress    *taskapp.ArtifactReviewProgress
}

func (store *deliveryReviewTestStore) ReadDeliveryReview(_ context.Context, scope taskapp.DeliveryReviewScope) (taskapp.CurrentDeliveryReview, error) {
	store.read = scope
	return taskapp.CurrentDeliveryReview{TaskRevision: 4}, nil
}

func (store *deliveryReviewTestStore) ReadArtifactDeliveryReview(_ context.Context, scope taskapp.DeliveryReviewScope, id string) (taskapp.ArtifactDeliveryReview, error) {
	store.read, store.artifactID = scope, id
	if store.progress != nil {
		return taskapp.ArtifactDeliveryReview{Progress: store.progress}, nil
	}
	return taskapp.ArtifactDeliveryReview{Receipt: &taskapp.DeliveryReviewReceipt{
		DeliveryReview: contractsv1.DeliveryReview{ArtifactID: id}, Reviewer: "argus",
	}}, nil
}

func (store *deliveryReviewTestStore) RecordDeliveryReview(_ context.Context, scope taskapp.DeliveryReviewScope, review contractsv1.DeliveryReview) (taskapp.DeliveryReviewReceipt, error) {
	store.write = scope
	store.writes++
	return taskapp.DeliveryReviewReceipt{DeliveryReview: review, Reviewer: "argus"}, nil
}

type patchReader struct {
	scope    taskapp.DeliveryReviewScope
	id       string
	progress *taskapp.ArtifactReviewProgress
}

func (reader *patchReader) ReadPatchReview(_ context.Context, scope taskapp.DeliveryReviewScope, id string) (taskapp.ArtifactPatchReview, error) {
	reader.scope, reader.id = scope, id
	if reader.progress != nil {
		return taskapp.ArtifactPatchReview{Progress: reader.progress}, nil
	}
	return taskapp.ArtifactPatchReview{Receipt: &taskapp.PatchReview{TaskID: scope.TaskID, ArtifactID: id, Assessment: "inconclusive"}}, nil
}

func TestPatchReviewProgressIsUncachedAndSeparateFromReceipt(t *testing.T) {
	progress := taskapp.ArtifactReviewProgress{ArtifactID: "patch-1", WorkerRunID: "run-1", ArtifactSHA256: strings.Repeat("f", 64), State: "running"}
	mux := http.NewServeMux()
	registerDeliveryReview(mux, FixedActor{TenantID: "tenant", UserID: "actor"}, DeliveryReviewOptions{
		WorkspaceID: "workspace", Store: &deliveryReviewTestStore{}, Patches: &patchReader{progress: &progress},
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/tasks/task-1/artifacts/patch-1/patch-review", nil))
	var got struct {
		Code     string                         `json:"code"`
		Progress taskapp.ArtifactReviewProgress `json:"review_status"`
	}
	if w.Code != 404 || w.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Code != "target_unavailable" || got.Progress != progress {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestPatchReviewRouteIsReadOnlyAndUsesServerActor(t *testing.T) {
	reader := &patchReader{}
	options := HandlerOptions{
		Actor: FixedActor{TenantID: "tenant", UserID: "actor"}, Commands: unavailableCommands{},
		DeliveryReview: DeliveryReviewOptions{Store: &deliveryReviewTestStore{}, WorkspaceID: "workspace"},
	}
	const path = "/api/v1/tasks/task-1/artifacts/patch-1/patch-review?user_id=other"
	for _, tc := range []struct {
		enabled bool
		method  string
		status  int
	}{{false, "GET", 404}, {true, "POST", 404}, {true, "GET", 200}} {
		if tc.enabled {
			options.DeliveryReview.Patches = reader
		}
		handler, err := NewHandlerWithOptions(options)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, path, nil))
		if w.Code != tc.status || (tc.method == "GET" && w.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatalf("%s: %d %s", tc.method, w.Code, w.Body)
		}
		if tc.status != 200 && reader.id != "" {
			t.Fatal("unexpected reader call")
		}
	}
	if reader.scope != (taskapp.DeliveryReviewScope{Actor: taskapp.Actor{TenantID: "tenant", UserID: "actor"}, WorkspaceID: "workspace", TaskID: "task-1"}) || reader.id != "patch-1" {
		t.Fatal("scope drift")
	}
}
