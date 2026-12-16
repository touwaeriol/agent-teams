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

// CleanBytes is Clean for encoded text; b comes back as is when it is already clean.
func CleanBytes(b []byte) []byte {
	if utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 {
		return b
	}
	return []byte(Clean(string(b)))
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
			v.SetBytes(CleanJSON(v.Bytes()))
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

// walkMap cleans a map's entries and stores back only those that changed (map values cannot be
// set in place); an entry whose key changed is moved.
func walkMap(v reflect.Value) {
	for _, k := range v.MapKeys() {
		val, changed := cleanedEntry(v.MapIndex(k))
		ck := cleaned(k)
		if !ck.Equal(k) {
			v.SetMapIndex(k, reflect.Value{})
			changed = true
		}
		if changed {
			v.SetMapIndex(ck, val)
		}
	}
}

// cleanedEntry cleans a map value: maps, slices and pointers share their storage with it and are
// cleaned in place; a string, json.RawMessage, struct or array is a copy and reports a change.
func cleanedEntry(v reflect.Value) (reflect.Value, bool) {
	e := v
	if e.Kind() == reflect.Interface && !e.IsNil() {
		e = e.Elem()
	}
	switch {
	case e.Type() == rawMessage:
		c := cleaned(v)
		return c, !bytes.Equal(e.Bytes(), raw(c))
	case e.Kind() == reflect.Map, e.Kind() == reflect.Slice, e.Kind() == reflect.Pointer:
		walk(e)
		return v, false
	case e.Kind() == reflect.String:
		if Clean(e.String()) == e.String() {
			return v, false
		}
		return cleaned(v), true
	case e.Kind() == reflect.Struct, e.Kind() == reflect.Array:
		return cleaned(v), true
	}
	return v, false
}

// raw is the bytes of a json.RawMessage value, held directly or in an interface.
func raw(v reflect.Value) []byte {
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v.Bytes()
}

// cleaned returns a cleaned settable copy of v.
func cleaned(v reflect.Value) reflect.Value {
	c := reflect.New(v.Type()).Elem()
	c.Set(v)
	walk(c)
	return c
}

// CleanJSON returns the JSON document raw cleaned for jsonb: broken UTF-8 replaced, raw NUL
// dropped and "\u0000" escapes removed (jsonb refuses them, 22P05). It works on the text, so the
// document keeps its layout and numbers; raw comes back as is when there is nothing to clean.
func CleanJSON(raw []byte) []byte {
	raw = CleanBytes(raw)
	if !bytes.Contains(raw, nulEscape) {
		return raw
	}
	return dropNULEscapes(raw)
}

// CleanParam is Clean for a string parameter, which may be bound for a json or jsonb column
// (a serialized value): a string that is a JSON document also loses its "\u0000" escapes.
func CleanParam(s string) string {
	s = Clean(s)
	if !strings.Contains(s, string(nulEscape)) || !json.Valid([]byte(s)) {
		return s
	}
	return string(dropNULEscapes([]byte(s)))
}

var nulEscape = []byte(`\u0000`)

// dropNULEscapes removes each \u0000 escape, leaving an escaped backslash followed by "u0000" alone.
func dropNULEscapes(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] != '\\' || i+1 == len(b):
			out = append(out, b[i])
		case bytes.HasPrefix(b[i:], nulEscape):
			i += len(nulEscape) - 1
		default:
			out = append(out, b[i], b[i+1])
			i++
		}
	}
	return out
}
