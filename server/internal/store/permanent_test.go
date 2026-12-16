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

// TestIsPermanent: data, constraint, syntax and datatype-mismatch errors (and JSON decoding
// errors) are permanent; connection, resource, cancellation and deadlock errors are not, nor are
// an undefined table or column or a missing privilege (the schema may be changing under us). The NUL and "\u0000" cases are
// what PostgreSQL really answers for text and jsonb.
func TestIsPermanent(t *testing.T) {
	ctx := context.Background()
	pool := openPool(t)
	var s string
	// literals: parameters are cleaned on their way (TestWritesCleanText)
	nulText := pool.Gorm(ctx).Raw(`SELECT convert_from('\x610062'::bytea, 'UTF8')`).Scan(&s).Error
	nulJSON := pool.Gorm(ctx).Raw(`SELECT '{"a":"\u0000"}'::jsonb::text`).Scan(&s).Error
	var syntax *json.SyntaxError
	errors.As(json.Unmarshal([]byte("{"), &s), &syntax)
	cases := []struct {
		err  error
		want bool
	}{
		{nulText, true},
		{nulJSON, true},
		{fmt.Errorf("record: %w", &pgconn.PgError{Code: "23505"}), true},
		{&pgconn.PgError{Code: "42601"}, true},
		{&pgconn.PgError{Code: "42804"}, true},
		{&pgconn.PgError{Code: "42P01"}, false},
		{&pgconn.PgError{Code: "42703"}, false},
		{&pgconn.PgError{Code: "42501"}, false},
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

// TestWritesCleanText: text, varchar, jsonb and text[] parameters lose NUL, "\u0000" and broken
// UTF-8 on their way to PostgreSQL, through raw SQL and GORM alike, instead of failing with 22021
// or 22P05; clean values and NULL go through unchanged.
func TestWritesCleanText(t *testing.T) {
	ctx := context.Background()
	pool := openPool(t)
	if _, err := store.Exec(ctx, pool, `CREATE TABLE nul_t (t text, v varchar(20), j jsonb, a text[])`); err != nil {
		t.Fatal(err)
	}
	_, err := store.Exec(ctx, pool, `INSERT INTO nul_t VALUES ($1, $2, $3, $4)`, "a\x00b\xff", "v\x00", []byte(`{"k\u0000":"x\u0000y","n":1}`), []string{"e\x00"})
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Gorm(ctx).Exec(`INSERT INTO nul_t VALUES (?, ?, ?::jsonb, NULL)`, "g\x00", "plain", `"s\u0000"`).Error; err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		T, J string
		V    *string
		A    *string
	}
	if err := pool.Gorm(ctx).Raw(`SELECT t, v, j::text AS j, a::text AS a FROM nul_t ORDER BY t`).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].T != "ab\uFFFD" || *rows[0].V != "v" || rows[0].J != `{"k": "xy", "n": 1}` || *rows[0].A != "{e}" ||
		rows[1].T != "g" || *rows[1].V != "plain" || rows[1].J != `"s"` || rows[1].A != nil {
		t.Fatalf("rows %+v", rows)
	}
}
