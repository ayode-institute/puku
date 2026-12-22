// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

const maxChunkBytes = 4000

var (
	mdHeadingRe = regexp.MustCompile(`^(#{1,6})[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	mdLinkRe    = regexp.MustCompile(`(!?)\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
)

func extractMarkdown(rel string, src []byte) Extraction {
	ex := Extraction{Language: "markdown", Doc: &DocInfo{}}
	lines := strings.Split(string(src), "\n")
	type headingState struct {
		level int
		line  int
		title string
	}
	var stack []headingState
	slugCounts := map[string]int{}
	inFence := false
	var fenceChar byte
	currentHeadingLine := 0
	for i, line := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if !inFence {
				inFence = true
				fenceChar = trimmed[0]
			} else if trimmed[0] == fenceChar {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if m := mdHeadingRe.FindStringSubmatch(trimmed); m != nil {
			level := len(m[1])
			title := strings.TrimSpace(m[2])
			for len(stack) > 0 && stack[len(stack)-1].level >= level {
				stack = stack[:len(stack)-1]
			}
			parentLine := 0
			pathParts := make([]string, 0, len(stack)+1)
			for _, st := range stack {
				pathParts = append(pathParts, st.title)
			}
			pathParts = append(pathParts, title)
			if len(stack) > 0 {
				parentLine = stack[len(stack)-1].line
			}
			slug := uniqueSlug(slugify(title), slugCounts)
			ex.Doc.Headings = append(ex.Doc.Headings, DocHeading{
				Title: title, Level: level, Line: lineNo, Slug: slug,
				ParentLine: parentLine, Path: pathParts,
			})
			stack = append(stack, headingState{level: level, line: lineNo, title: title})
			currentHeadingLine = lineNo
			continue
		}
		for _, m := range mdLinkRe.FindAllStringSubmatch(line, -1) {
			if m[1] == "!" {
				continue
			}
			target := strings.TrimSpace(m[3])
			target = strings.TrimPrefix(target, "<")
			target = strings.TrimSuffix(target, ">")
			if target == "" {
				continue
			}
			ex.Doc.Links = append(ex.Doc.Links, DocLink{
				Target: target, Text: strings.TrimSpace(m[2]), Line: lineNo, HeadingLine: currentHeadingLine,
			})
		}
	}

	// Build chunks: preamble plus one section per heading.
	firstHeadingLine := 0
	if len(ex.Doc.Headings) > 0 {
		firstHeadingLine = ex.Doc.Headings[0].Line
	}
	if firstHeadingLine == 0 {
		appendChunkLines(rel, "doc", ex.Language, "", "", nil, 1, lines, &ex.Doc.Chunks)
	} else {
		if firstHeadingLine > 1 {
			appendChunkLines(rel, "doc", ex.Language, "", "", nil, 1, lines[:firstHeadingLine-1], &ex.Doc.Chunks)
		}
		for i, h := range ex.Doc.Headings {
			start := h.Line
			end := len(lines)
			if i+1 < len(ex.Doc.Headings) {
				end = ex.Doc.Headings[i+1].Line - 1
			}
			if end < start {
				end = start
			}
			appendChunkLines(rel, "doc", ex.Language, "", h.Title, h.Path, start, lines[start-1:end], &ex.Doc.Chunks)
		}
	}
	return ex
}

func extractText(rel string, src []byte) Extraction {
	ex := Extraction{Language: "text", Doc: &DocInfo{}}
	lines := strings.Split(string(src), "\n")
	appendChunkLines(rel, "doc", ex.Language, "", "", nil, 1, lines, &ex.Doc.Chunks)
	return ex
}

func appendChunkLines(rel, kind, language, symbol, heading string, headingPath []string, startLine int, lines []string, out *[]DocChunk) {
	if len(lines) == 0 {
		return
	}
	// Trim blank-only preamble sections.
	allBlank := true
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			allBlank = false
			break
		}
	}
	if allBlank {
		return
	}
	flush := func(cur []string, lineStart, lineEnd int) {
		if len(cur) == 0 {
			return
		}
		text := strings.Join(cur, "\n")
		if strings.TrimSpace(text) == "" {
			return
		}
		*out = append(*out, DocChunk{
			ID:          fmt.Sprintf("%s#L%d-L%d", rel, lineStart, lineEnd),
			Path:        rel,
			Kind:        kind,
			Language:    language,
			Symbol:      symbol,
			Heading:     heading,
			HeadingPath: append([]string(nil), headingPath...),
			LineStart:   lineStart,
			LineEnd:     lineEnd,
			Text:        text,
		})
	}
	var cur []string
	curStart := startLine
	curSize := 0
	for i, line := range lines {
		lineNo := startLine + i
		addSize := len(line) + 1
		if len(cur) > 0 && curSize+addSize > maxChunkBytes {
			flush(cur, curStart, lineNo-1)
			cur = nil
			curSize = 0
			curStart = lineNo
		}
		if len(cur) == 0 {
			curStart = lineNo
		}
		cur = append(cur, line)
		curSize += addSize
	}
	if len(cur) > 0 {
		flush(cur, curStart, startLine+len(lines)-1)
	}
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(r)
			lastDash = false
		} else if r == '-' || unicode.IsSpace(r) {
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "section"
	}
	return out
}

func uniqueSlug(base string, counts map[string]int) string {
	counts[base]++
	if counts[base] == 1 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, counts[base])
}
