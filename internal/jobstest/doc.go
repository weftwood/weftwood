// Package jobstest tests the jobs, ratelimit, migrate, query and rollout packages
// against real databases, and two servers of a rolling deploy in Chrome. It is a
// separate module so that the drivers never become dependencies of Weftwood.
//
//	cd internal/jobstest && go test -race ./...
//
// Set WEFT_TEST_POSTGRES to a connection URL to include PostgreSQL.
package jobstest
