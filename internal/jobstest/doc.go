// Package jobstest tests the jobs and ratelimit packages against real databases. It is a
// separate module so that the drivers never become dependencies of Weftwood.
//
//	cd internal/jobstest && go test -race ./...
//
// Set WEFT_TEST_POSTGRES to a connection URL to include PostgreSQL.
package jobstest
