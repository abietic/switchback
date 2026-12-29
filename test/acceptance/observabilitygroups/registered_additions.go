package main

type registeredAddition struct {
	ID     string
	SHA256 string
	Groups []string
}

// Entries require an exact reviewed base commit and normalized AST digests.
// With no registration, commit mode requires the original function set.
var additionsByBaseline = map[string][]registeredAddition{
	"a80fb27fec2746b5e2c01dd23a009c4cdf7481d8": {
		{ID: "internal/localproduct/TestBuildRuntimePatchRejectsMissingRegisteredSourceRoot", SHA256: "1420eb03ec4cdf27170bd59147cc0f3c03cd328856958d98fa05d95702b0e483", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestBuildRuntimePatchUsesSelectedRuntimeSourceRoot", SHA256: "2d0d174e8d514517ecf54eddd1360d6993b51ecd60ee770a4eceb9957a4b4c79", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestBackendDeadlineSettlementLiveValidatesLegacySnapshotAtRecovery", SHA256: "609620fbf82053a342d933fe7e4ea1fdbe5e8c88537ce5e80b88ba1993e351f9", Groups: nil},
		{ID: "internal/localproduct/TestQueuedCatalogTargetRechecksDeploymentBeforeAllocation", SHA256: "fc7a295fded0f0b4e11cc1fe617ee66e228d7e49f3340a0e8efaea5d0b9c3c33", Groups: nil},
		{ID: "internal/localproduct/TestProjectTaskVersionVisibilityTracksRevokeAndRecovery", SHA256: "71b8b2a226486b08dfb1ba13a6f42684b521f82efdba9954ed65cb654350dc49", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogBindsTwoProjectsAndVersionsToIndependentSnapshots", SHA256: "cd5b08b55eac6e197bff93d4724e0d42b4a8d1c4febdd670c5a514bfd7c66ac0", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogRejectsSnapshotMappedToAnotherWorkspace", SHA256: "2f67d828a590402c5aadcc9553e93b877c3d5c9150002be302a314729bb070e3", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogCountsOnlyVisibleVersions", SHA256: "dbf6fc8a93c1debc8f89876939c84a206a80affccee5ae2eed70d0da5bd02caa", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogRechecksIterationAuthorizationAndSnapshot", SHA256: "2a1ef12e534fc7c9da1bed12d58ca3414d7ab80c72d807bf93c4ba5d5433bdbd", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogSeparatesAuthenticatedUsers", SHA256: "bc0eafe040fcd7e5fe979daccdf2e078539355425f7022c71e69c3bb9cc04ab3", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogSupportsMultipleVersionsAndDigestGate", SHA256: "05e1fed838e0aa46553fbab38085d5b77171371f95819e2f031cb3e3d01f8199", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/gatewayActorForTest", SHA256: "e7f36d83d5b923556e4818502ccc832ccf237519e296044876461a842de1ea92", Groups: nil},
		{ID: "internal/localproduct/writeCatalogSnapshot", SHA256: "7f48423fb108cc011cb1700c8b6e61d523e732b53f705599ee7d556935b10a46", Groups: nil},
		{ID: "internal/localproduct/TestSubscriptionGatewayRejectsOldFormAfterDeploymentMappingChanges", SHA256: "80b3257b9dce050b33f6df00b923d8d545abefa2a4b4866b4c7a1760879f2449", Groups: nil},
	},
}
