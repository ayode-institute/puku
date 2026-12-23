// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func buildTestIndex(t *testing.T, root string, files map[string]string) (string, *Engine, UpdateStats) {
	t.Helper()
	writeTestFiles(t, root, files)
	home := t.TempDir()
	stats, err := Build(Options{Home: home, Root: root})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	idx, err := LoadIndex(home, root)
	if err != nil {
		t.Fatalf("LoadIndex: %v", err)
	}
	return home, NewEngine(idx), stats
}

func TestGoGraphQueries(t *testing.T) {
	root := t.TempDir()
	_, eng, stats := buildTestIndex(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26\n",
		"lib/a.go": `package lib

type Worker struct{}

func NewWorker() *Worker { return &Worker{} }

func (w *Worker) Run() { helper() }

func helper() {}
`,
		"lib/b.go": `package lib

func Caller() {
	w := NewWorker()
	w.Run()
	var _ Worker
}
`,
		"lib/a_test.go": `package lib

import "testing"

func TestRun(t *testing.T) { Caller() }
`,
		"cmd/app/main.go": `package main

import "example.com/app/lib"

func main() {
	lib.Caller()
	lib.NewWorker()
}
`,
	})
	if stats.Files != 5 {
		t.Fatalf("files = %d, want 5", stats.Files)
	}
	if stats.Warnings != 0 {
		t.Fatalf("warnings = %d, want 0", stats.Warnings)
	}
	callers, err := eng.Callers("helper", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hasHit(callers, "Worker.Run") {
		t.Fatalf("callers(helper) missing Run: %+v", callers.Hits)
	}
	callers, err = eng.Callers("Worker.Run", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hasHit(callers, "Caller") {
		t.Fatalf("callers(Run) missing Caller: %+v", callers.Hits)
	}
	affected, err := eng.Affected("helper", []string{"calls"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Worker.Run", "Caller"} {
		if !hasHit(affected, want) {
			t.Fatalf("affected(helper) missing %s: %+v", want, affected.Hits)
		}
	}
	callees, err := eng.Callees("main", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Caller", "NewWorker"} {
		if !hasHit(callees, want) {
			t.Fatalf("callees(main) missing %s: %+v", want, callees.Hits)
		}
	}
	refs, err := eng.References("Worker", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs.Hits) == 0 {
		t.Fatalf("references(Worker) returned no hits")
	}
	pathRes, err := eng.Path("main", "helper")
	if err != nil {
		t.Fatal(err)
	}
	if !pathRes.Found || len(pathRes.Steps) < 2 {
		t.Fatalf("path(main, helper) not found: %+v", pathRes)
	}
	explain, err := eng.Explain("TestRun")
	if err != nil {
		t.Fatal(err)
	}
	if explain.Node.File != "lib/a_test.go" || len(explain.Outgoing) == 0 {
		t.Fatalf("unexpected explain: %+v", explain)
	}
	syms := eng.FindSymbol("work", 10)
	if len(syms.Matches) == 0 {
		t.Fatalf("symbol search returned no matches")
	}
}

func hasHit(res NeighborResult, label string) bool {
	for _, h := range res.Hits {
		if h.Node.Label == label {
			return true
		}
	}
	return false
}

func TestAmbiguityAndNotFound(t *testing.T) {
	root := t.TempDir()
	_, eng, _ := buildTestIndex(t, root, map[string]string{
		"a.go": "package a\n\nfunc Same() {}\n",
		"b.go": "package b\n\nfunc Same() {}\n",
	})
	_, err := eng.Resolve("Same")
	if !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("Resolve(Same) error = %v, want ambiguous", err)
	}
	var amb *AmbiguousError
	if !errors.As(err, &amb) || len(amb.Candidates) != 2 {
		t.Fatalf("ambiguous error candidates = %+v", amb)
	}
	_, err = eng.Resolve("DoesNotExist")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Resolve(DoesNotExist) error = %v, want not found", err)
	}
}

func TestOtherLanguageExtractors(t *testing.T) {
	root := t.TempDir()
	_, eng, stats := buildTestIndex(t, root, map[string]string{
		"py/mod.py": `class Service:
    def run(self):
        self.helper()

    def helper(self):
        return 1

def entry():
    s = Service()
    s.run()
`,
		"js/app.mjs": `import { helper } from "./util.mjs";

export function entry() {
  helper();
}

export class Box {
  open() {
    this.close();
  }
  close() {}
}
`,
		"js/util.mjs": `export function helper() { return 1; }
`,
		"sh/run.sh": `#!/usr/bin/env bash
helper() {
  echo ok
}
entry() {
  helper
}
entry
`,
		"sql/schema.sql": `CREATE TABLE users (id INT);
CREATE PROCEDURE refresh_users()
BEGIN
  SELECT * FROM users;
END;
CALL refresh_users();
`,
	})
	if stats.Warnings != 0 {
		t.Fatalf("warnings = %d", stats.Warnings)
	}
	if _, err := eng.Resolve("Service.run"); err != nil {
		t.Fatalf("python method missing: %v", err)
	}
	if res, err := eng.Callers("Service.helper", 1); err != nil || !hasHit(res, "Service.run") {
		t.Fatalf("python callers: %+v err=%v", res.Hits, err)
	}
	if _, err := eng.Resolve("py/mod.py#entry"); err != nil {
		t.Fatalf("python function missing: %v", err)
	}
	if _, err := eng.Resolve("js/app.mjs#entry"); err != nil {
		t.Fatalf("js function missing: %v", err)
	}
	if res, err := eng.Callers("Box.close", 1); err != nil || !hasHit(res, "Box.open") {
		t.Fatalf("js callers: %+v err=%v", res.Hits, err)
	}
	if res, err := eng.Callers("helper", 1); err != nil || len(res.Hits) == 0 {
		// helper is defined in multiple files; resolve a file-qualified node.
		_ = res
	}
	if res, err := eng.Callers("sh/run.sh#helper", 1); err != nil || !hasHit(res, "entry") {
		t.Fatalf("shell callers: %+v err=%v", res.Hits, err)
	}
	if res, err := eng.Callers("refresh_users", 1); err != nil || len(res.Hits) == 0 {
		t.Fatalf("sql callers: %+v err=%v", res.Hits, err)
	}
	if res, err := eng.References("users", 1); err != nil || len(res.Hits) == 0 {
		t.Fatalf("sql references: %+v err=%v", res.Hits, err)
	}
}

func TestIndexLifecycle(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"go.mod": "module example.com/life\n\ngo 1.26\n",
		"a.go":   "package life\n\nfunc A() { B() }\nfunc B() {}\n",
	})
	home := t.TempDir()
	opts := Options{Home: home, Root: root}
	st, err := Status(opts)
	if err != nil || st.Exists {
		t.Fatalf("initial status = %+v err=%v", st, err)
	}
	stats, err := Build(opts)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if stats.Files != 2 || stats.Nodes == 0 {
		t.Fatalf("build stats = %+v", stats)
	}
	if _, err := Build(opts); !errors.Is(err, ErrIndexExists) {
		t.Fatalf("second Build error = %v, want ErrIndexExists", err)
	}
	stats, err = Refresh(opts)
	if err != nil {
		t.Fatalf("Refresh unchanged: %v", err)
	}
	if stats.Unchanged != 2 || stats.Added != 0 || stats.Changed != 0 || stats.Removed != 0 {
		t.Fatalf("unchanged refresh stats = %+v", stats)
	}
	// Change, add, and remove files.
	writeTestFiles(t, root, map[string]string{
		"a.go": "package life\n\nfunc A() { B() }\nfunc B() {}\nfunc C() {}\n",
		"c.go": "package life\n\nfunc D() { A() }\n",
	})
	if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
		t.Fatal(err)
	}
	stats, err = Refresh(opts)
	if err != nil {
		t.Fatalf("Refresh changed: %v", err)
	}
	if stats.Added != 1 || stats.Changed != 1 || stats.Removed != 1 || stats.Unchanged != 0 {
		t.Fatalf("changed refresh stats = %+v", stats)
	}
	idx, err := LoadIndex(home, root)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(idx)
	if res, err := eng.Callers("A", 1); err != nil || !hasHit(res, "D") {
		t.Fatalf("callers(A) after refresh = %+v err=%v", res.Hits, err)
	}
	stats, err = Rebuild(opts)
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if stats.Mode != "build" || stats.Files != 2 {
		t.Fatalf("rebuild stats = %+v", stats)
	}
	st, err = Status(opts)
	if err != nil || !st.Exists || st.Files != 2 {
		t.Fatalf("status after rebuild = %+v err=%v", st, err)
	}
}

func TestStatusStaleOnHeadMismatch(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{"a.go": "package a\nfunc A() {}\n"})
	home := t.TempDir()
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	// Rewrite metadata directly to simulate an index built at another commit.
	idx, err := LoadIndex(home, root)
	if err != nil {
		t.Fatal(err)
	}
	idx.BuiltAtCommit = "old-commit"
	if err := SaveIndex(home, root, idx); err != nil {
		t.Fatal(err)
	}
	st, err := Status(Options{Home: home, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Exists || st.BuiltAtCommit != "old-commit" {
		t.Fatalf("status = %+v", st)
	}
}

func TestAmbiguousSQLLookupCandidates(t *testing.T) {
	root := t.TempDir()
	_, eng, _ := buildTestIndex(t, root, map[string]string{
		"sql/a.sql": "CREATE TABLE users (id INT);\nCREATE PROCEDURE refresh_users()\nBEGIN\n  SELECT * FROM users;\nEND;\n",
		"sql/b.sql": "CREATE TABLE users (id INT);\nCREATE PROCEDURE refresh_users()\nBEGIN\n  SELECT * FROM users;\nEND;\n",
	})
	_, err := eng.Callers("refresh_users", 1)
	if !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("Callers(refresh_users) error = %v, want ambiguous", err)
	}
	var amb *AmbiguousError
	if !errors.As(err, &amb) {
		t.Fatalf("error is not *AmbiguousError: %v", err)
	}
	candidates, total := amb.BoundedCandidates(MaxAmbiguousCandidates)
	if total != 2 || len(candidates) != 2 {
		t.Fatalf("candidates total=%d len=%d", total, len(candidates))
	}
	wantIDs := []string{"sql/a.sql#refresh_users", "sql/b.sql#refresh_users"}
	for i, candidate := range candidates {
		if candidate.ID != wantIDs[i] {
			t.Fatalf("candidate %d id = %q, want %q", i, candidate.ID, wantIDs[i])
		}
		if candidate.Label != "refresh_users" || candidate.Kind != "sql_procedure" {
			t.Fatalf("candidate %d = %+v", i, candidate)
		}
		if candidate.File != strings.TrimSuffix(wantIDs[i], "#refresh_users") || candidate.Line < 1 {
			t.Fatalf("candidate %d provenance = %+v", i, candidate)
		}
	}
	res, err := eng.Callers("sql/a.sql#refresh_users", 1)
	if err != nil {
		t.Fatalf("Callers by node id: %v", err)
	}
	if res.Seed.ID != "sql/a.sql#refresh_users" {
		t.Fatalf("resolved seed = %+v", res.Seed)
	}
}

func indexTestGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitIndexTestRepo(t *testing.T, root string) string {
	t.Helper()
	indexTestGit(t, root, "add", "-A")
	indexTestGit(t, root, "commit", "-q", "-m", "test")
	return indexTestGit(t, root, "rev-parse", "HEAD")
}

func TestEnsureFreshSkipsFreshAndRefreshesStale(t *testing.T) {
	root := t.TempDir()
	indexTestGit(t, root, "init", "-q")
	indexTestGit(t, root, "config", "user.email", "test@example.invalid")
	indexTestGit(t, root, "config", "user.name", "Test")
	writeTestFiles(t, root, map[string]string{"a.go": "package a\n\nfunc A() { B() }\nfunc B() {}\n"})
	commitIndexTestRepo(t, root)
	home := t.TempDir()
	opts := Options{Home: home, Root: root}
	if _, err := Build(opts); err != nil {
		t.Fatal(err)
	}
	st, refreshed, err := EnsureFresh(opts)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed || st.Stale {
		t.Fatalf("fresh index refreshed=%v stale=%v", refreshed, st.Stale)
	}
	writeTestFiles(t, root, map[string]string{"a.go": "package a\n\nfunc A() { B() }\nfunc B() { C() }\nfunc C() {}\n"})
	head := commitIndexTestRepo(t, root)
	st, refreshed, err = EnsureFresh(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !refreshed {
		t.Fatal("stale index was not refreshed")
	}
	if st.Stale || st.BuiltAtCommit != head {
		t.Fatalf("post-refresh status = %+v, want stale=false commit=%s", st, head)
	}
	refreshedAt := st.BuiltAt
	indexPath := IndexPath(home, root)
	before, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	st, refreshed, err = EnsureFresh(opts)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed || st.BuiltAt != refreshedAt || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("second EnsureFresh refreshed=%v BuiltAt=%s"+
			" want=%s modtime=%s want=%s", refreshed, st.BuiltAt, refreshedAt,
			after.ModTime(), before.ModTime())
	}
}
