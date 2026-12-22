// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/ayode-institute/puku/internal/graph"
)

type resolver struct {
	root       string
	modulePath string
	files      map[string]FileEntry

	nodes    map[string]graph.Node
	edges    []graph.Edge
	edgeSeen map[string]bool
	warnings []string

	// Go package/symbol indexes.
	pkgFiles          map[string][]string                     // package key -> files
	pkgNames          map[string]string                       // package key -> package name
	filePkgKey        map[string]string                       // file -> package key
	fileImportMap     map[string]map[string]string            // file -> alias -> target package key or ext node
	pkgDecls          map[string]map[string][]string          // package key -> lower name -> node IDs
	methodsByType     map[string]map[string]map[string]string // package key -> lower recv -> lower method -> ID
	typeByPkg         map[string]map[string]string            // package key -> lower type -> ID
	declByFileQual    map[string]map[string]string            // file -> qual -> ID
	fileDeclByName    map[string]map[string][]string          // file -> lower name -> IDs
	globalByName      map[string][]string                     // lower name -> IDs
	fileImports       map[string][]string                     // file -> target files
	importAliasToFile map[string]map[string]string            // file -> alias -> target file
	moduleNode        map[string]string                       // module path -> node ID
	headingBySlug     map[string]map[string]string            // file -> slug -> heading node ID
}

func newResolver(root, modulePath string, files map[string]FileEntry) *resolver {
	return &resolver{
		root:              root,
		modulePath:        modulePath,
		files:             files,
		nodes:             map[string]graph.Node{},
		edgeSeen:          map[string]bool{},
		pkgFiles:          map[string][]string{},
		pkgNames:          map[string]string{},
		filePkgKey:        map[string]string{},
		fileImportMap:     map[string]map[string]string{},
		pkgDecls:          map[string]map[string][]string{},
		methodsByType:     map[string]map[string]map[string]string{},
		typeByPkg:         map[string]map[string]string{},
		declByFileQual:    map[string]map[string]string{},
		fileDeclByName:    map[string]map[string][]string{},
		globalByName:      map[string][]string{},
		fileImports:       map[string][]string{},
		importAliasToFile: map[string]map[string]string{},
		moduleNode:        map[string]string{},
		headingBySlug:     map[string]map[string]string{},
	}
}

func (r *resolver) addNode(n graph.Node) string {
	if _, ok := r.nodes[n.ID]; !ok {
		r.nodes[n.ID] = n
	}
	return n.ID
}

func (r *resolver) addEdge(e graph.Edge) {
	if e.Source == "" || e.Target == "" || e.Source == e.Target {
		return
	}
	if e.Confidence == "" {
		e.Confidence = "EXTRACTED"
	}
	key := fmt.Sprintf("%s|%s|%s|%s|%d", e.Source, e.Target, e.Relation, e.File, e.Line)
	if r.edgeSeen[key] {
		return
	}
	r.edgeSeen[key] = true
	r.edges = append(r.edges, e)
}

func resolveGraph(root, modulePath string, files map[string]FileEntry) graph.Graph {
	r := newResolver(root, modulePath, files)
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	// 1. File nodes and Go package metadata.
	for _, rel := range paths {
		ex := files[rel].Extraction
		fileID := "file:" + rel
		r.addNode(graph.Node{ID: fileID, Label: rel, Kind: "file", File: rel, Language: ex.Language})
		if ex.Language == "go" {
			dir := path.Dir(rel)
			if dir == "." {
				dir = ""
			}
			pkgKey := r.modulePath
			if dir != "" {
				if pkgKey != "" {
					pkgKey = pkgKey + "/" + dir
				} else {
					pkgKey = dir
				}
			}
			if pkgKey == "" {
				pkgKey = "package:" + ex.Package
			}
			r.filePkgKey[rel] = pkgKey
			r.pkgFiles[pkgKey] = append(r.pkgFiles[pkgKey], rel)
			if ex.Package != "" {
				r.pkgNames[pkgKey] = ex.Package
			}
		}
	}

	// 2. Package nodes and declaration nodes.
	for _, rel := range paths {
		ex := files[rel].Extraction
		fileID := "file:" + rel
		if ex.Language == "go" {
			pkgKey := r.filePkgKey[rel]
			pkgLabel := pkgKey
			if name := r.pkgNames[pkgKey]; name != "" && r.modulePath == "" {
				pkgLabel = name
			}
			pkgID := "pkg:" + pkgKey
			r.addNode(graph.Node{ID: pkgID, Label: pkgLabel, Kind: "package", Package: pkgKey, Language: "go"})
			r.addEdge(graph.Edge{Source: pkgID, Target: fileID, Relation: "contains", File: rel})
		}
		if ex.Language == "gomod" && ex.Package != "" {
			modID := r.ensureModuleNode(ex.Package)
			r.addEdge(graph.Edge{Source: fileID, Target: modID, Relation: "defines", File: rel, Line: 1})
		}
		if ex.Doc != nil && len(ex.Doc.Headings) > 0 {
			lineToID := map[int]string{}
			if r.headingBySlug[rel] == nil {
				r.headingBySlug[rel] = map[string]string{}
			}
			for _, h := range ex.Doc.Headings {
				hid := fmt.Sprintf("heading:%s#L%d", rel, h.Line)
				r.addNode(graph.Node{
					ID: hid, Label: h.Title, Kind: "heading", File: rel, Line: h.Line,
					Language: ex.Language, Level: h.Level,
				})
				r.addEdge(graph.Edge{Source: fileID, Target: hid, Relation: "contains", File: rel, Line: h.Line})
				lineToID[h.Line] = hid
				if h.Slug != "" {
					r.headingBySlug[rel][h.Slug] = hid
				}
			}
			for _, h := range ex.Doc.Headings {
				if h.ParentLine > 0 {
					if pid := lineToID[h.ParentLine]; pid != "" {
						hid := lineToID[h.Line]
						if hid != "" {
							r.addEdge(graph.Edge{Source: pid, Target: hid, Relation: "contains", File: rel, Line: h.Line})
						}
					}
				}
			}
		}
		for _, decl := range ex.Decls {
			if decl.Name == "" {
				continue
			}
			qual := decl.Name
			if decl.Receiver != "" {
				qual = decl.Receiver + "." + decl.Name
			}
			id := rel + "#" + qual
			if _, exists := r.nodes[id]; exists {
				id = fmt.Sprintf("%s@%d", id, decl.Line)
			}
			label := qual
			kind := decl.Kind
			node := graph.Node{
				ID: id, Label: label, Kind: kind, File: rel, Line: decl.Line,
				Package: ex.Package, Language: ex.Language, Callable: decl.Callable,
			}
			r.addNode(node)
			r.addEdge(graph.Edge{Source: fileID, Target: id, Relation: "defines", File: rel, Line: decl.Line})
			if r.declByFileQual[rel] == nil {
				r.declByFileQual[rel] = map[string]string{}
			}
			r.declByFileQual[rel][qual] = id
			lowerName := strings.ToLower(decl.Name)
			if r.fileDeclByName[rel] == nil {
				r.fileDeclByName[rel] = map[string][]string{}
			}
			r.fileDeclByName[rel][lowerName] = append(r.fileDeclByName[rel][lowerName], id)
			r.globalByName[lowerName] = append(r.globalByName[lowerName], id)
			if ex.Language == "go" {
				pkgKey := r.filePkgKey[rel]
				if decl.Kind == "method" {
					if r.methodsByType[pkgKey] == nil {
						r.methodsByType[pkgKey] = map[string]map[string]string{}
					}
					lr := strings.ToLower(decl.Receiver)
					if r.methodsByType[pkgKey][lr] == nil {
						r.methodsByType[pkgKey][lr] = map[string]string{}
					}
					r.methodsByType[pkgKey][lr][lowerName] = id
				} else {
					if r.pkgDecls[pkgKey] == nil {
						r.pkgDecls[pkgKey] = map[string][]string{}
					}
					r.pkgDecls[pkgKey][lowerName] = append(r.pkgDecls[pkgKey][lowerName], id)
					if decl.Kind == "type" || decl.Kind == "struct" || decl.Kind == "interface" {
						if r.typeByPkg[pkgKey] == nil {
							r.typeByPkg[pkgKey] = map[string]string{}
						}
						r.typeByPkg[pkgKey][lowerName] = id
					}
				}
			}
		}
	}

	// 3. Imports and module dependencies.
	for _, rel := range paths {
		ex := files[rel].Extraction
		fileID := "file:" + rel
		if ex.Language == "go" {
			if r.fileImportMap[rel] == nil {
				r.fileImportMap[rel] = map[string]string{}
			}
			for _, imp := range ex.Imports {
				targetID := ""
				if _, internal := r.pkgNames[imp.Path]; internal {
					targetID = "pkg:" + imp.Path
				} else if _, internal := r.pkgFiles[imp.Path]; internal {
					targetID = "pkg:" + imp.Path
				} else {
					targetID = r.ensureExternalNode("go", imp.Path)
				}
				r.addEdge(graph.Edge{Source: fileID, Target: targetID, Relation: "imports", File: rel, Line: imp.Line})
				alias := imp.Alias
				if alias == "" {
					if name := r.pkgNames[imp.Path]; name != "" {
						alias = name
					} else {
						alias = path.Base(imp.Path)
					}
				}
				if alias != "_" && alias != "." && alias != "" {
					if strings.HasPrefix(imp.Path, "pkg:") {
						r.fileImportMap[rel][alias] = imp.Path
					} else if _, internal := r.pkgFiles[imp.Path]; internal {
						r.fileImportMap[rel][alias] = imp.Path
					} else if _, internal := r.pkgNames[imp.Path]; internal {
						r.fileImportMap[rel][alias] = imp.Path
					} else {
						r.fileImportMap[rel][alias] = targetID
					}
				}
			}
			continue
		}
		if ex.Language == "gomod" {
			source := fileID
			if ex.Package != "" {
				source = r.ensureModuleNode(ex.Package)
			}
			for _, imp := range ex.Imports {
				target := r.ensureModuleNode(imp.Path)
				r.addEdge(graph.Edge{Source: source, Target: target, Relation: "depends_on", File: rel, Line: imp.Line})
			}
			continue
		}
		if r.importAliasToFile[rel] == nil {
			r.importAliasToFile[rel] = map[string]string{}
		}
		for _, imp := range ex.Imports {
			targetRel, external := r.resolveImportFile(rel, ex.Language, imp.Path)
			if targetRel != "" {
				r.addEdge(graph.Edge{Source: fileID, Target: "file:" + targetRel, Relation: "imports", File: rel, Line: imp.Line})
				r.fileImports[rel] = append(r.fileImports[rel], targetRel)
				alias := imp.Alias
				if alias == "" {
					if ex.Language == "python" {
						alias = strings.TrimLeft(imp.Path, ".")
						if idx := strings.LastIndex(alias, "."); idx >= 0 {
							alias = alias[idx+1:]
						}
					} else {
						alias = strings.TrimSuffix(path.Base(imp.Path), path.Ext(imp.Path))
					}
				}
				if alias != "" && alias != "*" {
					r.importAliasToFile[rel][alias] = targetRel
				}
			} else if external != "" {
				extID := r.ensureExternalNode(ex.Language, external)
				r.addEdge(graph.Edge{Source: fileID, Target: extID, Relation: "imports", File: rel, Line: imp.Line})
			}
		}
	}

	// 3b. Document links between files and headings.
	for _, rel := range paths {
		ex := files[rel].Extraction
		if ex.Doc == nil {
			continue
		}
		fileID := "file:" + rel
		for _, link := range ex.Doc.Links {
			targetID := r.resolveDocLink(rel, link.Target)
			if targetID != "" {
				r.addEdge(graph.Edge{Source: fileID, Target: targetID, Relation: "links", File: rel, Line: link.Line})
			}
		}
	}

	// 4. Method edges from owner types/classes to methods.
	for _, rel := range paths {
		ex := files[rel].Extraction
		for _, decl := range ex.Decls {
			if decl.Kind != "method" || decl.Receiver == "" {
				continue
			}
			methodID := r.declByFileQual[rel][decl.Receiver+"."+decl.Name]
			if methodID == "" {
				continue
			}
			var ownerID string
			if ex.Language == "go" {
				pkgKey := r.filePkgKey[rel]
				if r.typeByPkg[pkgKey] != nil {
					ownerID = r.typeByPkg[pkgKey][strings.ToLower(decl.Receiver)]
				}
			} else {
				ownerID = r.declByFileQual[rel][decl.Receiver]
			}
			if ownerID != "" {
				r.addEdge(graph.Edge{Source: ownerID, Target: methodID, Relation: "method", File: rel, Line: decl.Line})
			}
		}
	}

	// 5. Calls and references.
	for _, rel := range paths {
		ex := files[rel].Extraction
		for _, call := range ex.Calls {
			source := r.sourceFor(rel, call.Enclosing)
			if source == "" {
				continue
			}
			targets := r.resolveCall(rel, ex.Language, call)
			for _, target := range targets {
				if target == source {
					continue
				}
				relation := "calls"
				if node, ok := r.nodes[target]; ok && !node.Callable {
					relation = "references"
				}
				r.addEdge(graph.Edge{Source: source, Target: target, Relation: relation, File: rel, Line: call.Line})
			}
		}
		for _, ref := range ex.Refs {
			source := r.sourceFor(rel, ref.Enclosing)
			if source == "" {
				continue
			}
			targets := r.resolveRef(rel, ex.Language, ref)
			for _, target := range targets {
				if target == source {
					continue
				}
				r.addEdge(graph.Edge{Source: source, Target: target, Relation: "references", File: rel, Line: ref.Line})
			}
		}
	}

	nodes := make([]graph.Node, 0, len(r.nodes))
	for _, n := range r.nodes {
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	edges := r.edges
	sort.Slice(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Relation != b.Relation {
			return a.Relation < b.Relation
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return graph.Graph{Nodes: nodes, Edges: edges}
}

func (r *resolver) resolveDocLink(rel, raw string) string {
	target := strings.TrimSpace(raw)
	if target == "" {
		return ""
	}
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "tel:") || strings.HasPrefix(lower, "//") {
		return ""
	}
	anchor := ""
	if idx := strings.Index(target, "#"); idx >= 0 {
		anchor = target[idx+1:]
		target = target[:idx]
	}
	if idx := strings.Index(target, "?"); idx >= 0 {
		target = target[:idx]
	}
	if unescaped, err := url.PathUnescape(target); err == nil {
		target = unescaped
	}
	if unescaped, err := url.PathUnescape(anchor); err == nil {
		anchor = unescaped
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	targetRel := ""
	if target == "" {
		targetRel = rel
	} else {
		var candidate string
		if strings.HasPrefix(target, "/") {
			candidate = path.Clean(strings.TrimPrefix(target, "/"))
		} else {
			candidate = path.Clean(path.Join(dir, target))
		}
		if _, ok := r.files[candidate]; ok {
			targetRel = candidate
		} else if _, ok := r.files[path.Join(candidate, "README.md")]; ok {
			targetRel = path.Join(candidate, "README.md")
		} else if _, ok := r.files[path.Join(candidate, "index.md")]; ok {
			targetRel = path.Join(candidate, "index.md")
		} else if strings.HasSuffix(target, "/") {
			if _, ok := r.files[path.Join(candidate, "README.md")]; ok {
				targetRel = path.Join(candidate, "README.md")
			}
		}
	}
	if targetRel == "" {
		return ""
	}
	if anchor != "" {
		if m := r.headingBySlug[targetRel]; m != nil {
			if id := m[strings.ToLower(anchor)]; id != "" {
				return id
			}
			if id := m[slugify(anchor)]; id != "" {
				return id
			}
		}
	}
	return "file:" + targetRel
}

func (r *resolver) ensureExternalNode(lang, name string) string {
	id := "ext:" + lang + ":" + name
	r.addNode(graph.Node{ID: id, Label: name, Kind: "external", Language: lang})
	return id
}

func (r *resolver) ensureModuleNode(module string) string {
	if id, ok := r.moduleNode[module]; ok {
		return id
	}
	id := "module:" + module
	r.moduleNode[module] = id
	r.addNode(graph.Node{ID: id, Label: module, Kind: "module", Package: module})
	return id
}

func (r *resolver) sourceFor(rel, enclosing string) string {
	if enclosing != "" {
		if id := r.declByFileQual[rel][enclosing]; id != "" {
			return id
		}
	}
	if _, ok := r.files[rel]; ok {
		return "file:" + rel
	}
	return ""
}

func (r *resolver) resolveImportFile(rel, lang, spec string) (targetRel, external string) {
	if spec == "" {
		return "", ""
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	try := func(candidate string) string {
		candidate = path.Clean(candidate)
		if candidate == "." || strings.HasPrefix(candidate, "../") || strings.HasPrefix(candidate, "/") {
			return ""
		}
		if _, ok := r.files[candidate]; ok {
			return candidate
		}
		return ""
	}
	switch lang {
	case "python":
		if strings.HasPrefix(spec, ".") {
			dots := 0
			for dots < len(spec) && spec[dots] == '.' {
				dots++
			}
			base := dir
			for i := 1; i < dots; i++ {
				base = path.Dir(base)
				if base == "." {
					base = ""
				}
			}
			rest := strings.ReplaceAll(spec[dots:], ".", "/")
			cand := path.Join(base, rest)
			for _, c := range []string{cand + ".py", path.Join(cand, "__init__.py")} {
				if t := try(c); t != "" {
					return t, ""
				}
			}
			return "", ""
		}
		cand := strings.ReplaceAll(spec, ".", "/")
		for _, c := range []string{cand + ".py", path.Join(cand, "__init__.py")} {
			if t := try(c); t != "" {
				return t, ""
			}
		}
		return "", spec
	case "javascript", "typescript":
		if strings.HasPrefix(spec, ".") {
			base := path.Join(dir, spec)
			for _, suffix := range []string{"", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", "/index.js", "/index.mjs", "/index.cjs", "/index.ts", "/index.tsx"} {
				if t := try(base + suffix); t != "" {
					return t, ""
				}
			}
			return "", ""
		}
		return "", spec
	case "shell":
		base := spec
		if !strings.HasPrefix(base, "/") {
			base = path.Join(dir, base)
		}
		if t := try(base); t != "" {
			return t, ""
		}
		return "", ""
	}
	return "", ""
}

func (r *resolver) resolveCall(rel, lang string, call RawCall) []string {
	switch lang {
	case "go":
		return r.resolveGoCall(rel, call)
	case "sql":
		return r.resolveGlobalSQL(call.Name)
	default:
		return r.resolveGenericCall(rel, lang, call)
	}
}

func (r *resolver) resolveRef(rel, lang string, ref RawRef) []string {
	switch lang {
	case "go":
		return r.resolveGoRef(rel, ref)
	case "sql":
		return r.resolveGlobalSQL(ref.Name)
	default:
		return r.resolveGenericRef(rel, lang, ref)
	}
}

func (r *resolver) resolveGoCall(rel string, call RawCall) []string {
	pkgKey := r.filePkgKey[rel]
	if call.ReceiverType != "" {
		return r.resolveGoReceiverType(rel, pkgKey, call.ReceiverType, call.Name)
	}
	if call.Receiver != "" {
		if targetPkg, ok := r.fileImportMap[rel][call.Receiver]; ok {
			if strings.HasPrefix(targetPkg, "pkg:") {
				targetPkg = strings.TrimPrefix(targetPkg, "pkg:")
			}
			if ids := r.pkgDecls[targetPkg][strings.ToLower(call.Name)]; len(ids) > 0 {
				return ids
			}
			if methods := r.methodsByType[targetPkg]; methods != nil {
				var out []string
				for _, byName := range methods {
					if id, ok := byName[strings.ToLower(call.Name)]; ok {
						out = append(out, id)
					}
				}
				return out
			}
			return nil
		}
		// Receiver is a local variable with unknown type. Prefer a unique
		// method with this name in the same package, then a unique global match.
		if ids := r.uniqueMethodInPackage(pkgKey, call.Name); len(ids) > 0 {
			return ids
		}
		if ids := r.uniqueGlobal(call.Name); len(ids) > 0 {
			return ids
		}
		return nil
	}
	lower := strings.ToLower(call.Name)
	if ids := r.pkgDecls[pkgKey][lower]; len(ids) > 0 {
		return ids
	}
	if ids := r.fileDeclByName[rel][lower]; len(ids) > 0 {
		return ids
	}
	return nil
}

func (r *resolver) resolveGoRef(rel string, ref RawRef) []string {
	pkgKey := r.filePkgKey[rel]
	if ref.ReceiverType != "" {
		return r.resolveGoReceiverType(rel, pkgKey, ref.ReceiverType, ref.Name)
	}
	if ref.Receiver != "" {
		if targetPkg, ok := r.fileImportMap[rel][ref.Receiver]; ok {
			if strings.HasPrefix(targetPkg, "pkg:") {
				targetPkg = strings.TrimPrefix(targetPkg, "pkg:")
			}
			if ids := r.pkgDecls[targetPkg][strings.ToLower(ref.Name)]; len(ids) > 0 {
				return ids
			}
		}
		return nil
	}
	lower := strings.ToLower(ref.Name)
	if ids := r.pkgDecls[pkgKey][lower]; len(ids) > 0 {
		return ids
	}
	return nil
}

func (r *resolver) resolveGoReceiverType(rel, pkgKey, typeName, name string) []string {
	lowerName := strings.ToLower(name)
	if idx := strings.LastIndex(typeName, "."); idx >= 0 {
		alias := typeName[:idx]
		typePart := typeName[idx+1:]
		if targetPkg, ok := r.fileImportMap[rel][alias]; ok {
			if strings.HasPrefix(targetPkg, "pkg:") {
				targetPkg = strings.TrimPrefix(targetPkg, "pkg:")
			}
			if r.methodsByType[targetPkg] != nil {
				if id, ok := r.methodsByType[targetPkg][strings.ToLower(typePart)][lowerName]; ok {
					return []string{id}
				}
			}
			if ids := r.pkgDecls[targetPkg][lowerName]; len(ids) > 0 {
				return ids
			}
		}
		typeName = typePart
	}
	if r.methodsByType[pkgKey] != nil {
		if id, ok := r.methodsByType[pkgKey][strings.ToLower(typeName)][lowerName]; ok {
			return []string{id}
		}
	}
	return nil
}

func (r *resolver) uniqueMethodInPackage(pkgKey, name string) []string {
	methods := r.methodsByType[pkgKey]
	if methods == nil {
		return nil
	}
	var out []string
	lower := strings.ToLower(name)
	for _, byName := range methods {
		if id, ok := byName[lower]; ok {
			out = append(out, id)
		}
	}
	if len(out) == 1 {
		return out
	}
	return nil
}

func (r *resolver) uniqueGlobal(name string) []string {
	ids := r.globalByName[strings.ToLower(name)]
	if len(ids) == 1 {
		return ids
	}
	return nil
}

func (r *resolver) resolveGlobalSQL(name string) []string {
	base := strings.ToLower(sqlBaseName(name))
	ids := r.globalByName[base]
	if len(ids) == 0 {
		ids = r.globalByName[strings.ToLower(name)]
	}
	return ids
}

func sqlBaseName(name string) string {
	name = trimSQLName(name)
	if idx := strings.LastIndex(name, "."); idx >= 0 {
		name = name[idx+1:]
	}
	return name
}

func (r *resolver) resolveGenericCall(rel, lang string, call RawCall) []string {
	lower := strings.ToLower(call.Name)
	if call.ReceiverType != "" {
		qual := strings.ToLower(call.ReceiverType + "." + call.Name)
		if id := r.declByFileQual[rel][call.ReceiverType+"."+call.Name]; id != "" {
			return []string{id}
		}
		_ = qual
	}
	if call.Receiver != "" {
		if targetRel, ok := r.importAliasToFile[rel][call.Receiver]; ok {
			if ids := r.fileDeclByName[targetRel][lower]; len(ids) > 0 {
				return ids
			}
		}
		if ids := r.methodByName(rel, call.Name); len(ids) > 0 {
			return ids
		}
		if ids := r.uniqueGlobal(call.Name); len(ids) > 0 {
			return ids
		}
		return nil
	}
	if ids := r.fileDeclByName[rel][lower]; len(ids) > 0 {
		return ids
	}
	for _, targetRel := range r.fileImports[rel] {
		if ids := r.fileDeclByName[targetRel][lower]; len(ids) > 0 {
			return ids
		}
	}
	return r.uniqueGlobal(call.Name)
}

func (r *resolver) resolveGenericRef(rel, lang string, ref RawRef) []string {
	lower := strings.ToLower(ref.Name)
	if ref.ReceiverType != "" {
		if id := r.declByFileQual[rel][ref.ReceiverType+"."+ref.Name]; id != "" {
			return []string{id}
		}
	}
	if ref.Receiver != "" {
		if targetRel, ok := r.importAliasToFile[rel][ref.Receiver]; ok {
			if ids := r.fileDeclByName[targetRel][lower]; len(ids) > 0 {
				return ids
			}
		}
		return nil
	}
	if ids := r.fileDeclByName[rel][lower]; len(ids) > 0 {
		return ids
	}
	return r.uniqueGlobal(ref.Name)
}

func (r *resolver) methodByName(rel, name string) []string {
	lower := strings.ToLower(name)
	var out []string
	for _, id := range r.fileDeclByName[rel][lower] {
		if n, ok := r.nodes[id]; ok && n.Kind == "method" {
			out = append(out, id)
		}
	}
	if len(out) > 0 {
		return out
	}
	return nil
}
