package localproduct

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	"github.com/jackc/pgx/v5/pgxpool"
)

// reviewProjectsCatalog is a read-only adapter for the operator-owned
// scripts/review-projects output. The directory is used only on the Backend;
// none of its paths, verifier metadata, or snapshot contents cross this API.
type reviewProjectsCatalog struct{ root, currentProject, currentWorkspace, currentRevision, currentDigest, sourceRoot string }

type projectCatalogWithTasks struct {
	base *reviewProjectsCatalog
	pool *pgxpool.Pool
}

func (c *reviewProjectsCatalog) VerifyIteration(ctx context.Context, actor gatewayhttp.FixedActor, project, workspace, revision, digest string) error {
	if workspace != c.currentWorkspace || strings.TrimPrefix(revision, "git-") == "" {
		return gatewayhttp.ErrTargetUnavailable
	}
	detail, err := c.Detail(ctx, actor, project, strings.TrimPrefix(revision, "git-"))
	if err != nil || len(detail.Versions) == 0 {
		return gatewayhttp.ErrTargetUnavailable
	}
	for _, version := range detail.Versions {
		if version.Commit == strings.TrimPrefix(revision, "git-") && version.SourceDigest == digest && version.Current && version.IterationReady {
			return nil
		}
	}
	return gatewayhttp.ErrTargetUnavailable
}

func (c *projectCatalogWithTasks) List(ctx context.Context, actor gatewayhttp.FixedActor) (gatewayhttp.ProjectCatalogList, error) {
	return c.base.List(ctx, actor)
}
func (c *projectCatalogWithTasks) Detail(ctx context.Context, actor gatewayhttp.FixedActor, project, version string) (gatewayhttp.ProjectCatalogDetail, error) {
	result, err := c.base.Detail(ctx, actor, project, version)
	if err != nil {
		return result, err
	}
	result.Tasks = make([]gatewayhttp.ProjectTaskHistory, 0)
	if c.pool == nil || len(result.Versions) == 0 {
		return result, nil
	}
	selectedCommit := result.Versions[0].Commit
	for _, candidate := range result.Versions {
		if candidate.Current {
			selectedCommit = candidate.Commit
			break
		}
	}
	for _, candidate := range result.Versions {
		if version == candidate.VersionID || version == candidate.ShortCommit {
			selectedCommit = candidate.Commit
			break
		}
	}
	rows, err := c.pool.Query(ctx, `SELECT task_id,task_spec_snapshot #>> '{title}',workspace_id,workspace_revision_id,status,updated_at FROM tasks WHERE tenant_id=$1 AND initiator_user_id=$2 AND task_spec_snapshot #>> '{project_id}'=$3 AND workspace_id=$4 AND workspace_revision_id='git-'||$5 ORDER BY updated_at DESC LIMIT 12`, actor.TenantID, actor.UserID, project, c.base.currentWorkspace, selectedCommit)
	if err != nil {
		return gatewayhttp.ProjectCatalogDetail{}, gatewayhttp.ErrProjectCatalogHistoryUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var task gatewayhttp.ProjectTaskHistory
		var revision string
		var updated time.Time
		if rows.Scan(&task.TaskID, &task.Title, &task.WorkspaceID, &revision, &task.Status, &updated) != nil {
			continue
		}
		task.UpdatedAt = updated.UTC().Format(time.RFC3339Nano)
		task.VersionID = strings.TrimPrefix(revision, "git-")
		task.DetailHref = "/projects/" + project + "/tasks/" + task.TaskID + "?version=" + task.VersionID
		result.Tasks = append(result.Tasks, task)
	}
	if err := rows.Err(); err != nil {
		return gatewayhttp.ProjectCatalogDetail{}, gatewayhttp.ErrProjectCatalogHistoryUnavailable
	}
	return result, nil
}
func (c *projectCatalogWithTasks) TaskDetail(ctx context.Context, actor gatewayhttp.FixedActor, project, taskID string) (gatewayhttp.ProjectTaskDetail, error) {
	var taskIDValue, title, snapshotProject, workspaceID, revision, status, updated string
	err := c.pool.QueryRow(ctx, `SELECT task_id,task_spec_snapshot #>> '{title}',task_spec_snapshot #>> '{project_id}',workspace_id,workspace_revision_id,status,updated_at::text FROM tasks WHERE task_id=$1 AND tenant_id=$2 AND initiator_user_id=$3 AND task_spec_snapshot #>> '{project_id}'=$4`, taskID, actor.TenantID, actor.UserID, project).Scan(&taskIDValue, &title, &snapshotProject, &workspaceID, &revision, &status, &updated)
	if err != nil {
		return gatewayhttp.ProjectTaskDetail{}, gatewayhttp.ErrProjectCatalogNotFound
	}
	commit := strings.TrimPrefix(revision, "git-")
	if snapshotProject != project || commit == "" {
		return gatewayhttp.ProjectTaskDetail{}, gatewayhttp.ErrProjectCatalogNotFound
	}
	visible, err := c.base.Detail(ctx, actor, snapshotProject, commit)
	if err != nil {
		return gatewayhttp.ProjectTaskDetail{}, err
	}
	if !projectTaskVersionVisible(visible, commit, workspaceID) {
		return gatewayhttp.ProjectTaskDetail{}, gatewayhttp.ErrProjectCatalogNotFound
	}
	task := gatewayhttp.ProjectTaskDetail{
		TaskID: taskIDValue, Title: title, ProjectID: snapshotProject, WorkspaceID: workspaceID,
		VersionID: commit, Status: status, UpdatedAt: updated, Artifacts: make([]gatewayhttp.ProjectTaskArtifact, 0),
	}
	task.Artifacts = make([]gatewayhttp.ProjectTaskArtifact, 0)
	rows, err := c.pool.Query(ctx, `SELECT artifact_id,artifact_type,object_checksum,worker_run_id,COALESCE(artifact_ref->>'report_key','') FROM artifact_refs WHERE task_id=$1 AND tenant_id=$2 AND user_id=$3 AND workspace_id=$4 ORDER BY visible_at,artifact_id`, taskID, actor.TenantID, actor.UserID, task.WorkspaceID)
	if err != nil {
		return gatewayhttp.ProjectTaskDetail{}, gatewayhttp.ErrProjectCatalogHistoryUnavailable
	}
	defer rows.Close()
	for rows.Next() {
		var artifact gatewayhttp.ProjectTaskArtifact
		if rows.Scan(&artifact.ArtifactID, &artifact.Type, &artifact.Checksum, &artifact.WorkerRunID, &artifact.ReportKey) != nil {
			return gatewayhttp.ProjectTaskDetail{}, gatewayhttp.ErrProjectCatalogHistoryUnavailable
		}
		artifact.Href = "/artifacts/" + artifact.ArtifactID
		task.Artifacts = append(task.Artifacts, artifact)
	}
	if err := rows.Err(); err != nil {
		return gatewayhttp.ProjectTaskDetail{}, gatewayhttp.ErrProjectCatalogHistoryUnavailable
	}
	return task, nil
}

func projectTaskVersionVisible(detail gatewayhttp.ProjectCatalogDetail, commit, workspace string) bool {
	for _, version := range detail.Versions {
		if version.Commit == commit && version.Deployment == workspace {
			return true
		}
	}
	return false
}

type reviewProfile struct {
	Project            string   `json:"project"`
	DisplayName        string   `json:"display_name"`
	Commit             string   `json:"commit"`
	Digest             string   `json:"digest"`
	Required           []string `json:"required"`
	MaxChecks          int      `json:"max_checks"`
	AuthorizationScope string   `json:"authorization_scope"`
	Deployment         string   `json:"deployment"`
	AllowedUsers       []string `json:"allowed_users"`
}

func newReviewProjectsCatalog(root, project, workspace, revision, digest, sourceRoot string) (*reviewProjectsCatalog, error) {
	if root == "" {
		return nil, nil
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return &reviewProjectsCatalog{root: root, currentProject: project, currentWorkspace: workspace, currentRevision: revision, currentDigest: digest, sourceRoot: sourceRoot}, nil
	}
	return &reviewProjectsCatalog{root: root, currentProject: project, currentWorkspace: workspace, currentRevision: revision, currentDigest: digest, sourceRoot: sourceRoot}, nil
}

func (c *reviewProjectsCatalog) List(_ context.Context, actor gatewayhttp.FixedActor) (gatewayhttp.ProjectCatalogList, error) {
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return gatewayhttp.ProjectCatalogList{}, err
	}
	result := gatewayhttp.ProjectCatalogList{Projects: make([]gatewayhttp.ProjectCatalogSummary, 0)}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		profiles, err := c.profiles(entry.Name())
		if err != nil || !profileAllows(profiles, actor.UserID) {
			continue
		}
		name := entry.Name()
		for _, profile := range profiles {
			if profileAllowsUser(profile, actor.UserID) && profile.DisplayName != "" {
				name = profile.DisplayName
				break
			}
		}
		visibleVersions := 0
		for _, profile := range profiles {
			if profileAllowsUser(profile, actor.UserID) {
				visibleVersions++
			}
		}
		if visibleVersions == 0 {
			continue
		}
		result.Projects = append(result.Projects, gatewayhttp.ProjectCatalogSummary{ProjectID: entry.Name(), Name: name, Versions: visibleVersions})
	}
	return result, nil
}

func (c *reviewProjectsCatalog) Detail(_ context.Context, actor gatewayhttp.FixedActor, project, version string) (gatewayhttp.ProjectCatalogDetail, error) {
	profiles, err := c.profiles(project)
	if err != nil {
		return gatewayhttp.ProjectCatalogDetail{}, gatewayhttp.ErrProjectCatalogNotFound
	}
	if !profileAllows(profiles, actor.UserID) {
		return gatewayhttp.ProjectCatalogDetail{}, gatewayhttp.ErrProjectCatalogUnauthorized
	}
	actualDigest := c.currentDigest
	if c.sourceRoot != "" {
		if digest, digestErr := workspaceSourceDigest(c.sourceRoot); digestErr != nil {
			actualDigest = ""
		} else {
			actualDigest = digest
		}
	}
	name := project
	for _, profile := range profiles {
		if profileAllowsUser(profile, actor.UserID) && profile.DisplayName != "" {
			name = profile.DisplayName
			break
		}
	}
	result := gatewayhttp.ProjectCatalogDetail{ProjectID: project, Name: name, Registered: false, Versions: make([]gatewayhttp.ProjectVersion, 0)}
	found := version == "" || version == "current"
	for _, p := range profiles {
		if !profileAllowsUser(p, actor.UserID) {
			continue
		}
		if version == p.Commit || version == shortCommit(p.Commit) {
			found = true
		}
		authorization := p.AuthorizationScope
		if authorization == "" {
			authorization = "review-projects registered"
		}
		deployment := p.Deployment
		if deployment == "" {
			deployment = c.currentWorkspace
		}
		current := p.Project == c.currentProject && "git-"+p.Commit == c.currentRevision && strings.TrimPrefix(p.Digest, "sha256:") == strings.TrimPrefix(actualDigest, "sha256:") && deployment == c.currentWorkspace
		result.Versions = append(result.Versions, gatewayhttp.ProjectVersion{VersionID: p.Commit, ShortCommit: shortCommit(p.Commit), Commit: p.Commit, SourceDigest: publicDigest(p.Digest), RequiredChecks: p.Required, MaxChecks: p.MaxChecks, AuthorizationScope: authorization, Deployment: deployment, Registered: true, Current: current, IterationReady: current, AvailabilityReason: reason(current)})
	}
	if len(result.Versions) == 0 || !found {
		return gatewayhttp.ProjectCatalogDetail{}, gatewayhttp.ErrProjectCatalogNotFound
	}
	result.Registered = true
	return result, nil
}

func profileAllows(profiles []reviewProfile, user string) bool {
	for _, profile := range profiles {
		if profileAllowsUser(profile, user) {
			return true
		}
	}
	return false
}
func profileAllowsUser(profile reviewProfile, user string) bool {
	if len(profile.AllowedUsers) == 0 {
		return true
	}
	for _, allowed := range profile.AllowedUsers {
		if allowed == user {
			return true
		}
	}
	return false
}

func (c *reviewProjectsCatalog) profiles(project string) ([]reviewProfile, error) {
	dir := filepath.Join(c.root, project)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := make([]reviewProfile, 0)
	read := func(path string) error {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		var profile reviewProfile
		if json.Unmarshal(data, &profile) != nil || profile.Project != project || len(profile.Commit) < 8 || len(profile.Digest) < 8 {
			return nil
		}
		result = append(result, profile)
		return nil
	}
	for _, entry := range entries {
		if entry.Name() == "profile.json" && !entry.IsDir() {
			if err := read(filepath.Join(dir, entry.Name())); err != nil {
				return nil, err
			}
			continue
		}
		if !entry.IsDir() || entry.Name() == "base" {
			continue
		}
		candidate := filepath.Join(dir, entry.Name(), "profile.json")
		if _, statErr := os.Stat(candidate); statErr == nil {
			if err := read(candidate); err != nil {
				return nil, err
			}
		}
		versionEntries, readErr := os.ReadDir(filepath.Join(dir, entry.Name()))
		if readErr != nil {
			return nil, readErr
		}
		for _, versionEntry := range versionEntries {
			if !versionEntry.IsDir() {
				continue
			}
			nested := filepath.Join(dir, entry.Name(), versionEntry.Name(), "profile.json")
			if _, statErr := os.Stat(nested); statErr == nil {
				if err := read(nested); err != nil {
					return nil, err
				}
			}
		}
	}
	return result, nil
}

func shortCommit(commit string) string {
	if len(commit) <= 12 {
		return commit
	}
	return commit[:12]
}
func publicDigest(digest string) string {
	if strings.HasPrefix(digest, "sha256:") {
		return digest
	}
	return "sha256:" + digest
}
func reason(current bool) string {
	if current {
		return ""
	}
	return "服务端当前部署映射或提交摘要不一致，请切换到当前可用版本"
}
