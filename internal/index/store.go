// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	idx.VectorCount = countVectors(idx.Chunks, vectors)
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
		meta, _, err := readMetaRaw(context.Background(), home, root)
		if err != nil {
			return err
		}
		head, _ := gitInfo(root)
		if meta.SchemaVersion != SchemaVersion || (head != "" && meta.BuiltAtCommit != "" && head != meta.BuiltAtCommit) {
			if _, err := refreshLocked(home, root); err != nil {
				return err
			}
			refreshed = true
		}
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
	idx.VectorCount = countVectors(idx.Chunks, vectors)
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

// SaveIndex writes the versioned component archive atomically. Metadata, graph
// topology and searchable file/chunk data live in separate entries so callers
// can decode only what their query needs; chunks are stored once inside each
// file entry, never duplicated at the top level.
func SaveIndex(home, root string, idx *Index) error {
	dir := IndexDir(home, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if idx.Chunks == nil {
		idx.Chunks = collectChunks(idx.Files)
	}
	if idx.VectorCount == 0 && idx.Vectors != nil {
		idx.VectorCount = len(idx.Vectors)
	}
	meta := metaFromIndex(idx)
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
	zw := zip.NewWriter(tmp)
	if err := writeZipEntry(zw, "meta.json", meta); err != nil {
		zw.Close()
		tmp.Close()
		return err
	}
	if err := writeZipEntry(zw, "graph.json", idx.Graph); err != nil {
		zw.Close()
		tmp.Close()
		return err
	}
	if err := writeZipEntry(zw, "files.json", idx.Files); err != nil {
		zw.Close()
		tmp.Close()
		return err
	}
	if err := zw.Close(); err != nil {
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

// ReadMeta reads only the metadata component of the index archive.
func ReadMeta(home, root string) (*IndexMeta, error) {
	return ReadMetaContext(context.Background(), home, root)
}

// ReadMetaContext reads only the metadata component, cancelling on ctx.
func ReadMetaContext(ctx context.Context, home, root string) (*IndexMeta, error) {
	meta, resolved, err := readMetaRaw(ctx, home, root)
	if err != nil {
		return nil, err
	}
	if meta.SchemaVersion != SchemaVersion {
		return meta, fmt.Errorf("index schema version %d is not supported for %s (want %d); run puku index rebuild", meta.SchemaVersion, resolved, SchemaVersion)
	}
	return meta, nil
}

func readMetaRaw(ctx context.Context, home, root string) (*IndexMeta, string, error) {
	if home == "" {
		home = Home()
	}
	resolved, err := ResolveRoot(root)
	if err != nil {
		return nil, "", err
	}
	var meta IndexMeta
	if err := decodeZipEntry(ctx, IndexPath(home, resolved), "meta.json", &meta); err != nil {
		if os.IsNotExist(err) {
			return nil, resolved, fmt.Errorf("%w for %s (run puku index build)", ErrNoIndex, resolved)
		}
		return nil, resolved, err
	}
	return &meta, resolved, nil
}

// LoadIndex reads the full index for root (metadata, graph, files/chunks and
// vectors). Query paths should prefer LoadGraphIndex or LoadSearchIndex so they
// do not decode components they do not use.
func LoadIndex(home, root string) (*Index, error) {
	return LoadIndexContext(context.Background(), home, root)
}

// LoadIndexContext reads the full index, cancelling on ctx.
func LoadIndexContext(ctx context.Context, home, root string) (*Index, error) {
	if home == "" {
		home = Home()
	}
	resolved, err := ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	meta, err := ReadMetaContext(ctx, home, resolved)
	if err != nil {
		return nil, err
	}
	idx := indexFromMeta(meta)
	if err := decodeZipEntry(ctx, IndexPath(home, resolved), "graph.json", &idx.Graph); err != nil {
		return nil, fmt.Errorf("read index graph: %w", err)
	}
	if err := decodeZipEntry(ctx, IndexPath(home, resolved), "files.json", &idx.Files); err != nil {
		return nil, fmt.Errorf("read index files: %w", err)
	}
	if idx.Files == nil {
		idx.Files = map[string]FileEntry{}
	}
	idx.Chunks = collectChunks(idx.Files)
	if model, dim, vectors, verr := loadVectorsContext(ctx, VectorsPath(home, resolved)); verr == nil && model == idx.EmbeddingModel && dim == idx.EmbeddingDim {
		idx.Vectors = vectors
	}
	return idx, nil
}

// LoadGraphIndex loads only metadata and graph topology. Files/chunks and the
// vector cache are not decoded, so code-graph queries stay bounded on large
// indexes.
func LoadGraphIndex(home, root string) (*Index, error) {
	return LoadGraphIndexContext(context.Background(), home, root)
}

// LoadGraphIndexContext loads metadata and graph topology with cancellation.
func LoadGraphIndexContext(ctx context.Context, home, root string) (*Index, error) {
	if home == "" {
		home = Home()
	}
	resolved, err := ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	meta, err := ReadMetaContext(ctx, home, resolved)
	if err != nil {
		return nil, err
	}
	idx := indexFromMeta(meta)
	if err := decodeZipEntry(ctx, IndexPath(home, resolved), "graph.json", &idx.Graph); err != nil {
		return nil, fmt.Errorf("read index graph: %w", err)
	}
	idx.Files = map[string]FileEntry{}
	return idx, nil
}

// LoadSearchIndex loads metadata and file/chunk data; vectors are decoded only
// when withVectors is true. Graph topology is not decoded for lexical, exact and
// semantic queries.
func LoadSearchIndex(home, root string, withVectors bool) (*Index, error) {
	return LoadSearchIndexContext(context.Background(), home, root, withVectors)
}

// LoadSearchIndexContext loads search data with cancellation.
func LoadSearchIndexContext(ctx context.Context, home, root string, withVectors bool) (*Index, error) {
	if home == "" {
		home = Home()
	}
	resolved, err := ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	meta, err := ReadMetaContext(ctx, home, resolved)
	if err != nil {
		return nil, err
	}
	idx := indexFromMeta(meta)
	if err := decodeZipEntry(ctx, IndexPath(home, resolved), "files.json", &idx.Files); err != nil {
		return nil, fmt.Errorf("read index files: %w", err)
	}
	if idx.Files == nil {
		idx.Files = map[string]FileEntry{}
	}
	idx.Chunks = collectChunks(idx.Files)
	if withVectors {
		if model, dim, vectors, verr := loadVectorsContext(ctx, VectorsPath(home, resolved)); verr == nil && model == idx.EmbeddingModel && dim == idx.EmbeddingDim {
			idx.Vectors = vectors
		}
	}
	return idx, nil
}

func metaFromIndex(idx *Index) IndexMeta {
	chunks := idx.Chunks
	if chunks == nil {
		chunks = collectChunks(idx.Files)
	}
	vectors := idx.VectorCount
	if vectors == 0 {
		vectors = len(idx.Vectors)
	}
	return IndexMeta{
		SchemaVersion: idx.SchemaVersion, Root: idx.Root, BuiltAt: idx.BuiltAt,
		BuiltAtCommit: idx.BuiltAtCommit, Dirty: idx.Dirty, ModulePath: idx.ModulePath,
		Config: idx.Config, EmbeddingModel: idx.EmbeddingModel, EmbeddingDim: idx.EmbeddingDim,
		Warnings: idx.Warnings, Files: len(idx.Files), Nodes: len(idx.Graph.Nodes),
		Edges: len(idx.Graph.Edges), Docs: countDocs(idx.Files), Chunks: len(chunks), Vectors: vectors,
	}
}

func indexFromMeta(meta *IndexMeta) *Index {
	return &Index{
		SchemaVersion: meta.SchemaVersion, Root: meta.Root, BuiltAt: meta.BuiltAt,
		BuiltAtCommit: meta.BuiltAtCommit, Dirty: meta.Dirty, ModulePath: meta.ModulePath,
		Config: meta.Config, EmbeddingModel: meta.EmbeddingModel, EmbeddingDim: meta.EmbeddingDim,
		VectorCount: meta.Vectors, Warnings: append([]string(nil), meta.Warnings...),
	}
}

func writeZipEntry(zw *zip.Writer, name string, value any) error {
	writer, err := zw.Create(name)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(writer)
	return encoder.Encode(value)
}

func decodeZipEntry(ctx context.Context, path, name string, target any) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	var entry *zip.File
	for _, file := range archive.File {
		if file.Name == name {
			entry = file
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("index archive %s has no %s component; run puku index rebuild", path, name)
	}
	reader, err := entry.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	decoder := json.NewDecoder(contextReader{ctx: ctx, reader: reader})
	if err := decoder.Decode(target); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
	}
	return r.reader.Read(p)
}

// Status reports index presence and metadata from the small metadata
// component; it never decodes the graph, chunks or vector cache.
func Status(opts Options) (StatusInfo, error) {
	return StatusContext(context.Background(), opts)
}

// StatusContext reports index presence and metadata with cancellation.
func StatusContext(ctx context.Context, opts Options) (StatusInfo, error) {
	home := opts.Home
	if home == "" {
		home = Home()
	}
	root, err := ResolveRoot(opts.Root)
	if err != nil {
		return StatusInfo{}, err
	}
	path := IndexPath(home, root)
	st := StatusInfo{Root: root, IndexPath: path}
	if info, statErr := os.Stat(path); statErr == nil {
		st.IndexBytes = info.Size()
	}
	head, dirty := gitInfo(root)
	st.CurrentCommit = head
	st.Dirty = dirty
	var meta IndexMeta
	if err := decodeZipEntry(ctx, path, "meta.json", &meta); err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	st.Exists = true
	st.SchemaVersion = meta.SchemaVersion
	st.BuiltAt = meta.BuiltAt.Format(time.RFC3339)
	st.BuiltAtCommit = meta.BuiltAtCommit
	st.Files = meta.Files
	st.Nodes = meta.Nodes
	st.Edges = meta.Edges
	st.Docs = meta.Docs
	st.Chunks = meta.Chunks
	st.Vectors = meta.Vectors
	st.EmbeddingModel = meta.EmbeddingModel
	st.Warnings = len(meta.Warnings)
	st.Stale = meta.SchemaVersion != SchemaVersion || (head != "" && meta.BuiltAtCommit != "" && head != meta.BuiltAtCommit)
	return st, nil
}
