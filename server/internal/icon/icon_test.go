package icon

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, ok := range []string{"", "data:image/png;base64,iVBORw0KGgo=", "data:image/svg+xml;base64,PHN2Zy8+"} {
		if err := Check(ok); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
	big := "data:image/png;base64," + strings.Repeat("A", (MaxBytes+3)/3*4+8)
	for _, bad := range []string{"https://x.io/a.png", "data:text/html;base64,PGI+", "data:image/png;base64,***", big} {
		if Check(bad) == nil {
			t.Fatalf("accepted %.40q", bad)
		}
	}
}
