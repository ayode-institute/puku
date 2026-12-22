// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"sort"
	"strings"
)

func buildCodeChunks(rel string, src []byte, ex *Extraction) []DocChunk {
	if ex == nil || ex.Language == "" || ex.Language == "markdown" || ex.Language == "text" || ex.Language == "gomod" {
		return nil
	}
	lines := strings.Split(string(src), "\n")
	if len(lines) == 0 {
		return nil
	}
	type boundary struct {
		line int
		decl RawDecl
	}
	var bounds []boundary
	seenLines := map[int]bool{}
	for _, decl := range ex.Decls {
		if decl.Line <= 0 || decl.Line > len(lines) || seenLines[decl.Line] {
			continue
		}
		seenLines[decl.Line] = true
		bounds = append(bounds, boundary{line: decl.Line, decl: decl})
	}
	sort.Slice(bounds, func(i, j int) bool { return bounds[i].line < bounds[j].line })
	var chunks []DocChunk
	if len(bounds) == 0 {
		appendChunkLines(rel, "code", ex.Language, "", "", nil, 1, lines, &chunks)
		return chunks
	}
	if bounds[0].line > 1 {
		appendChunkLines(rel, "code", ex.Language, "", "", nil, 1, lines[:bounds[0].line-1], &chunks)
	}
	for i, b := range bounds {
		end := len(lines)
		if i+1 < len(bounds) {
			end = bounds[i+1].line - 1
		}
		if end < b.line {
			end = b.line
		}
		qual := b.decl.Name
		if b.decl.Receiver != "" {
			qual = b.decl.Receiver + "." + b.decl.Name
		}
		headingPath := []string{b.decl.Kind, qual}
		appendChunkLines(rel, "code", ex.Language, qual, qual, headingPath, b.line, lines[b.line-1:end], &chunks)
	}
	return chunks
}
