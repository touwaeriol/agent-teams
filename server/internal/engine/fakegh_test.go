package engine_test

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// defaultRepo is the repository the single-repository helpers (ref, setRef) talk about.
const defaultRepo = "o/r"

// fakePR is a pull request of the fake GitHub.
type fakePR struct {
	number     int
	head, base string
	merged     bool
	mergedHead string // what the merge took in ("": the branch's head now)
}

// fakeGitHub keeps refs, merges, check runs and pull requests of several repositories in memory.
// Keys are "owner/name:branch".
type fakeGitHub struct {
	mu        sync.Mutex
	refs      map[string]string
	conflicts map[string]bool // "repo:head" whose merge conflicts
	checks    map[string][]map[string]any
	// anyChecks answers a commit missing from checks (nil: one passing check)
	anyChecks []map[string]any
	merges    []string // "repo:head→base"
	pulls     map[string]*fakePR
	prs       int
	n         int
	files     map[string]string              // "repo:path" → content, served by contents and git/trees at any ref
	parents   map[string][]string            // commit → parents (merges and created commits record theirs; tests declare others)
	trees     map[string]string              // created commit → its tree (others: "tree-<sha>")
	commits   []string                       // commits created with POST git/commits, in order
	changed   map[string][]map[string]string // "repo:head" → the files compare base...head lists (with blob sha)
	diffFiles map[string][]map[string]any    // "repo:head" → full compare file entries (status, additions, deletions)
	blobs     map[string]string              // "repo:ref:path" → blob sha the contents API gives at that ref

	onlyFF      bool                                              // every branch refuses an update that is no fast-forward, like GitHub
	conflicting bool                                              // pull requests conflict with their base
	checkReads  int                                               // requests for check runs
	intercept   func(w http.ResponseWriter, r *http.Request) bool // sees every request first; true = it answered
	latency     time.Duration                                     // added to every request (a slow GitHub)
	mergeFail   map[string]int                                    // "repo#n" → HTTP status PUT .../merge answers instead of merging
	mergeDelay  time.Duration                                     // added to PUT .../merge (a merge in flight)
	mergesSent  int                                               // PUT .../merge requests seen on arrival (before mergeDelay)
	mergeCalls  int                                               // PUT .../merge requests seen
	requests    int                                               // requests seen (counted on arrival)
	compareFail bool                                              // compare answers 500
	// raceOnUpdate: "repo:ref" → sha another merge moves the ref to just before the next update,
	// which then answers 422 (not a fast forward); used once.
	raceOnUpdate map[string]string
	// upToDate: merging a head the base holds already answers 204 (nothing to merge), as GitHub does.
	upToDate bool
	// conflictOnRace: "repo:head" that conflicts from the moment raceOnUpdate fires (the other
	// merge touched the same lines).
	conflictOnRace string
}

func newFakeGitHub(t *testing.T) (*fakeGitHub, *httptest.Server) {
	f := &fakeGitHub{refs: map[string]string{"o/r:main": "sha-main", "o/web:main": "sha-web-main", "o/web:dev": "sha-web-dev"},
		conflicts: map[string]bool{}, mergeFail: map[string]int{}, checks: map[string][]map[string]any{}, pulls: map[string]*fakePR{}, files: map[string]string{},
		parents: map[string][]string{}, trees: map[string]string{}, changed: map[string][]map[string]string{}, blobs: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user", f.user)
	mux.HandleFunc("GET /repos/{o}/{r}", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, map[string]any{"full_name": repoOf(r), "default_branch": "main"})
	})
	mux.HandleFunc("GET /repos/{o}/{r}/git/ref/heads/{ref...}", f.getRef)
	mux.HandleFunc("POST /repos/{o}/{r}/git/refs", f.createRef)
	mux.HandleFunc("PATCH /repos/{o}/{r}/git/refs/heads/{ref...}", f.updateRef)
	mux.HandleFunc("DELETE /repos/{o}/{r}/git/refs/heads/{ref...}", f.deleteRef)
	mux.HandleFunc("POST /repos/{o}/{r}/merges", f.merge)
	mux.HandleFunc("GET /repos/{o}/{r}/compare/{spec}", f.compare)
	mux.HandleFunc("GET /repos/{o}/{r}/commits/{sha}/check-runs", f.checkRuns)
	mux.HandleFunc("POST /repos/{o}/{r}/pulls", f.createPR)
	mux.HandleFunc("GET /repos/{o}/{r}/pulls/{n}", f.getPR)
	mux.HandleFunc("GET /repos/{o}/{r}/pulls", f.listPRs)
	mux.HandleFunc("PUT /repos/{o}/{r}/pulls/{n}/merge", f.mergePR)
	mux.HandleFunc("GET /repos/{o}/{r}/contents/{path...}", f.contents)
	mux.HandleFunc("GET /repos/{o}/{r}/git/trees/{ref...}", f.tree)
	mux.HandleFunc("GET /repos/{o}/{r}/git/commits/{sha}", f.getCommit)
	mux.HandleFunc("POST /repos/{o}/{r}/git/commits", f.createCommit)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		d, intercept := f.latency, f.intercept
		f.requests++
		f.mu.Unlock()
		time.Sleep(d)
		if intercept != nil && intercept(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func repoOf(r *http.Request) string { return r.PathValue("o") + "/" + r.PathValue("r") }

func key(repo, branch string) string { return repo + ":" + branch }

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeGitHub) user(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer ghp_good" {
		write(w, 401, map[string]string{"message": "Bad credentials"})
		return
	}
	write(w, 200, map[string]string{"login": "octo"})
}

// ref reads a branch of the default repository.
func (f *fakeGitHub) ref(name string) (string, bool) { return f.refIn(defaultRepo, name) }

func (f *fakeGitHub) refIn(repo, name string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sha, ok := f.refs[key(repo, name)]
	return sha, ok
}

// setRef sets a branch of the default repository.
func (f *fakeGitHub) setRef(name, sha string) { f.setRefIn(defaultRepo, name, sha) }

func (f *fakeGitHub) setRefIn(repo, name, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refs[key(repo, name)] = sha
}

func (f *fakeGitHub) setConflict(repo, head string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if on {
		f.conflicts[key(repo, head)] = true
	} else {
		delete(f.conflicts, key(repo, head))
	}
}

func (f *fakeGitHub) getRef(w http.ResponseWriter, r *http.Request) {
	sha, ok := f.refIn(repoOf(r), r.PathValue("ref"))
	if !ok {
		write(w, 404, map[string]string{"message": "Not Found"})
		return
	}
	write(w, 200, map[string]any{"object": map[string]string{"sha": sha}})
}

func (f *fakeGitHub) createRef(w http.ResponseWriter, r *http.Request) {
	var body struct{ Ref, SHA string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	name := strings.TrimPrefix(body.Ref, "refs/heads/")
	if _, ok := f.refIn(repoOf(r), name); ok {
		write(w, 422, map[string]string{"message": "Reference already exists"})
		return
	}
	f.setRefIn(repoOf(r), name, body.SHA)
	write(w, 201, map[string]any{"ref": body.Ref})
}

func (f *fakeGitHub) updateRef(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SHA   string
		Force bool
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ref := r.PathValue("ref")
	f.mu.Lock()
	moved, race := f.raceOnUpdate[key(repoOf(r), ref)]
	delete(f.raceOnUpdate, key(repoOf(r), ref))
	if race && f.conflictOnRace != "" {
		f.conflicts[f.conflictOnRace] = true
	}
	f.mu.Unlock()
	if race {
		f.setRefIn(repoOf(r), ref, moved)
		write(w, 422, map[string]string{"message": "Update is not a fast forward"})
		return
	}
	if old, ok := f.refIn(repoOf(r), ref); ok && (f.onlyFF || strings.HasPrefix(ref, "panel/")) && !body.Force && !f.isAncestor(old, body.SHA) {
		write(w, 422, map[string]string{"message": "Update is not a fast forward"})
		return
	}
	f.setRefIn(repoOf(r), ref, body.SHA)
	write(w, 200, map[string]any{})
}

func (f *fakeGitHub) deleteRef(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	delete(f.refs, key(repoOf(r), r.PathValue("ref")))
	f.mu.Unlock()
	w.WriteHeader(204)
}

func (f *fakeGitHub) merge(w http.ResponseWriter, r *http.Request) {
	var body struct{ Base, Head string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	repo := repoOf(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conflicts[key(repo, body.Head)] {
		w.WriteHeader(409)
		_, _ = w.Write([]byte(`{"message":"Merge conflict"}`))
		return
	}
	if head, ok := f.refs[key(repo, body.Head)]; ok && f.upToDate && f.ancestorLocked(head, f.refs[key(repo, body.Base)]) {
		w.WriteHeader(204) // the base holds head already: nothing to merge
		return
	}
	f.n++
	sha := fmt.Sprintf("sha-merge-%d", f.n)
	f.parents[sha] = []string{f.refs[key(repo, body.Base)], f.refs[key(repo, body.Head)]}
	f.refs[key(repo, body.Base)] = sha
	f.merges = append(f.merges, repo+":"+body.Head+"→"+body.Base)
	write(w, 201, map[string]string{"sha": sha})
}

func (f *fakeGitHub) compare(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	fail := f.compareFail
	f.mu.Unlock()
	if fail {
		write(w, 500, map[string]string{"message": "compare failed"})
		return
	}
	spec := r.PathValue("spec")
	base, head, _ := strings.Cut(spec, "...")
	repo := repoOf(r)
	branch := head
	if sha, ok := f.refIn(repo, base); ok {
		base = sha
	}
	if sha, ok := f.refIn(repo, head); ok {
		head = sha
	}
	f.mu.Lock()
	rich, hasRich := f.diffFiles[repo+":"+branch]
	files, ok := f.changed[repo+":"+branch]
	f.mu.Unlock()
	if hasRich {
		write(w, 200, map[string]any{"ahead_by": 1, "files": rich, "status": "diverged"})
		return
	}
	if ok {
		write(w, 200, map[string]any{"ahead_by": 1, "files": files, "status": "diverged"})
		return
	}
	status := f.relation(base, head)
	if status == "identical" || status == "behind" || (strings.HasPrefix(base, "sha-merge-") && (head == "sha-main" || head == "sha-web-main" || head == "sha-web-dev")) {
		write(w, 200, map[string]any{"ahead_by": 0, "files": []any{}, "status": status})
		return
	}
	write(w, 200, map[string]any{"ahead_by": 1, "files": []map[string]string{{"filename": "src/" + spec + ".go"}}, "status": status})
}

func (f *fakeGitHub) checkRuns(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.checkReads++
	runs, ok := f.checks[r.PathValue("sha")]
	f.mu.Unlock()
	if !ok {
		runs = []map[string]any{{"name": "verify", "status": "completed", "conclusion": "success", "html_url": "https://ci/1"}}
		if f.anyChecks != nil {
			runs = f.anyChecks
		}
	}
	write(w, 200, map[string]any{"total_count": len(runs), "check_runs": runs})
}

// createPR numbers pull requests from 7 across repositories.
func (f *fakeGitHub) createPR(w http.ResponseWriter, r *http.Request) {
	var body struct{ Head, Base string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	repo := repoOf(r)
	if _, open := f.openPR(repo, body.Head, body.Base); open {
		write(w, 422, map[string]any{"message": "Validation Failed", "errors": []map[string]string{{"message": "A pull request already exists for " + body.Head + "."}}})
		return
	}
	f.mu.Lock()
	f.prs++
	pr := &fakePR{number: 6 + f.prs, head: body.Head, base: body.Base}
	head := f.refs[key(repo, body.Head)]
	f.pulls[fmt.Sprintf("%s#%d", repo, pr.number)] = pr
	f.mu.Unlock()
	write(w, 201, map[string]any{"number": pr.number, "html_url": prURL(repo, pr.number), "state": "open", "head": map[string]string{"ref": pr.head, "sha": head}})
}

// openPR is the unmerged pull request from head into base.
func (f *fakeGitHub) openPR(repo, head, base string) (fakePR, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, pr := range f.pulls {
		if strings.HasPrefix(k, repo+"#") && pr.head == head && pr.base == base && !pr.merged {
			return *pr, true
		}
	}
	return fakePR{}, false
}

// listPRs answers GET /pulls?state=open&head=owner:branch&base=b, and the merged ones for state=closed.
func (f *fakeGitHub) listPRs(w http.ResponseWriter, r *http.Request) {
	repo := repoOf(r)
	head := r.URL.Query().Get("head")
	head = head[strings.Index(head, ":")+1:]
	out := []map[string]any{}
	if r.URL.Query().Get("state") == "closed" {
		f.mu.Lock()
		defer f.mu.Unlock()
		for k, pr := range f.pulls {
			if strings.HasPrefix(k, repo+"#") && pr.head == head && pr.merged {
				out = append(out, map[string]any{"number": pr.number, "merged_at": "2026-01-01T00:00:00Z", "base": map[string]string{"ref": pr.base},
					"head": map[string]string{"ref": pr.head, "sha": cmp.Or(pr.mergedHead, f.refs[key(repo, head)])}})
			}
		}
		write(w, 200, out)
		return
	}
	if pr, ok := f.openPR(repo, head, r.URL.Query().Get("base")); ok {
		out = append(out, map[string]any{"number": pr.number, "html_url": prURL(repo, pr.number), "state": "open", "head": map[string]string{"ref": pr.head}})
	}
	write(w, 200, out)
}

// openPRByHand opens a pull request the way an employee's gh would (not through the platform).
func (f *fakeGitHub) openPRByHand(repo, head, base string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs++
	pr := &fakePR{number: 6 + f.prs, head: head, base: base}
	f.pulls[fmt.Sprintf("%s#%d", repo, pr.number)] = pr
	return pr.number
}

func prURL(repo string, n int) string { return fmt.Sprintf("https://github.com/%s/pull/%d", repo, n) }

func (f *fakeGitHub) pull(r *http.Request) (*fakePR, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr, ok := f.pulls[repoOf(r)+"#"+r.PathValue("n")]
	return pr, ok
}

func (f *fakeGitHub) getPR(w http.ResponseWriter, r *http.Request) {
	pr, ok := f.pull(r)
	if !ok {
		write(w, 404, map[string]string{"message": "Not Found"})
		return
	}
	head, _ := f.refIn(repoOf(r), pr.head)
	f.mu.Lock()
	merged := pr.merged
	defer f.mu.Unlock()
	out := map[string]any{"number": pr.number, "html_url": prURL(repoOf(r), pr.number), "state": "open", "merged": merged,
		"mergeable": !f.conflicting, "head": map[string]string{"sha": head, "ref": pr.head}}
	if merged {
		out["merge_commit_sha"] = fmt.Sprintf("sha-pr-%d-merge", pr.number)
	}
	write(w, 200, out)
}

func (f *fakeGitHub) mergePR(w http.ResponseWriter, r *http.Request) {
	pr, ok := f.pull(r)
	if !ok {
		write(w, 404, map[string]string{"message": "Not Found"})
		return
	}
	var body struct{ SHA string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	delay := f.mergeDelay
	f.mergesSent++
	f.mu.Unlock()
	time.Sleep(delay)
	f.mu.Lock()
	f.mergeCalls++
	status := f.mergeFail[repoOf(r)+"#"+r.PathValue("n")]
	if status == 0 && body.SHA != f.refs[key(repoOf(r), pr.head)] {
		f.mu.Unlock()
		write(w, 409, map[string]string{"message": "Head branch was modified. Review and try the merge again."})
		return
	}
	if status == 0 {
		pr.merged, pr.mergedHead = true, f.refs[key(repoOf(r), pr.head)]
	}
	f.mu.Unlock()
	if status != 0 {
		write(w, status, map[string]string{"message": "Pull Request is not mergeable"})
		return
	}
	write(w, 200, map[string]any{"merged": true})
}

// prOf returns a repository's pull request (base branch, merged) by head branch.
func (f *fakeGitHub) prOf(repo, head string) (fakePR, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, pr := range f.pulls {
		if strings.HasPrefix(k, repo+"#") && pr.head == head {
			return *pr, true
		}
	}
	return fakePR{}, false
}

func (f *fakeGitHub) mergeLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.merges...)
}

// setFile puts a file into a repository of the fake GitHub (every ref sees it).
func (f *fakeGitHub) setFile(repo, path, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[repo+":"+path] = content
}

func (f *fakeGitHub) contents(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	text, ok := f.files[repoOf(r)+":"+r.PathValue("path")]
	blob, isBlob := f.blobs[repoOf(r)+":"+r.URL.Query().Get("ref")+":"+r.PathValue("path")]
	f.mu.Unlock()
	if isBlob {
		write(w, 200, map[string]string{"type": "file", "sha": blob})
		return
	}
	if !ok {
		write(w, 404, map[string]string{"message": "Not Found"})
		return
	}
	write(w, 200, map[string]string{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))})
}

func (f *fakeGitHub) tree(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries := []map[string]string{}
	for k := range f.files {
		if path, ok := strings.CutPrefix(k, repoOf(r)+":"); ok {
			entries = append(entries, map[string]string{"path": path, "type": "blob"})
		}
	}
	write(w, 200, map[string]any{"tree": entries, "truncated": false})
}

// commit declares a commit's parents (the history IsAncestor walks).
func (f *fakeGitHub) commit(sha string, parents ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.parents[sha] = parents
}

// isAncestor walks the declared history: a is b or one of its ancestors.
func (f *fakeGitHub) isAncestor(a, b string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ancestorLocked(a, b)
}

func (f *fakeGitHub) ancestorLocked(a, b string) bool {
	seen := map[string]bool{}
	for todo := []string{b}; len(todo) > 0; {
		c := todo[0]
		todo = todo[1:]
		if c == a {
			return true
		}
		if !seen[c] {
			seen[c] = true
			todo = append(todo, f.parents[c]...)
		}
	}
	return false
}

// relation is GitHub compare's status of head against base.
func (f *fakeGitHub) relation(base, head string) string {
	switch {
	case base == head:
		return "identical"
	case f.isAncestor(base, head):
		return "ahead"
	case f.isAncestor(head, base):
		return "behind"
	}
	return "diverged"
}

func (f *fakeGitHub) getCommit(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	tree := cmp.Or(f.trees[r.PathValue("sha")], "tree-"+r.PathValue("sha"))
	f.mu.Unlock()
	write(w, 200, map[string]any{"sha": r.PathValue("sha"), "tree": map[string]string{"sha": tree}})
}

func (f *fakeGitHub) createCommit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.n++
	sha := fmt.Sprintf("sha-commit-%d", f.n)
	f.parents[sha] = body.Parents
	f.trees[sha] = body.Tree
	f.commits = append(f.commits, sha)
	f.mu.Unlock()
	write(w, 201, map[string]any{"sha": sha})
}

// created lists the commits made with POST git/commits.
func (f *fakeGitHub) created() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commits...)
}

// parentsOf is a commit's recorded parents.
func (f *fakeGitHub) parentsOf(sha string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.parents[sha]...)
}

// treeOf is the tree a created commit was made with.
func (f *fakeGitHub) treeOf(sha string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.trees[sha]
}
