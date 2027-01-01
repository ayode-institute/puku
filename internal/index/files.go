// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const maxFileSize = 4 * 1024 * 1024

var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".build":       true,
	".build-sam":   true,
	".artifacts":   true,
	".cache":       true,
	".gocache":     true,
	".gomodcache":  true,
	"dist":         true,
	"vendor":       true,
}

// Home returns the cache home for puku.
func Home() string {
	if v := os.Getenv("PUKU_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_CACHE_HOME"); v != "" {
		return filepath.Join(v, "puku")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "puku")
	}
	return filepath.Join(home, ".cache", "puku")
}

// ResolveRoot resolves a path to the canonical repository/worktree root.
func ResolveRoot(path string) (string, error) {
	if path == "" {
		path = "."
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	if root, err := gitOutput(abs, "rev-parse", "--show-toplevel"); err == nil {
		root = strings.TrimSpace(root)
		if root != "" {
			if resolved, err := filepath.EvalSymlinks(root); err == nil {
				root = resolved
			}
			return filepath.Clean(root), nil
		}
	}
	return filepath.Clean(abs), nil
}

func gitOutput(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func gitInfo(root string) (head string, dirty bool) {
	if out, err := gitOutput(root, "rev-parse", "HEAD"); err == nil {
		head = strings.TrimSpace(out)
	}
	if out, err := gitOutput(root, "status", "--porcelain"); err == nil {
		dirty = strings.TrimSpace(out) != ""
	}
	return head, dirty
}

func parseModulePath(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`(?m)^\s*module\s+(\S+)`)
	if m := re.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func languageFor(path string) (string, bool) {
	base := filepath.Base(path)
	switch strings.ToLower(filepath.Ext(base)) {
	case ".go":
		return "go", true
	case ".py":
		return "python", true
	case ".js", ".mjs", ".cjs", ".jsx":
		return "javascript", true
	case ".ts", ".tsx":
		return "typescript", true
	case ".sh", ".bash":
		return "shell", true
	case ".sql":
		return "sql", true
	case ".mod":
		if base == "go.mod" {
			return "gomod", true
		}
		return "", false
	case ".lua":
		return "lua", true
	case ".php":
		return "php", true
	case ".md", ".markdown", ".mdx":
		return "markdown", true
	case ".txt":
		return "text", true
	default:
		return "", false
	}
}

func skipPath(rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, p := range parts {
		if skipDirs[p] {
			return true
		}
	}
	return false
}

func discoverFiles(root string) ([]string, error) {
	var candidates []string
	if out, err := gitOutput(root, "ls-files", "-co", "--exclude-standard", "-z"); err == nil {
		for _, p := range strings.Split(out, "\x00") {
			if p == "" {
				continue
			}
			candidates = append(candidates, filepath.ToSlash(p))
		}
	} else {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			candidates = append(candidates, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	var files []string
	for _, rel := range candidates {
		if rel == "" || strings.HasPrefix(rel, "../") || skipPath(rel) {
			continue
		}
		if _, ok := languageFor(rel); !ok {
			continue
		}
		if seen[rel] {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileSize {
			continue
		}
		seen[rel] = true
		files = append(files, rel)
	}
	sort.Strings(files)
	return files, nil
}

func readSource(root, rel string) ([]byte, error) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return nil, errors.New("binary file")
	}
	return b, nil
}

func extractFile(rel string, src []byte) (Extraction, error) {
	lang, ok := languageFor(rel)
	if !ok {
		return Extraction{}, fmt.Errorf("unsupported language for %s", rel)
	}
	var ex Extraction
	var err error
	switch lang {
	case "go":
		ex, err = extractGo(rel, src)
	case "python":
		ex = extractPython(rel, src)
	case "javascript", "typescript":
		ex = extractJS(rel, src)
		ex.Language = lang
	case "shell":
		ex = extractShell(rel, src)
	case "sql":
		ex = extractSQL(rel, src)
	case "gomod":
		ex = extractGoMod(rel, src)
	case "lua", "php":
		ex = extractGeneric(rel, src, lang)
	case "markdown":
		ex = extractMarkdown(rel, src)
	case "text":
		ex = extractText(rel, src)
	default:
		ex = Extraction{Language: lang}
	}
	if err != nil {
		return ex, err
	}
	if lang != "markdown" && lang != "text" && lang != "gomod" {
		ex.CodeChunks = buildCodeChunks(rel, src, &ex)
	}
	return ex, nil
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func worktreeKey(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:8])
}

// IndexDir returns the cache directory for one worktree.
func IndexDir(home, root string) string {
	return filepath.Join(home, "indexes", worktreeKey(root))
}

// IndexPath returns the index file path for one worktree.
func IndexPath(home, root string) string {
	return filepath.Join(IndexDir(home, root), "index.puku.zip")
}
