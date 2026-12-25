package main

type registeredAddition struct {
	ID     string
	SHA256 string
	Groups []string
}

// Entries require an exact reviewed base commit and normalized AST digests.
// With no registration, commit mode requires the original function set.
var additionsByBaseline = map[string][]registeredAddition{}
