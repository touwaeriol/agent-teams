package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// webGolden compares v with web/src/__tests__/server/<name>, what the web tests and the mock show
// as the server's own words. UPDATE_GOLDEN=1 writes it.
func webGolden(t *testing.T, name string, v any) {
	t.Helper()
	file := filepath.Join("..", "..", "..", "web", "src", "__tests__", "server", name)
	var got bytes.Buffer
	enc := json.NewEncoder(&got)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want, err := os.ReadFile(file); err != nil || !bytes.Equal(want, got.Bytes()) {
		t.Errorf("%s is out of date (%v): UPDATE_GOLDEN=1 go test ./internal/core -run '%s'", name, err, t.Name())
	}
}
