// Package adminmatrix holds the regression test that binds
// docs/security/admin-endpoint-role-matrix.md to the real route
// registration in internal/api/router.go and the role check in
// internal/api/middleware/auth.go (#986). It deliberately imports only the
// standard library and reads those sources, so the matrix stays verifiable
// even when unrelated packages in the tree do not compile.
package adminmatrix
