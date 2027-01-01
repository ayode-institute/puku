// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ayode-institute/puku/internal/embed"
)

const vectorMagic = "PUKUVEC1"

// VectorsPath returns the binary vector cache path for one worktree.
func VectorsPath(home, root string) string {
	return filepath.Join(IndexDir(home, root), "vectors.bin")
}

func chunkTextHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func readConfig(root string) (Config, error) {
	var cfg Config
	path := filepath.Join(root, ".puku.json")
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("parse .puku.json: %w", err)
	}
	cfg.CuratedPaths = cleanPatterns(cfg.CuratedPaths)
	cfg.ExcludePaths = cleanPatterns(cfg.ExcludePaths)
	return cfg, nil
}

func cleanPatterns(patterns []string) []string {
	var out []string
	for _, p := range patterns {
		p = strings.TrimSpace(strings.TrimPrefix(p, "./"))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// SaveVectors writes the binary vector cache atomically.
func SaveVectors(home, root, model string, dim int, vectors map[string][]float32) error {
	dir := IndexDir(home, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "vectors-*.tmp")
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
	w := bufio.NewWriter(tmp)
	if _, err := w.WriteString(vectorMagic); err != nil {
		tmp.Close()
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(len(model))); err != nil {
		tmp.Close()
		return err
	}
	if _, err := w.WriteString(model); err != nil {
		tmp.Close()
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(dim)); err != nil {
		tmp.Close()
		return err
	}
	keys := make([]string, 0, len(vectors))
	for k := range vectors {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if err := binary.Write(w, binary.LittleEndian, uint32(len(keys))); err != nil {
		tmp.Close()
		return err
	}
	for _, key := range keys {
		hashBytes, err := hex.DecodeString(key)
		if err != nil || len(hashBytes) != 32 {
			tmp.Close()
			return fmt.Errorf("invalid vector hash %q", key)
		}
		if _, err := w.Write(hashBytes); err != nil {
			tmp.Close()
			return err
		}
		vec := vectors[key]
		if len(vec) != dim {
			tmp.Close()
			return fmt.Errorf("vector dimension %d does not match %d for %s", len(vec), dim, key)
		}
		for _, v := range vec {
			if err := binary.Write(w, binary.LittleEndian, v); err != nil {
				tmp.Close()
				return err
			}
		}
	}
	if err := w.Flush(); err != nil {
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
	if err := os.Rename(tmpName, VectorsPath(home, root)); err != nil {
		return err
	}
	success = true
	return nil
}

func loadVectors(path string) (model string, dim int, vectors map[string][]float32, err error) {
	return loadVectorsContext(context.Background(), path)
}

func loadVectorsContext(ctx context.Context, path string) (model string, dim int, vectors map[string][]float32, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, nil, err
	}
	defer f.Close()
	r := bufio.NewReader(contextReader{ctx: ctx, reader: f})
	magic := make([]byte, len(vectorMagic))
	if _, err := io.ReadFull(r, magic); err != nil {
		return "", 0, nil, err
	}
	if string(magic) != vectorMagic {
		return "", 0, nil, fmt.Errorf("unsupported vector cache format")
	}
	var modelLen uint32
	if err := binary.Read(r, binary.LittleEndian, &modelLen); err != nil {
		return "", 0, nil, err
	}
	if modelLen > 4096 {
		return "", 0, nil, fmt.Errorf("invalid vector model length")
	}
	mb := make([]byte, modelLen)
	if _, err := io.ReadFull(r, mb); err != nil {
		return "", 0, nil, err
	}
	model = string(mb)
	var dim32, count32 uint32
	if err := binary.Read(r, binary.LittleEndian, &dim32); err != nil {
		return "", 0, nil, err
	}
	if err := binary.Read(r, binary.LittleEndian, &count32); err != nil {
		return "", 0, nil, err
	}
	dim = int(dim32)
	if dim <= 0 || dim > 8192 {
		return "", 0, nil, fmt.Errorf("invalid vector dimension %d", dim)
	}
	vectors = make(map[string][]float32, count32)
	for i := uint32(0); i < count32; i++ {
		if ctx.Err() != nil {
			return "", 0, nil, ctx.Err()
		}
		hb := make([]byte, 32)
		if _, err := io.ReadFull(r, hb); err != nil {
			return "", 0, nil, err
		}
		vec := make([]float32, dim)
		for j := 0; j < dim; j++ {
			if err := binary.Read(r, binary.LittleEndian, &vec[j]); err != nil {
				return "", 0, nil, err
			}
		}
		vectors[hex.EncodeToString(hb)] = vec
	}
	return model, dim, vectors, nil
}

func embedChunks(ctx context.Context, embedder embed.Embedder, chunks []DocChunk, oldModel string, oldDim int, oldVectors map[string][]float32) (map[string][]float32, string, int, error) {
	model := embedder.Model()
	dim := embedder.Dim()
	cache := map[string][]float32{}
	if oldModel == model && oldVectors != nil {
		if dim == 0 {
			dim = oldDim
		}
		for k, v := range oldVectors {
			if dim == 0 || len(v) == dim {
				cache[k] = v
			}
		}
	}
	used := map[string]bool{}
	missingTexts := map[string]string{}
	var missingOrder []string
	for _, ch := range chunks {
		h := chunkTextHash(ch.Text)
		used[h] = true
		if _, ok := cache[h]; ok {
			continue
		}
		if _, ok := missingTexts[h]; ok {
			continue
		}
		missingTexts[h] = ch.Text
		missingOrder = append(missingOrder, h)
	}
	const batchSize = 64
	for start := 0; start < len(missingOrder); start += batchSize {
		end := start + batchSize
		if end > len(missingOrder) {
			end = len(missingOrder)
		}
		batchHashes := missingOrder[start:end]
		texts := make([]string, len(batchHashes))
		for i, h := range batchHashes {
			texts[i] = missingTexts[h]
		}
		vecs, err := embedder.Embed(ctx, texts)
		if err != nil {
			return nil, model, dim, err
		}
		if len(vecs) != len(texts) {
			return nil, model, dim, fmt.Errorf("embedder returned %d vectors for %d texts", len(vecs), len(texts))
		}
		if dim == 0 && len(vecs) > 0 {
			dim = len(vecs[0])
		}
		for i, h := range batchHashes {
			if len(vecs[i]) != dim {
				return nil, model, dim, fmt.Errorf("embedder dimension %d does not match %d", len(vecs[i]), dim)
			}
			cache[h] = vecs[i]
		}
	}
	for h := range cache {
		if !used[h] {
			delete(cache, h)
		}
	}
	return cache, model, dim, nil
}

func countVectors(chunks []DocChunk, vectors map[string][]float32) int {
	if len(vectors) == 0 {
		return 0
	}
	n := 0
	for _, ch := range chunks {
		if _, ok := vectors[chunkTextHash(ch.Text)]; ok {
			n++
		}
	}
	return n
}
