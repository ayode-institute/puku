// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"regexp"
	"strings"
)

var (
	pyDefRe      = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
	pyClassRe    = regexp.MustCompile(`^class\s+([A-Za-z_]\w*)\b`)
	jsFuncRe     = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(`)
	jsClassRe    = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?class\s+([A-Za-z_$][\w$]*)`)
	jsArrowRe    = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?(?:function\b|\([^)]*\)\s*=>|[A-Za-z_$][\w$]*\s*=>)`)
	jsMethodRe   = regexp.MustCompile(`^(?:async\s+)?(?:static\s+)?([A-Za-z_$][\w$]*)\s*\([^)]*\)\s*\{`)
	jsImportRe   = regexp.MustCompile(`(?m)(?:import\s+[^'"\n]*?\bfrom\s*|import\s*|require\s*\(\s*|import\s*\(\s*)['"]([^'"]+)['"]`)
	shFuncRe     = regexp.MustCompile(`^\s*(?:function\s+)?([A-Za-z_][\w-]*)\s*\(\s*\)\s*\{?`)
	shFuncWordRe = regexp.MustCompile(`^\s*function\s+([A-Za-z_][\w-]*)\b`)
	shSourceRe   = regexp.MustCompile(`^\s*(?:source|\.)\s+['"]?([^'"\s;]+)['"]?`)
	sqlDefRe     = regexp.MustCompile(`(?is)CREATE\s+(?:OR\s+REPLACE\s+)?(PROCEDURE|FUNCTION|TABLE|VIEW|TRIGGER)\s+(?:IF\s+NOT\s+EXISTS\s+)?([` + "`" + `"\w.$]+)`)
	sqlCallRe    = regexp.MustCompile(`(?i)\bCALL\s+([` + "`" + `"\w.$]+)`)
	sqlRefRe     = regexp.MustCompile(`(?i)\b(?:FROM|JOIN|UPDATE|INTO|TABLE)\s+([` + "`" + `"\w.$]+)`)
	gomodModule  = regexp.MustCompile(`(?m)^\s*module\s+(\S+)`)
	gomodReqLine = regexp.MustCompile(`(?m)^\s*require\s+(\S+)\s+(\S+)`)
	gomodReqBlk  = regexp.MustCompile(`(?ms)^\s*require\s*\((.*?)\)`)
	gomodReqItem = regexp.MustCompile(`(?m)^\s*(\S+)\s+(\S+)`)
	genericFunc  = regexp.MustCompile(`(?m)^\s*(?:local\s+|pub\s+|async\s+)?function\s+([A-Za-z_][\w.:-]*)\s*\(?`)
)

func countIndent(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' {
			n++
		} else if r == '\t' {
			n += 4
		} else {
			break
		}
	}
	return n
}

func extractPython(relPath string, src []byte) Extraction {
	ex := Extraction{Language: "python"}
	type scope struct {
		indent   int
		qual     string
		kind     string
		class    string
		receiver string
	}
	var stack []scope
	for i, raw := range strings.Split(string(src), "\n") {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := countIndent(line)
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if strings.HasPrefix(trimmed, "import ") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "import "))
			for _, part := range strings.Split(rest, ",") {
				p := strings.TrimSpace(part)
				if idx := strings.Index(p, " as "); idx >= 0 {
					ex.Imports = append(ex.Imports, RawImport{Path: strings.TrimSpace(p[:idx]), Alias: strings.TrimSpace(p[idx+4:]), Line: lineNo})
				} else if p != "" {
					ex.Imports = append(ex.Imports, RawImport{Path: p, Line: lineNo})
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, "from ") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "from "))
			if idx := strings.Index(rest, " import "); idx >= 0 {
				mod := strings.TrimSpace(rest[:idx])
				namesPart := strings.TrimSpace(rest[idx+8:])
				ri := RawImport{Path: mod, Line: lineNo}
				for _, n := range strings.Split(namesPart, ",") {
					n = strings.TrimSpace(n)
					if n == "" || n == "*" {
						continue
					}
					if ai := strings.Index(n, " as "); ai >= 0 {
						n = strings.TrimSpace(n[:ai])
					}
					ri.Names = append(ri.Names, n)
				}
				ex.Imports = append(ex.Imports, ri)
			}
			continue
		}
		if m := pyClassRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "class", Line: lineNo})
			stack = append(stack, scope{indent: indent, qual: name, kind: "class", class: name})
			continue
		}
		if m := pyDefRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			parentClass := ""
			parentQual := ""
			for j := len(stack) - 1; j >= 0; j-- {
				if stack[j].kind == "class" {
					parentClass = stack[j].class
					break
				}
				if stack[j].kind == "function" || stack[j].kind == "method" {
					parentQual = stack[j].qual
					break
				}
			}
			kind := "function"
			qual := name
			recv := ""
			if parentClass != "" && parentQual == "" {
				kind = "method"
				recv = parentClass
				qual = parentClass + "." + name
			} else if parentQual != "" {
				qual = parentQual + "." + name
			}
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: kind, Receiver: recv, Line: lineNo, Callable: true})
			stack = append(stack, scope{indent: indent, qual: qual, kind: kind, class: parentClass, receiver: recv})
			continue
		}
		enclosing := ""
		receiver := ""
		for j := len(stack) - 1; j >= 0; j-- {
			if stack[j].kind == "function" || stack[j].kind == "method" {
				enclosing = stack[j].qual
				receiver = stack[j].receiver
				break
			}
		}
		if enclosing != "" {
			scanCalls(line, lineNo, enclosing, receiver, "python", &ex)
		}
	}
	return ex
}

func extractJS(relPath string, src []byte) Extraction {
	ex := Extraction{Language: "javascript"}
	text := string(src)
	for _, m := range jsImportRe.FindAllStringSubmatchIndex(text, -1) {
		path := text[m[2]:m[3]]
		line := strings.Count(text[:m[0]], "\n") + 1
		ex.Imports = append(ex.Imports, RawImport{Path: path, Line: line})
	}
	braceDepth := 0
	currentClass := ""
	classDepth := -1
	currentFunc := ""
	funcDepth := -1
	for i, raw := range strings.Split(text, "\n") {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if m := jsClassRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "class", Line: lineNo})
			currentClass = name
			classDepth = braceDepth
		} else if m := jsFuncRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "function", Line: lineNo, Callable: true})
			currentFunc = name
			funcDepth = braceDepth
		} else if m := jsArrowRe.FindStringSubmatch(trimmed); m != nil {
			name := m[1]
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "function", Line: lineNo, Callable: true})
			currentFunc = name
			funcDepth = braceDepth
		} else if currentClass != "" {
			if m := jsMethodRe.FindStringSubmatch(trimmed); m != nil && !jsKeyword(m[1]) {
				name := m[1]
				ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "method", Receiver: currentClass, Line: lineNo, Callable: true})
				currentFunc = currentClass + "." + name
				funcDepth = braceDepth
			}
		}
		if !strings.HasPrefix(trimmed, "import ") && !strings.Contains(trimmed, "require(") {
			if currentFunc != "" {
				scanCalls(line, lineNo, currentFunc, currentClass, "javascript", &ex)
			}
		}
		braceDepth += countBraces(line)
		if currentClass != "" && braceDepth <= classDepth && !strings.Contains(trimmed, "class ") {
			currentClass = ""
			classDepth = -1
		}
		if currentFunc != "" && braceDepth <= funcDepth && !strings.Contains(trimmed, "=>") && !strings.Contains(trimmed, "function") {
			// Keep the function context for one-line functions only when the
			// declaration line itself opened no body; otherwise clear at close.
			if braceDepth <= funcDepth {
				currentFunc = ""
				funcDepth = -1
			}
		}
	}
	return ex
}

func countBraces(s string) int {
	n := 0
	inSingle, inDouble, inBack := false, false, false
	escaped := false
	for _, r := range s {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' && (inSingle || inDouble || inBack) {
			escaped = true
			continue
		}
		if !inDouble && !inBack && r == '\'' {
			inSingle = !inSingle
			continue
		}
		if !inSingle && !inBack && r == '"' {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && r == '`' {
			inBack = !inBack
			continue
		}
		if inSingle || inDouble || inBack {
			continue
		}
		switch r {
		case '{':
			n++
		case '}':
			n--
		}
	}
	return n
}

func extractShell(relPath string, src []byte) Extraction {
	ex := Extraction{Language: "shell"}
	currentFunc := ""
	braceDepth := 0
	funcDepth := -1
	for i, raw := range strings.Split(string(src), "\n") {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := shFuncWordRe.FindStringSubmatch(line); m != nil {
			name := m[1]
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "function", Line: lineNo, Callable: true})
			currentFunc = name
			funcDepth = braceDepth
		} else if m := shFuncRe.FindStringSubmatch(line); m != nil && !shKeyword(m[1]) && strings.Contains(line, "(") {
			name := m[1]
			ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "function", Line: lineNo, Callable: true})
			currentFunc = name
			funcDepth = braceDepth
		}
		if m := shSourceRe.FindStringSubmatch(line); m != nil {
			ex.Imports = append(ex.Imports, RawImport{Path: m[1], Line: lineNo})
		}
		if currentFunc != "" {
			scanShellCalls(line, lineNo, currentFunc, &ex)
		}
		braceDepth += countBraces(line)
		if currentFunc != "" && braceDepth <= funcDepth && !strings.Contains(line, "{") {
			currentFunc = ""
			funcDepth = -1
		}
	}
	return ex
}

func scanShellCalls(line string, lineNo int, enclosing string, ex *Extraction) {
	// Split on command separators and inspect the first command word.
	clean := stripShellComment(line)
	fields := strings.Fields(clean)
	if len(fields) == 0 {
		return
	}
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if strings.HasPrefix(f, "#") {
			break
		}
		word := strings.Trim(f, `"'()`)
		if word == "" {
			continue
		}
		if strings.Contains(word, "=") && !strings.HasPrefix(word, "-") {
			continue
		}
		if !shKeyword(word) && !strings.HasPrefix(word, "$") && isShellIdent(word) {
			ex.Calls = append(ex.Calls, RawCall{Name: word, Enclosing: enclosing, Line: lineNo})
		}
		// Only the command position after separators is considered; a simple
		// line scanner handles one command plus chained commands via separators.
		if !strings.ContainsAny(line, ";|&") {
			break
		}
	}
}

func stripShellComment(s string) string {
	inSingle, inDouble := false, false
	for i, r := range s {
		if r == '\'' && !inDouble {
			inSingle = !inSingle
		} else if r == '"' && !inSingle {
			inDouble = !inDouble
		} else if r == '#' && !inSingle && !inDouble {
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return s[:i]
			}
		}
	}
	return s
}

func isShellIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return false
	}
	return true
}

func extractSQL(relPath string, src []byte) Extraction {
	ex := Extraction{Language: "sql"}
	text := string(src)
	for _, m := range sqlDefRe.FindAllStringSubmatchIndex(text, -1) {
		kind := strings.ToLower(text[m[2]:m[3]])
		name := trimSQLName(text[m[4]:m[5]])
		line := strings.Count(text[:m[0]], "\n") + 1
		declKind := "sql_" + kind
		callable := kind == "procedure" || kind == "function"
		ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: declKind, Line: line, Callable: callable})
	}
	for _, m := range sqlCallRe.FindAllStringSubmatchIndex(text, -1) {
		name := trimSQLName(text[m[2]:m[3]])
		line := strings.Count(text[:m[0]], "\n") + 1
		ex.Calls = append(ex.Calls, RawCall{Name: name, Line: line})
	}
	for _, m := range sqlRefRe.FindAllStringSubmatchIndex(text, -1) {
		name := trimSQLName(text[m[2]:m[3]])
		if name == "" || sqlKeyword(name) {
			continue
		}
		line := strings.Count(text[:m[0]], "\n") + 1
		ex.Refs = append(ex.Refs, RawRef{Name: name, Line: line})
	}
	return ex
}

func extractGoMod(relPath string, src []byte) Extraction {
	ex := Extraction{Language: "gomod"}
	text := string(src)
	if m := gomodModule.FindStringSubmatch(text); m != nil {
		ex.Package = m[1]
		ex.Decls = append(ex.Decls, RawDecl{Name: m[1], Kind: "module", Line: 1})
	}
	for _, m := range gomodReqLine.FindAllStringSubmatchIndex(text, -1) {
		path := text[m[2]:m[3]]
		line := strings.Count(text[:m[0]], "\n") + 1
		ex.Imports = append(ex.Imports, RawImport{Path: path, Line: line})
	}
	for _, bm := range gomodReqBlk.FindAllStringSubmatchIndex(text, -1) {
		blockStart := bm[2]
		block := text[bm[2]:bm[3]]
		baseLine := strings.Count(text[:bm[0]], "\n") + 1
		for _, im := range gomodReqItem.FindAllStringSubmatchIndex(block, -1) {
			path := block[im[2]:im[3]]
			line := baseLine + strings.Count(block[:im[0]], "\n")
			_ = blockStart
			ex.Imports = append(ex.Imports, RawImport{Path: path, Line: line})
		}
	}
	return ex
}

func extractGeneric(relPath string, src []byte, language string) Extraction {
	ex := Extraction{Language: language}
	text := string(src)
	for _, m := range genericFunc.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		if idx := strings.LastIndexAny(name, ".:"); idx >= 0 {
			name = name[idx+1:]
		}
		line := strings.Count(text[:m[0]], "\n") + 1
		ex.Decls = append(ex.Decls, RawDecl{Name: name, Kind: "function", Line: line, Callable: true})
	}
	for i, raw := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "function ") || strings.Contains(trimmed, "function ") {
			continue
		}
		scanCalls(raw, i+1, "", "", language, &ex)
	}
	return ex
}

func scanCalls(line string, lineNo int, enclosing, receiverClass, language string, ex *Extraction) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "def ") || strings.HasPrefix(trimmed, "async def ") || strings.HasPrefix(trimmed, "class ") ||
		strings.HasPrefix(trimmed, "function ") || strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "from ") {
		return
	}
	i := 0
	for i < len(line) {
		c := line[i]
		if c == '"' || c == '\'' || c == '`' {
			quote := c
			i++
			for i < len(line) {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if line[i] == quote {
					i++
					break
				}
				i++
			}
			continue
		}
		if (language == "python" && c == '#') || (language != "python" && c == '/' && i+1 < len(line) && line[i+1] == '/') {
			break
		}
		if !isIdentStart(c) {
			i++
			continue
		}
		start := i
		for i < len(line) && isIdentPart(line[i]) {
			i++
		}
		parts := []string{line[start:i]}
		for i < len(line) {
			j := i
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j < len(line) && line[j] == '.' {
				j++
				for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				if j < len(line) && isIdentStart(line[j]) {
					s2 := j
					for j < len(line) && isIdentPart(line[j]) {
						j++
					}
					parts = append(parts, line[s2:j])
					i = j
					continue
				}
			}
			break
		}
		j := i
		for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
			j++
		}
		if j >= len(line) || line[j] != '(' {
			continue
		}
		name := parts[len(parts)-1]
		if callKeyword(name) || (len(parts) == 1 && callKeyword(parts[0])) {
			continue
		}
		rc := RawCall{Name: name, Enclosing: enclosing, Line: lineNo}
		if len(parts) > 1 {
			recv := strings.Join(parts[:len(parts)-1], ".")
			if (recv == "self" || recv == "this" || recv == "cls") && receiverClass != "" {
				rc.ReceiverType = receiverClass
			} else {
				rc.Receiver = recv
			}
		}
		ex.Calls = append(ex.Calls, rc)
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '-'
}

func callKeyword(s string) bool {
	switch s {
	case "if", "for", "while", "switch", "catch", "return", "func", "function", "def", "class", "elif", "else", "with", "assert", "raise", "import", "from", "new", "typeof", "sizeof", "delete", "in", "not", "and", "or", "is", "print", "len", "range", "make", "append", "copy", "panic", "recover", "defer", "go", "select", "case", "default", "struct", "interface", "map", "chan", "var", "const", "let", "await", "async", "yield", "lambda", "then", "require", "super", "this", "self", "cls":
		return true
	}
	return false
}

func jsKeyword(s string) bool {
	switch s {
	case "if", "for", "while", "switch", "catch", "return", "function", "class", "else", "try", "do", "new":
		return true
	}
	return false
}

func shKeyword(s string) bool {
	switch s {
	case "if", "then", "elif", "else", "fi", "for", "while", "until", "do", "done", "case", "esac", "in", "function", "return", "local", "export", "readonly", "declare", "set", "unset", "source", ".", "true", "false", "echo", "printf", "cd", "test", "[", "[[", "exit", "trap", "shift", "read", "eval", "exec", "command", "type", "hash", "wait", "kill", "sleep", "mkdir", "rm", "cp", "mv", "ln", "chmod", "chown", "sed", "awk", "grep", "find", "cat", "head", "tail", "sort", "cut", "tr", "wc", "basename", "dirname", "date", "pwd", "env", "sudo", "git", "go", "python", "python3", "node", "npm", "npx", "make", "bash", "sh":
		return true
	}
	return false
}

func sqlKeyword(s string) bool {
	switch strings.ToUpper(s) {
	case "SELECT", "WHERE", "VALUES", "SET", "ON", "AS", "AND", "OR", "NOT", "NULL", "IF", "EXISTS", "DUAL":
		return true
	}
	return false
}
