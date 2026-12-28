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
		{ID: "internal/localproduct/TestProjectTaskVersionVisibilityTracksRevokeAndRecovery", SHA256: "71b8b2a226486b08dfb1ba13a6f42684b521f82efdba9954ed65cb654350dc49", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogCountsOnlyVisibleVersions", SHA256: "dbf6fc8a93c1debc8f89876939c84a206a80affccee5ae2eed70d0da5bd02caa", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogRechecksIterationAuthorizationAndSnapshot", SHA256: "141aff4bcb206f3342f6a2002f8719224b49a336974a464a3779061b03ffb132", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogSeparatesAuthenticatedUsers", SHA256: "bc0eafe040fcd7e5fe979daccdf2e078539355425f7022c71e69c3bb9cc04ab3", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/TestReviewProjectsCatalogSupportsMultipleVersionsAndDigestGate", SHA256: "e66dc25e3d05d12d54d5e61f6e8028cd33fbf8e9bf26cf40b89cae765882a3cb", Groups: []string{"", "integration"}},
		{ID: "internal/localproduct/gatewayActorForTest", SHA256: "e7f36d83d5b923556e4818502ccc832ccf237519e296044876461a842de1ea92", Groups: nil},
	},
}
