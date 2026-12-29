package localproduct

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	gatewayhttp "github.com/abietic/switchback/internal/gateway/http"
	"github.com/jackc/pgx/v5/pgxpool"
)

// reviewProjectsCatalog is a read-only adapter for the operator-owned
// scripts/review-projects output. The directory is used only on the Backend;
// none of its paths, verifier metadata, or snapshot contents cross this API.
type reviewProjectsCatalog struct{ root, currentProject, currentWorkspace, currentRevision, currentDigest, sourceRoot string }

func (c Config) sourceForTarget(project, revision, digest, user string) (string, error) {
	if c.ReviewProjectsCatalog != "" {
		catalog, err := newReviewProjectsCatalog(c.ReviewProjectsCatalog, c.ProjectID, c.WorkspaceID, c.WorkspaceRevisionID, c.repositoryDigest, c.WorkspaceSourceRoot)
		if err != nil || catalog == nil {
			return "", gatewayhttp.ErrTargetUnavailable
		}
		return catalog.ResolveSnapshot(context.Background(), gatewayhttp.FixedActor{TenantID: c.Profile.TenantID, UserID: user}, project, revision, digest)
	}
	if project != c.ProjectID || revision != c.WorkspaceRevisionID || (c.repositoryDigest != "" && !sameDigest(digest, c.repositoryDigest)) {
		return "", gatewayhttp.ErrTargetUnavailable
	}
	return c.WorkspaceSourceRoot, nil
}

type projectCatalogWithTasks struct {
	base *reviewProjectsCatalog
	pool *pgxpool.Pool
}

func (c *reviewProjectsCatalog) VerifyIteration(ctx context.Context, actor gatewayhttp.FixedActor, project, workspace, revision, digest string) error {
	if workspace != c.currentWorkspace || strings.TrimPrefix(revision, "git-") == "" {
		return gatewayhttp.ErrTargetUnavailable
	}
	_, err := c.ResolveSnapshot(ctx, actor, project, revision, digest)
	return err
}

// ResolveSnapshot returns a trusted local snapshot root. Paths are derived
// from the operator-owned catalog and never accepted from HTTP input.
func (c *reviewProjectsCatalog) ResolveSnapshot(_ context.Context, actor gatewayhttp.FixedActor, project, revision, digest string) (string, error) {
	commit := strings.TrimPrefix(revision, "git-")
	profiles, err := c.profiles(project)
	if err != nil || !profileAllows(profiles, actor.UserID) {
		return "", gatewayhttp.ErrTargetUnavailable
	}
	for _, profile := range profiles {
		if profile.Commit != commit || !profileAllowsUser(profile, actor.UserID) || !sameDigest(profile.Digest, digest) {
			continue
		}
		if c.profileDeployment(profile) != c.currentWorkspace {
			continue
		}
		if profile.snapshotValid {
			return filepath.Join(profile.snapshotRoot, "source"), nil
		}
	}
	return "", gatewayhttp.ErrTargetUnavailable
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
	var taskIDValue, title, snapshotProject, taskDigest, workspaceID, revision, status, updated string
	err := c.pool.QueryRow(ctx, `SELECT task_id,task_spec_snapshot #>> '{title}',task_spec_snapshot #>> '{project_id}',COALESCE(task_spec_snapshot #>> '{source_digest}',''),workspace_id,workspace_revision_id,status,updated_at::text FROM tasks WHERE task_id=$1 AND tenant_id=$2 AND initiator_user_id=$3 AND task_spec_snapshot #>> '{project_id}'=$4`, taskID, actor.TenantID, actor.UserID, project).Scan(&taskIDValue, &title, &snapshotProject, &taskDigest, &workspaceID, &revision, &status, &updated)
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
	if !projectTaskVersionVisible(visible, commit, workspaceID) || !projectTaskDigestVisible(visible, commit, taskDigest) {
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

func projectTaskDigestVisible(detail gatewayhttp.ProjectCatalogDetail, commit, digest string) bool {
	if digest == "" { // legacy tasks have no digest field and retain old history.
		return true
	}
	for _, version := range detail.Versions {
		if version.Commit == commit && sameDigest(version.SourceDigest, digest) {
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
	snapshotRoot       string
	snapshotConfigured bool
	snapshotValid      bool
}

func newReviewProjectsCatalog(root, project, workspace, revision, digest, sourceRoot string) (*reviewProjectsCatalog, error) {
	if root == "" {
		return nil, nil
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("review-projects catalog must be a real directory")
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
		deployment := c.profileDeployment(p)
		current := p.Project == c.currentProject && "git-"+p.Commit == c.currentRevision && strings.TrimPrefix(p.Digest, "sha256:") == strings.TrimPrefix(actualDigest, "sha256:") && deployment == c.currentWorkspace
		// A catalog-enabled deployment is executable only from the explicitly
		// configured version snapshot. The old global source is intentionally not
		// an authorization fallback once this directory is enabled.
		ready := deployment == c.currentWorkspace && p.snapshotValid
		result.Versions = append(result.Versions, gatewayhttp.ProjectVersion{VersionID: p.Commit, ShortCommit: shortCommit(p.Commit), Commit: p.Commit, SourceDigest: publicDigest(p.Digest), RequiredChecks: p.Required, MaxChecks: p.MaxChecks, AuthorizationScope: authorization, Deployment: deployment, Registered: true, Current: current, IterationReady: ready, SnapshotConfigured: p.snapshotConfigured, AvailabilityReason: availabilityReason(ready, current, p.snapshotConfigured)})
	}
	if len(result.Versions) == 0 || !found {
		return gatewayhttp.ProjectCatalogDetail{}, gatewayhttp.ErrProjectCatalogNotFound
	}
	result.Registered = true
	return result, nil
}

// profileDeployment preserves the catalog's historical empty-deployment
// meaning while keeping every executable path on the same effective mapping.
func (c *reviewProjectsCatalog) profileDeployment(profile reviewProfile) string {
	if profile.Deployment == "" {
		return c.currentWorkspace
	}
	return profile.Deployment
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
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,79}$`).MatchString(project) {
		return nil, gatewayhttp.ErrProjectCatalogNotFound
	}
	dir := filepath.Join(c.root, project)
	root, err := filepath.Abs(c.root)
	if err != nil {
		return nil, gatewayhttp.ErrProjectCatalogNotFound
	}
	resolved, err := filepath.Abs(dir)
	if err != nil || (resolved != root && !strings.HasPrefix(resolved, root+string(filepath.Separator))) {
		return nil, gatewayhttp.ErrProjectCatalogNotFound
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, gatewayhttp.ErrProjectCatalogNotFound
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := make([]reviewProfile, 0)
	read := func(path string) error {
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		var profile reviewProfile
		if json.Unmarshal(data, &profile) != nil || profile.Project != project || len(profile.Commit) < 8 || len(profile.Digest) < 8 {
			return nil
		}
		profile.snapshotRoot = filepath.Join(filepath.Dir(path), "base")
		profile.snapshotConfigured = snapshotExists(profile.snapshotRoot)
		profile.snapshotValid = validSnapshot(profile.snapshotRoot, profile.Commit, profile.Digest)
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

func availabilityReason(ready, current, snapshotConfigured bool) string {
	if ready {
		return ""
	}
	if !snapshotConfigured && !current {
		return "未启用：运维未配置可执行的本地只读快照"
	}
	return "已配置但失效：manifest、源码摘要、文件类型或部署映射不一致"
}

func sameDigest(left, right string) bool {
	return strings.TrimPrefix(left, "sha256:") == strings.TrimPrefix(right, "sha256:")
}

func validSnapshot(root, commit, digest string) bool {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	manifestPath, source := filepath.Join(root, "manifest.json"), filepath.Join(root, "source")
	manifestInfo, err := os.Lstat(manifestPath)
	if err != nil || !manifestInfo.Mode().IsRegular() || manifestInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	sourceInfo, err := os.Lstat(source)
	if err != nil || !sourceInfo.IsDir() || sourceInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return false
	}
	var manifest repositorySnapshot
	if json.Unmarshal(data, &manifest) != nil || manifest.Schema != "switchback.repository-snapshot.v1" || manifest.Commit != commit || !sameDigest(manifest.SourceSHA256, digest) {
		return false
	}
	actual, err := workspaceSourceDigest(source)
	return err == nil && sameDigest(actual, digest)
}

func snapshotExists(root string) bool {
	info, err := os.Lstat(root)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
