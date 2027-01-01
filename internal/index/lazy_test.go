// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexArchiveIsLazyAndDoesNotDuplicateChunks(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	const marker = "uniquedocmarkerxyz"
	writeTestFiles(t, root, map[string]string{
		"a.go":   "package a\n\nfunc Alpha() { Beta() }\nfunc Beta() {}\n",
		"doc.md": "# Doc\n\n" + marker + "\n",
	})
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	path := IndexPath(home, root)
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	var filesBody []byte
	for _, entry := range archive.File {
		names[entry.Name] = true
		if entry.Name == "files.json" {
			reader, openErr := entry.Open()
			if openErr != nil {
				archive.Close()
				t.Fatal(openErr)
			}
			filesBody, err = io.ReadAll(reader)
			reader.Close()
			if err != nil {
				archive.Close()
				t.Fatal(err)
			}
		}
	}
	archive.Close()
	for _, want := range []string{"meta.json", "graph.json", "files.json"} {
		if !names[want] {
			t.Fatalf("archive is missing %s: %v", want, names)
		}
	}
	if count := strings.Count(string(filesBody), marker); count != 1 {
		t.Fatalf("chunk text occurs %d times in files.json, want 1", count)
	}

	graph, err := LoadGraphIndex(home, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Files) != 0 || len(graph.Chunks) != 0 || graph.Vectors != nil {
		t.Fatalf("graph-only load decoded files/chunks/vectors: files=%d chunks=%d vectors=%d",
			len(graph.Files), len(graph.Chunks), len(graph.Vectors))
	}
	if result := NewEngine(graph).FindSymbol("Alpha", 10); len(result.Matches) == 0 {
		t.Fatalf("graph-only engine could not resolve symbol: %+v", result)
	}

	search, err := LoadSearchIndex(home, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(search.Graph.Nodes) != 0 || len(search.Chunks) == 0 || search.Vectors != nil {
		t.Fatalf("search-only load decoded graph/vectors: nodes=%d chunks=%d vectors=%d",
			len(search.Graph.Nodes), len(search.Chunks), len(search.Vectors))
	}
	lex := NewEngine(search).SearchLexical(marker, LexicalOptions{})
	if len(lex.Hits) == 0 {
		t.Fatalf("search-only engine returned no lexical hits")
	}

	full, err := LoadSearchIndex(home, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if full.EmbeddingModel != "" && len(full.Chunks) > 0 && len(full.Vectors) == 0 {
		t.Fatalf("vector-enabled search load returned no vectors for model %q", full.EmbeddingModel)
	}
}

func TestStatusReadsOnlyMetadataAndContextCancellation(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeTestFiles(t, root, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	path := IndexPath(home, root)
	metaOnly := filepath.Join(t.TempDir(), "meta-only.zip")
	source, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	targetFile, err := os.Create(metaOnly)
	if err != nil {
		source.Close()
		t.Fatal(err)
	}
	target := zip.NewWriter(targetFile)
	for _, entry := range source.File {
		if entry.Name != "meta.json" {
			continue
		}
		reader, openErr := entry.Open()
		if openErr != nil {
			target.Close()
			targetFile.Close()
			source.Close()
			t.Fatal(openErr)
		}
		writer, createErr := target.Create(entry.Name)
		if createErr != nil {
			reader.Close()
			target.Close()
			targetFile.Close()
			source.Close()
			t.Fatal(createErr)
		}
		_, copyErr := io.Copy(writer, reader)
		reader.Close()
		if copyErr != nil {
			target.Close()
			targetFile.Close()
			source.Close()
			t.Fatal(copyErr)
		}
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
	if err := targetFile.Close(); err != nil {
		t.Fatal(err)
	}
	source.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(metaOnly, path); err != nil {
		t.Fatal(err)
	}
	status, err := Status(Options{Home: home, Root: root})
	if err != nil || !status.Exists || status.Files != 1 || status.Nodes == 0 {
		t.Fatalf("meta-only status = %+v err=%v", status, err)
	}
	if _, err := LoadGraphIndex(home, root); err == nil || !strings.Contains(err.Error(), "graph.json") {
		t.Fatalf("graph load without graph component = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadGraphIndexContext(ctx, home, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled graph load = %v, want context.Canceled", err)
	}
}

func TestLegacySchemaIsReportedStale(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeTestFiles(t, root, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	path := IndexPath(home, root)
	// Rewrite the archive with a meta component from an older schema version.
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries = map[string][]byte{}
	for _, entry := range archive.File {
		reader, openErr := entry.Open()
		if openErr != nil {
			archive.Close()
			t.Fatal(openErr)
		}
		data, readErr := io.ReadAll(reader)
		reader.Close()
		if readErr != nil {
			archive.Close()
			t.Fatal(readErr)
		}
		entries[entry.Name] = data
	}
	archive.Close()
	entries["meta.json"] = []byte(strings.Replace(string(entries["meta.json"]), `"schema_version":4`, `"schema_version":3`, 1))
	tmp := path + ".tmp"
	file, err := os.Create(tmp)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, data := range entries {
		entry, createErr := writer.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write(data); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	status, err := Status(Options{Home: home, Root: root})
	if err != nil || !status.Exists || !status.Stale || status.SchemaVersion != 3 {
		t.Fatalf("old-schema status = %+v err=%v", status, err)
	}
	if _, err := LoadGraphIndex(home, root); err == nil || !strings.Contains(err.Error(), "schema version") {
		t.Fatalf("old-schema graph load = %v, want schema refusal", err)
	}
}
