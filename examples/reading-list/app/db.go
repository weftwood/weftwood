package app

import (
	"context"
	"database/sql"
	"net/http"
)

type dbKey struct{}

// WithDB gives every request that next handles the database.
func WithDB(db *sql.DB, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), dbKey{}, db)))
	})
}

func dbOf(r *http.Request) *sql.DB {
	return r.Context().Value(dbKey{}).(*sql.DB)
}
