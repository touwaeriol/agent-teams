package store

import (
	"context"
	"database/sql/driver"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/touwaeriol/agent-teams/server/internal/pgtext"
)

// PostgreSQL refuses NUL and broken UTF-8 in text (22021) and "\u0000" in jsonb (22P05). The
// parameters of statements over the pgx pool (GORM and raw SQL; River's too, except values it
// passes as a driver.Valuer literal, such as pq.Array for the jsonb[] errors column) are cleaned
// on their way out in two places: strings in the database/sql connection (cleanConn; pgx
// sends a string in the text format without asking any codec) and everything else (bytes and
// values marshalled for json/jsonb, text arrays) in the codecs of the connection's type map.

// cleanConnector hands out cleanConn connections.
type cleanConnector struct{ driver.Connector }

func (c cleanConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return cleanConn{conn.(*stdlib.Conn)}, nil
}

// cleanConn is a pgx stdlib connection that cleans string parameters.
type cleanConn struct{ *stdlib.Conn }

func (cleanConn) CheckNamedValue(nv *driver.NamedValue) error {
	switch v := nv.Value.(type) {
	case string:
		nv.Value = pgtext.CleanParam(v)
	case *string:
		if v != nil {
			s := pgtext.CleanParam(*v)
			nv.Value = &s
		}
	}
	return nil
}

// cleanTypes are the text-like types whose codecs clean what they encode. skip is the leading
// bytes of the binary format that are not text (jsonb's version byte).
var cleanTypes = []struct {
	oid, arrayOID uint32
	clean         func([]byte) []byte
	skip          int
}{
	{pgtype.TextOID, pgtype.TextArrayOID, pgtext.CleanBytes, 0},
	{pgtype.VarcharOID, pgtype.VarcharArrayOID, pgtext.CleanBytes, 0},
	{pgtype.JSONOID, pgtype.JSONArrayOID, pgtext.CleanJSON, 0},
	{pgtype.JSONBOID, pgtype.JSONBArrayOID, pgtext.CleanJSON, 1},
}

// registerCleanCodecs wraps the codecs of cleanTypes (and their arrays) on one connection.
func registerCleanCodecs(_ context.Context, c *pgx.Conn) error {
	m := c.TypeMap()
	for _, ct := range cleanTypes {
		base, ok := m.TypeForOID(ct.oid)
		if !ok {
			continue
		}
		elem := &pgtype.Type{Name: base.Name, OID: ct.oid, Codec: cleanCodec{Codec: base.Codec, clean: ct.clean, skip: ct.skip}}
		m.RegisterType(elem)
		if arr, ok := m.TypeForOID(ct.arrayOID); ok {
			m.RegisterType(&pgtype.Type{Name: arr.Name, OID: ct.arrayOID, Codec: &pgtype.ArrayCodec{ElementType: elem}})
		}
	}
	return nil
}

// cleanCodec cleans what its codec encodes.
type cleanCodec struct {
	pgtype.Codec
	clean func([]byte) []byte
	skip  int
}

// PreferredFormat is binary (the same bytes as text for these types): pgx sends a string in the
// text format without asking the codec, which would bypass the cleaning.
func (cleanCodec) PreferredFormat() int16 { return pgtype.BinaryFormatCode }

func (c cleanCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	next := c.Codec.PlanEncode(m, oid, format, value)
	if next == nil {
		return nil
	}
	skip := 0
	if format == pgtype.BinaryFormatCode {
		skip = c.skip
	}
	return cleanPlan{next: next, clean: c.clean, skip: skip}
}

type cleanPlan struct {
	next  pgtype.EncodePlan
	clean func([]byte) []byte
	skip  int
}

func (p cleanPlan) Encode(value any, buf []byte) ([]byte, error) {
	start := len(buf)
	out, err := p.next.Encode(value, buf)
	if err != nil || out == nil { // nil: SQL NULL
		return out, err
	}
	from := min(start+p.skip, len(out))
	return append(out[:from], p.clean(out[from:])...), nil
}
