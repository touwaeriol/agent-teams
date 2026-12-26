package delivery

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A thread ends (status done) only through explicit calls (#103): the lead's finish, the user's
// page (complete, an accepted merge) and the coordinator's close_thread / the parent lead's
// close_subthread. These tables are every place in server/internal that may set a thread's status;
// a new one must be added here on purpose, after checking that no background path (scheduler,
// timers, merge loop, webhooks, task callbacks) reaches it.
var (
	// doneSites may pass the literal "done" to a thread status setter.
	doneSites = []string{
		"delivery.endThread",         // the lead's finish and the user's accepted merge (requestEnd, LeadTurnEnded)
		"orchestrator.completeAs",    // the user's complete, close_thread, close_subthread
		"orchestrator.batchComplete", // the user's complete of several threads
	}
	// passThroughSites pass a status they did not write as a literal (never "done" of their own).
	passThroughSites = []string{
		"orchestrator.setStatus", "orchestrator.setStatusLine", "orchestrator.changeStatus", "orchestrator.SetStatus", // the setters themselves
		"orchestrator.reopenThread", // running or queued
		"orchestrator.Unarchive",    // back to the status the user archived it from
		"approvals.refreshThread",   // running ↔ waiting
		"toolsvc.refreshThread",     // running ↔ waiting
	}
	// endThreadCallers are the only callers of endThread: settling an explicit end request.
	endThreadCallers = []string{"delivery.settleEnd"}
	// settleEndCallers: the lead's turn end, or the end of a request made while the lead is idle.
	settleEndCallers = []string{"delivery.LeadTurnEnded", "delivery.endIfIdleTx"}
	// requestEndCallers: the lead's finish, and Merged (which ends only a merge the user accepted).
	requestEndCallers = []string{"delivery.FinishCalled", "delivery.Merged"}
)

// threadStatusSetter reports whether a call sets a thread's status: core.SetThreadStatus, the
// orchestrator's setStatus / setStatusLine / changeStatus / SetStatus (inside the package, or through an orch field).
func threadStatusSetter(pkg string, call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch x := sel.X.(type) {
	case *ast.Ident:
		return (x.Name == "core" && sel.Sel.Name == "SetThreadStatus") ||
			(pkg == "orchestrator" && x.Name == "o" && slices.Contains([]string{"setStatus", "setStatusLine", "changeStatus", "SetStatus"}, sel.Sel.Name))
	case *ast.SelectorExpr:
		return x.Sel.Name == "orch" && sel.Sel.Name == "SetStatus"
	}
	return false
}

func calls(call *ast.CallExpr, name string) bool {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name == name
	case *ast.Ident:
		return f.Name == name
	}
	return false
}

type site struct{ fn, pos string }

// TestThreadEndsOnlyExplicitly scans the non-test code of server/internal for every place that
// sets a thread's status and checks it against the tables above.
func TestThreadEndsOnlyExplicitly(t *testing.T) {
	var done, other, endThread, settleEnd, requestEnd []site
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		pkg := f.Name.Name
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			fn := pkg + "." + fd.Name.Name
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				at := site{fn, fset.Position(call.Pos()).String()}
				switch {
				case pkg == "delivery" && calls(call, "endThread"):
					endThread = append(endThread, at)
				case pkg == "delivery" && calls(call, "settleEnd"):
					settleEnd = append(settleEnd, at)
				case pkg == "delivery" && calls(call, "requestEnd"):
					requestEnd = append(requestEnd, at)
				case calls(call, "UpdateThread") && setsStatus(call):
					t.Errorf("%s (%s) writes at_threads.status through UpdateThread: use the status setters", at.pos, fn)
				case threadStatusSetter(pkg, call):
					status := statusArg(call)
					if s, err := strconv.Unquote(status); err == nil && s == "done" {
						done = append(done, at)
					} else if err != nil {
						other = append(other, at)
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, got []site, allowed []string) {
		if len(got) == 0 {
			t.Errorf("found no %s: the scan is broken", what)
		}
		for _, s := range got {
			if !slices.Contains(allowed, s.fn) {
				t.Errorf("%s in %s (%s): only %v may; a thread ends only through explicit calls (#103)", what, s.fn, s.pos, allowed)
			}
		}
	}
	check(`a thread set to "done"`, done, doneSites)
	check("a thread status passed through", other, passThroughSites)
	check("endThread called", endThread, endThreadCallers)
	check("settleEnd called", settleEnd, settleEndCallers)
	check("requestEnd called", requestEnd, requestEndCallers)
}

// statusArg is the source of a setter's status argument: the 4th of SetThreadStatus(ctx, tx, id,
// status, …) and of setStatus(ctx, tx, t, next, …).
func statusArg(call *ast.CallExpr) string {
	if len(call.Args) < 4 {
		return ""
	}
	if lit, ok := call.Args[3].(*ast.BasicLit); ok && lit.Kind == token.STRING {
		return lit.Value
	}
	return "<expr>"
}

// setsStatus reports an UpdateThread whose map literal has a "status" key.
func setsStatus(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		cl, ok := arg.(*ast.CompositeLit)
		if !ok {
			continue
		}
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if lit, ok := kv.Key.(*ast.BasicLit); ok && lit.Value == `"status"` {
					return true
				}
			}
		}
	}
	return false
}
