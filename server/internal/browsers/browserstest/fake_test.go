package browserstest_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
)

// TestFake: the fake keeps the promises of browsers.Service.
func TestFake(t *testing.T) {
	ctx := context.Background()
	f := &browserstest.Fake{Max: 1}
	check := func(err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	spec := browsers.Spec{Profile: browsers.Profile("p1"), Lang: "ja-JP"}
	check(f.Start(ctx, "br_1", spec), nil)
	check(f.Start(ctx, "br_1", browsers.Spec{}), nil)
	check(f.Start(ctx, "br_2", browsers.Spec{}), browsers.ErrFull)
	if c, ok := f.Running("br_1"); !ok || c.Spec != spec || !f.HasProfile("p-p1") {
		t.Fatalf("running %+v %v", c, ok)
	}
	path, err := f.Upload(ctx, "br_1", "a.txt", strings.NewReader("hi"))
	check(err, nil)
	if c, _ := f.Running("br_1"); string(c.Files[path]) != "hi" {
		t.Fatalf("files %v", c.Files)
	}
	f.PutDownload("br_1", "g", []byte("data"))
	r, err := f.Download(ctx, "br_1", "g")
	check(err, nil)
	if b, _ := io.ReadAll(r); string(b) != "data" {
		t.Fatalf("download %q", b)
	}
	check(f.DeleteDownload(ctx, "br_1", "g"), nil)
	_, err = f.Download(ctx, "br_1", "g")
	check(err, browsers.ErrNotFound)

	check(f.Stop(ctx, "br_1"), nil)
	check(f.Stop(ctx, "br_1"), nil)
	_, err = f.CDP(ctx, "br_1")
	check(err, browsers.ErrNotRunning)
	if !f.HasProfile("p-p1") {
		t.Fatal("stopping lost the profile")
	}
	check(f.DeleteProfile(ctx, "p-p1"), nil)
	if list, err := f.List(ctx); err != nil || len(list) != 0 || f.HasProfile("p-p1") {
		t.Fatalf("left over: %v %v", list, err)
	}
	f.Down = browsers.ErrUnavailable
	check(f.Healthy(ctx), browsers.ErrUnavailable)
	check(f.Start(ctx, "br_3", browsers.Spec{}), browsers.ErrUnavailable)
}
