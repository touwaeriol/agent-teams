package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestIsPermanent: data, constraint and syntax errors (and JSON decoding errors) are permanent;
// connection, resource, cancellation and deadlock errors are not. The NUL and "\u0000" cases are
// what PostgreSQL really answers for text and jsonb.
func TestIsPermanent(t *testing.T) {
	ctx := context.Background()
	pool := openPool(t)
	var s string
	nulText := pool.Gorm(ctx).Raw(`SELECT $1::text`, "a\x00b").Scan(&s).Error
	nulJSON := pool.Gorm(ctx).Raw(`SELECT $1::jsonb::text`, `{"a":"\u0000"}`).Scan(&s).Error
	var syntax *json.SyntaxError
	errors.As(json.Unmarshal([]byte("{"), &s), &syntax)
	cases := []struct {
		err  error
		want bool
	}{
		{nulText, true},
		{nulJSON, true},
		{fmt.Errorf("record: %w", &pgconn.PgError{Code: "23505"}), true},
		{&pgconn.PgError{Code: "42P01"}, true},
		{syntax, true},
		{&pgconn.PgError{Code: "08006"}, false},
		{&pgconn.PgError{Code: "53300"}, false},
		{&pgconn.PgError{Code: "57014"}, false},
		{&pgconn.PgError{Code: "40P01"}, false},
		{context.Canceled, false},
		{errors.New("dial tcp: connection refused"), false},
		{nil, false},
	}
	for i, c := range cases {
		if got := store.IsPermanent(c.err); got != c.want {
			t.Errorf("case %d %v: IsPermanent = %v, want %v", i, c.err, got, c.want)
		}
	}
	if nulText == nil || nulJSON == nil {
		t.Fatalf("PostgreSQL took NUL: %v %v", nulText, nulJSON)
	}
}
