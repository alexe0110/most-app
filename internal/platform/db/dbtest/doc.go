// Package dbtest provides real Postgres for integration tests. A package's
// TestMain calls Run, which starts one container for the whole test process and
// migrates a template database once; each test then calls New to get its own
// database cloned from that template. NamedQueries and QueryJSON run the operator
// query files (docs/metrics*.sql) block by block. Unit tests of other packages
// never use it.
package dbtest
