// Package pgtext makes strings safe for PostgreSQL text and jsonb columns, which refuse NUL
// (SQLSTATE 22021 for text, 22P05 for "\u0000" in jsonb) and invalid UTF-8.
package pgtext

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"unicode/utf8"
)

// Clean drops U+0000 and replaces invalid UTF-8 with U+FFFD.
func Clean(s string) string {
	if utf8.ValidString(s) && !strings.ContainsRune(s, 0) {
		return s
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
}

// CleanValue cleans, in place, every string reachable from v (a pointer): struct fields, slice
// and map elements, map keys, interface values and the strings inside json.RawMessage.
func CleanValue(v any) { walk(reflect.ValueOf(v)) }

var rawMessage = reflect.TypeFor[json.RawMessage]()

func walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			walk(v.Elem())
		}
	case reflect.Interface:
		if !v.IsNil() && v.CanSet() {
			v.Set(cleaned(v.Elem()))
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(Clean(v.String()))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				walk(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		walkList(v)
	case reflect.Map:
		walkMap(v)
	}
}

func walkList(v reflect.Value) {
	if v.Type() == rawMessage {
		if v.CanSet() {
			v.SetBytes(cleanJSON(v.Bytes()))
		}
		return
	}
	if v.Type().Elem().Kind() == reflect.Uint8 {
		return // bytes are not text
	}
	for i := range v.Len() {
		walk(v.Index(i))
	}
}

// walkMap replaces each value with a cleaned copy (map values cannot be set in place) and moves
// entries whose key changed.
func walkMap(v reflect.Value) {
	for _, k := range v.MapKeys() {
		val := cleaned(v.MapIndex(k))
		ck := cleaned(k)
		if !ck.Equal(k) {
			v.SetMapIndex(k, reflect.Value{})
		}
		v.SetMapIndex(ck, val)
	}
}

// cleaned returns a cleaned settable copy of v.
func cleaned(v reflect.Value) reflect.Value {
	c := reflect.New(v.Type()).Elem()
	c.Set(v)
	walk(c)
	return c
}

// cleanJSON returns raw with its strings cleaned; raw is returned as is when it holds no NUL
// (raw or escaped) and is valid UTF-8, or when it does not parse.
func cleanJSON(raw []byte) []byte {
	if utf8.Valid(raw) && !bytes.Contains(raw, []byte(`\u0000`)) && bytes.IndexByte(raw, 0) < 0 {
		return raw
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var x any
	if d.Decode(&x) != nil {
		return raw
	}
	CleanValue(&x)
	out, err := json.Marshal(x)
	if err != nil {
		return raw
	}
	return out
}
