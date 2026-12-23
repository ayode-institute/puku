// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/ayode-institute/puku/internal/embed"
)

type extractionResult struct {
	rel string
	ent FileEntry
	err error
}

func withLock(dir string, fn func() error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

func collectChunks(files map[string]FileEntry) []DocChunk {
	var chunks []DocChunk
	for _, ent := range files {
		if ent.Extraction.Doc != nil {
			chunks = append(chunks, ent.Extraction.Doc.Chunks...)
		}
		if len(ent.Extraction.CodeChunks) > 0 {
			chunks = append(chunks, ent.Extraction.CodeChunks...)
		}
	}
	sort.Slice(chunks, func(i, j int) bool {
		if chunks[i].Path != chunks[j].Path {
			return chunks[i].Path < chunks[j].Path
		}
		if chunks[i].LineStart != chunks[j].LineStart {
			return chunks[i].LineStart < chunks[j].LineStart
		}
		return chunks[i].ID < chunks[j].ID
	})
	return chunks
}

func countDocs(files map[string]FileEntry) int {
	n := 0
	for _, ent := range files {
		if ent.Extraction.Doc != nil {
			n++
		}
	}
	return n
}

func workerCount(n int) int {
	if n < 1 {
		return 1
	}
	w := runtime.NumCPU()
	if w > 8 {
		w = 8
	}
	if w > n {
		w = n
	}
	if w < 1 {
		w = 1
	}
	return w
}

func extractAll(root string, rels []string) (map[string]FileEntry, []string) {
	files := make(map[string]FileEntry, len(rels))
	var warnings []string
	if len(rels) == 0 {
		return files, warnings
	}
	jobs := make(chan string)
	results := make(chan extractionResult)
	var wg sync.WaitGroup
	for i := 0; i < workerCount(len(rels)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rel := range jobs {
				src, err := readSource(root, rel)
				if err != nil {
					results <- extractionResult{rel: rel, err: err}
					continue
				}
				ex, err := extractFile(rel, src)
				results <- extractionResult{
					rel: rel,
					ent: FileEntry{SHA256: hashBytes(src), Size: int64(len(src)), Extraction: ex},
					err: err,
				}
			}
		}()
	}
	go func() {
		for _, rel := range rels {
			jobs <- rel
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	for res := range results {
		if res.err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", res.rel, res.err))
			// Keep a minimal file entry when the file could still be read.
			if res.ent.Extraction.Language == "" {
				if lang, ok := languageFor(res.rel); ok {
					res.ent.Extraction.Language = lang
				}
			}
			if res.ent.SHA256 != "" {
				files[res.rel] = res.ent
			}
			continue
		}
		files[res.rel] = res.ent
	}
	sort.Strings(warnings)
	return files, warnings
}

func refreshFiles(root string, rels []string, old map[string]FileEntry) (map[string]FileEntry, int, int, int, int, []string) {
	newFiles := make(map[string]FileEntry, len(rels))
	oldSet := make(map[string]bool, len(old))
	for p := range old {
		oldSet[p] = true
	}
	added, changed, unchanged := 0, 0, 0
	var warnings []string
	type result struct {
		rel    string
		ent    FileEntry
		status string
		warn   string
	}
	if len(rels) > 0 {
		jobs := make(chan string)
		results := make(chan result)
		var wg sync.WaitGroup
		for i := 0; i < workerCount(len(rels)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for rel := range jobs {
					src, err := readSource(root, rel)
					if err != nil {
						results <- result{rel: rel, warn: fmt.Sprintf("%s: %v", rel, err)}
						continue
					}
					sum := hashBytes(src)
					prev, exists := old[rel]
					if exists && prev.SHA256 == sum {
						results <- result{rel: rel, ent: prev, status: "unchanged"}
						continue
					}
					ex, err := extractFile(rel, src)
					if err != nil {
						results <- result{rel: rel, ent: FileEntry{SHA256: sum, Size: int64(len(src)), Extraction: ex}, warn: fmt.Sprintf("%s: %v", rel, err)}
						continue
					}
					status := "added"
					if exists {
						status = "changed"
					}
					results <- result{rel: rel, ent: FileEntry{SHA256: sum, Size: int64(len(src)), Extraction: ex}, status: status}
				}
			}()
		}
		go func() {
			for _, rel := range rels {
				jobs <- rel
			}
			close(jobs)
			wg.Wait()
			close(results)
		}()
		for res := range results {
			if res.warn != "" {
				warnings = append(warnings, res.warn)
			}
			if res.ent.SHA256 == "" {
				continue
			}
			newFiles[res.rel] = res.ent
			switch res.status {
			case "added":
				added++
			case "changed":
				changed++
			case "unchanged":
				unchanged++
			}
		}
	}
	removed := 0
	for p := range oldSet {
		if _, ok := newFiles[p]; !ok {
			removed++
		}
	}
	sort.Strings(warnings)
	return newFiles, added, changed, removed, unchanged, warnings
}

// Build creates a new index for root; it fails if an index already exists.
func Build(opts Options) (UpdateStats, error) {
	home := opts.Home
	if home == "" {
		home = Home()
	}
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return UpdateStats{}, err
	}
	dir := IndexDir(home, root)
	var stats UpdateStats
	err = withLock(dir, func() error {
		if _, err := os.Stat(IndexPath(home, root)); err == nil {
			return fmt.Errorf("%w: %s (use refresh or rebuild)", ErrIndexExists, IndexPath(home, root))
		}
		var buildErr error
		stats, buildErr = buildLocked(home, root)
		return buildErr
	})
	if err != nil {
		return UpdateStats{}, err
	}
	return stats, nil
}

// Refresh updates an existing index incrementally.
func Refresh(opts Options) (UpdateStats, error) {
	home := opts.Home
	if home == "" {
		home = Home()
	}
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return UpdateStats{}, err
	}
	dir := IndexDir(home, root)
	var stats UpdateStats
	err = withLock(dir, func() error {
		var refreshErr error
		stats, refreshErr = refreshLocked(home, root)
		return refreshErr
	})
	if err != nil {
		return UpdateStats{}, err
	}
	return stats, nil
}

// refreshLocked refreshes the index for an already-resolved root. The caller
// holds the per-worktree lock.
func refreshLocked(home, root string) (UpdateStats, error) {
	idx, err := LoadIndex(home, root)
	if err != nil {
		return UpdateStats{}, err
	}
	rels, err := discoverFiles(root)
	if err != nil {
		return UpdateStats{}, err
	}
	newFiles, added, changed, removed, unchanged, warnings := refreshFiles(root, rels, idx.Files)
	cfg, err := readConfig(root)
	if err != nil {
		return UpdateStats{}, err
	}
	idx.Config = cfg
	idx.Files = newFiles
	idx.Warnings = warnings
	idx.Root = root
	idx.ModulePath = parseModulePath(root)
	idx.Graph = resolveGraph(root, idx.ModulePath, idx.Files)
	idx.Chunks = collectChunks(idx.Files)
	idx.SchemaVersion = SchemaVersion
	idx.BuiltAt = time.Now().UTC()
	idx.BuiltAtCommit, idx.Dirty = gitInfo(root)
	vectors, model, dim, err := embedChunks(context.Background(), embed.FromEnv(), idx.Chunks, idx.EmbeddingModel, idx.EmbeddingDim, idx.Vectors)
	if err != nil {
		return UpdateStats{}, err
	}
	idx.EmbeddingModel, idx.EmbeddingDim = model, dim
	if err := SaveVectors(home, root, model, dim, vectors); err != nil {
		return UpdateStats{}, err
	}
	if err := SaveIndex(home, root, idx); err != nil {
		return UpdateStats{}, err
	}
	return UpdateStats{
		Root: root, IndexPath: IndexPath(home, root), Files: len(idx.Files),
		Added: added, Changed: changed, Removed: removed, Unchanged: unchanged,
		Nodes: len(idx.Graph.Nodes), Edges: len(idx.Graph.Edges),
		Docs: countDocs(idx.Files), Chunks: len(idx.Chunks),
		Vectors: countVectors(idx.Chunks, vectors), EmbeddingModel: model,
		Warnings: len(idx.Warnings), Mode: "refresh",
	}, nil
}

// staleIdx reports whether idx no longer matches head under the repository's
// existing staleness rule (schema or build-commit divergence).
func staleIdx(idx *Index, head string) bool {
	if idx.SchemaVersion != SchemaVersion {
		return true
	}
	if head != "" && idx.BuiltAtCommit != "" && head != idx.BuiltAtCommit {
		return true
	}
	return false
}

// EnsureFresh refreshes a stale index once under the per-worktree lock and
// reports whether it wrote. A fresh index is left untouched.
func EnsureFresh(opts Options) (StatusInfo, bool, error) {
	home := opts.Home
	if home == "" {
		home = Home()
	}
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return StatusInfo{}, false, err
	}
	dir := IndexDir(home, root)
	refreshed := false
	err = withLock(dir, func() error {
		idx, err := LoadIndex(home, root)
		if err != nil {
			return err
		}
		head, _ := gitInfo(root)
		if !staleIdx(idx, head) {
			return nil
		}
		if _, err := refreshLocked(home, root); err != nil {
			return err
		}
		refreshed = true
		return nil
	})
	if err != nil {
		return StatusInfo{}, false, err
	}
	st, err := Status(Options{Home: home, Root: root})
	if err != nil {
		return StatusInfo{}, refreshed, err
	}
	return st, refreshed, nil
}

// Rebuild removes the index for root and builds it from scratch.
func Rebuild(opts Options) (UpdateStats, error) {
	home := opts.Home
	if home == "" {
		home = Home()
	}
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return UpdateStats{}, err
	}
	dir := IndexDir(home, root)
	var stats UpdateStats
	err = withLock(dir, func() error {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		var buildErr error
		stats, buildErr = buildLocked(home, root)
		return buildErr
	})
	if err != nil {
		return UpdateStats{}, err
	}
	return stats, nil
}

func buildLocked(home, root string) (UpdateStats, error) {
	rels, err := discoverFiles(root)
	if err != nil {
		return UpdateStats{}, err
	}
	cfg, err := readConfig(root)
	if err != nil {
		return UpdateStats{}, err
	}
	files, warnings := extractAll(root, rels)
	modulePath := parseModulePath(root)
	head, dirty := gitInfo(root)
	idx := &Index{
		SchemaVersion: SchemaVersion,
		Root:          root,
		BuiltAt:       time.Now().UTC(),
		BuiltAtCommit: head,
		Dirty:         dirty,
		ModulePath:    modulePath,
		Config:        cfg,
		Files:         files,
		Warnings:      warnings,
		Graph:         resolveGraph(root, modulePath, files),
	}
	idx.Chunks = collectChunks(idx.Files)
	vectors, model, dim, err := embedChunks(context.Background(), embed.FromEnv(), idx.Chunks, "", 0, nil)
	if err != nil {
		return UpdateStats{}, err
	}
	idx.EmbeddingModel, idx.EmbeddingDim = model, dim
	if err := SaveVectors(home, root, model, dim, vectors); err != nil {
		return UpdateStats{}, err
	}
	if err := SaveIndex(home, root, idx); err != nil {
		return UpdateStats{}, err
	}
	return UpdateStats{
		Root: root, IndexPath: IndexPath(home, root), Files: len(idx.Files),
		Added: len(idx.Files), Nodes: len(idx.Graph.Nodes), Edges: len(idx.Graph.Edges),
		Docs: countDocs(idx.Files), Chunks: len(idx.Chunks),
		Vectors: countVectors(idx.Chunks, vectors), EmbeddingModel: model,
		Warnings: len(idx.Warnings), Mode: "build",
	}, nil
}

// SaveIndex writes an index atomically.
func SaveIndex(home, root string, idx *Index) error {
	dir := IndexDir(home, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			os.Remove(tmpName)
		}
	}()
	gz := gzip.NewWriter(tmp)
	enc := json.NewEncoder(gz)
	if err := enc.Encode(idx); err != nil {
		gz.Close()
		tmp.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, IndexPath(home, root)); err != nil {
		return err
	}
	success = true
	return nil
}

// LoadIndex reads the index for root.
func LoadIndex(home, root string) (*Index, error) {
	if home == "" {
		home = Home()
	}
	resolved, err := ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	idx, err := loadIndexFile(IndexPath(home, resolved))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w for %s (run puku index build)", ErrNoIndex, resolved)
		}
		return nil, err
	}
	model, dim, vectors, verr := loadVectors(VectorsPath(home, resolved))
	if verr == nil && model == idx.EmbeddingModel && dim == idx.EmbeddingDim {
		idx.Vectors = vectors
	}
	return idx, nil
}

func loadIndexFile(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	var idx Index
	if err := json.NewDecoder(gz).Decode(&idx); err != nil {
		return nil, err
	}
	if idx.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("index schema version %d is not supported (want %d); run rebuild", idx.SchemaVersion, SchemaVersion)
	}
	if idx.Files == nil {
		idx.Files = map[string]FileEntry{}
	}
	return &idx, nil
}

// Status reports index presence and metadata.
func Status(opts Options) (StatusInfo, error) {
	home := opts.Home
	if home == "" {
		home = Home()
	}
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return StatusInfo{}, err
	}
	st := StatusInfo{Root: root, IndexPath: IndexPath(home, root)}
	head, dirty := gitInfo(root)
	st.CurrentCommit = head
	st.Dirty = dirty
	idx, err := loadIndexFile(st.IndexPath)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	if model, dim, vectors, verr := loadVectors(VectorsPath(home, root)); verr == nil && model == idx.EmbeddingModel && dim == idx.EmbeddingDim {
		idx.Vectors = vectors
	}
	st.Exists = true
	st.SchemaVersion = idx.SchemaVersion
	st.BuiltAt = idx.BuiltAt.Format(time.RFC3339)
	st.BuiltAtCommit = idx.BuiltAtCommit
	st.Files = len(idx.Files)
	st.Nodes = len(idx.Graph.Nodes)
	st.Edges = len(idx.Graph.Edges)
	st.Docs = countDocs(idx.Files)
	st.Chunks = len(idx.Chunks)
	st.Vectors = countVectors(idx.Chunks, idx.Vectors)
	st.EmbeddingModel = idx.EmbeddingModel
	st.Warnings = len(idx.Warnings)
	st.Stale = staleIdx(idx, head)
	return st, nil
}
