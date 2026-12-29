package gatewayhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

type projectCatalogStub struct{}

func (projectCatalogStub) List(context.Context, FixedActor) (ProjectCatalogList, error) {
	return ProjectCatalogList{Projects: []ProjectCatalogSummary{{ProjectID: "alpha", Name: "Alpha", Versions: 2}}}, nil
}
func (projectCatalogStub) Detail(context.Context, FixedActor, string, string) (ProjectCatalogDetail, error) {
	return ProjectCatalogDetail{ProjectID: "alpha", Name: "Alpha", Registered: true, Versions: []ProjectVersion{{VersionID: "a", ShortCommit: "a", Commit: "abcdef", SourceDigest: "sha256:" + "a", RequiredChecks: []string{"unit"}, MaxChecks: 1, AuthorizationScope: "review", Deployment: "workspace", Registered: true}}, Tasks: []ProjectTaskHistory{}}, nil
}

func TestProjectCatalogIsUnavailableWithoutConfiguration(t *testing.T) {
	handler, err := NewHandlerWithOptions(HandlerOptions{Actor: FixedActor{TenantID: "tenant", UserID: "alice"}, Commands: unavailableCommands{}})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil))
	if response.Code != http.StatusServiceUnavailable || response.Body.String() == "" {
		t.Fatalf("want explicit project catalog 503, got %d %q", response.Code, response.Body.String())
	}
}

func TestProjectCatalogOnlyReturnsPublicFields(t *testing.T) {
	handler, err := NewHandlerWithOptions(HandlerOptions{Actor: FixedActor{TenantID: "tenant", UserID: "alice"}, Commands: unavailableCommands{}, ProjectCatalog: projectCatalogStub{}})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/projects/alpha/versions/a", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", response.Code)
	}
	if body := response.Body.String(); body == "" || containsAny(body, "verifier", "repo", "/home/", "snapshot_root", "source_root") {
		t.Fatalf("public project response leaked private fields: %s", body)
	}
}

func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		for i := 0; i+len(needle) <= len(value); i++ {
			if value[i:i+len(needle)] == needle {
				return true
			}
		}
	}
	return false
}
