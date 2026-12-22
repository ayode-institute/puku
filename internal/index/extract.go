// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

func extractGo(relPath string, src []byte) (Extraction, error) {
	ex := Extraction{Language: "go"}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, src, parser.SkipObjectResolution)
	if err != nil {
		return ex, err
	}
	ex.Package = file.Name.Name

	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		ri := RawImport{Path: p, Line: fset.Position(imp.Pos()).Line}
		if imp.Name != nil {
			ri.Alias = imp.Name.Name
		}
		ex.Imports = append(ex.Imports, ri)
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			recv := receiverTypeName(d.Recv)
			kind := "function"
			qual := name
			if recv != "" {
				kind = "method"
				qual = recv + "." + name
			}
			ex.Decls = append(ex.Decls, RawDecl{
				Name: name, Kind: kind, Receiver: recv,
				Line: fset.Position(d.Pos()).Line, Callable: true,
			})
			collectTypeRefs(fset, d.Type, qual, &ex)
			if d.Body != nil {
				localTypes := map[string]string{}
				localNames := map[string]bool{}
				if recv != "" {
					if rv := receiverVarName(d.Recv); rv != "" {
						localTypes[rv] = recv
						localNames[rv] = true
					}
				}
				collectFieldListNames(d.Type.Params, localTypes, localNames)
				collectFieldListNames(d.Type.Results, localTypes, localNames)
				collectLocalTypesAndNames(d.Body, localTypes, localNames)
				collectGoBody(fset, d.Body, qual, localTypes, localNames, &ex)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					kind := "type"
					switch s.Type.(type) {
					case *ast.InterfaceType:
						kind = "interface"
					case *ast.StructType:
						kind = "struct"
					}
					ex.Decls = append(ex.Decls, RawDecl{
						Name: s.Name.Name, Kind: kind,
						Line: fset.Position(s.Pos()).Line,
					})
					collectTypeRefs(fset, s.Type, s.Name.Name, &ex)
				case *ast.ValueSpec:
					kind := "variable"
					if d.Tok == token.CONST {
						kind = "const"
					}
					for _, n := range s.Names {
						if n.Name == "_" {
							continue
						}
						ex.Decls = append(ex.Decls, RawDecl{
							Name: n.Name, Kind: kind,
							Line: fset.Position(n.Pos()).Line,
						})
					}
					if s.Type != nil {
						collectTypeRefs(fset, s.Type, "", &ex)
					}
					for _, v := range s.Values {
						collectGoExprRefs(fset, v, "", nil, nil, &ex)
					}
				}
			}
		}
	}
	return ex, nil
}

func receiverTypeName(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	t := fl.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.ParenExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			return x.Sel.Name
		default:
			return ""
		}
	}
}

func receiverVarName(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 || len(fl.List[0].Names) == 0 {
		return ""
	}
	return fl.List[0].Names[0].Name
}

func typeNameFromExpr(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return typeNameFromExpr(x.X)
	case *ast.ParenExpr:
		return typeNameFromExpr(x.X)
	case *ast.IndexExpr:
		return typeNameFromExpr(x.X)
	case *ast.IndexListExpr:
		return typeNameFromExpr(x.X)
	case *ast.SelectorExpr:
		if base := typeNameFromExpr(x.X); base != "" {
			return base + "." + x.Sel.Name
		}
		return x.Sel.Name
	case *ast.ArrayType:
		return typeNameFromExpr(x.Elt)
	default:
		return ""
	}
}

func collectFieldListNames(fl *ast.FieldList, types map[string]string, names map[string]bool) {
	if fl == nil {
		return
	}
	for _, field := range fl.List {
		tn := typeNameFromExpr(field.Type)
		for _, n := range field.Names {
			if n.Name == "_" {
				continue
			}
			names[n.Name] = true
			if tn != "" {
				types[n.Name] = tn
			}
		}
	}
}

func collectLocalTypesAndNames(body *ast.BlockStmt, types map[string]string, names map[string]bool) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for i, lhs := range x.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok || id.Name == "_" {
						continue
					}
					names[id.Name] = true
					if i < len(x.Rhs) {
						if tn := inferredTypeName(x.Rhs[i]); tn != "" {
							types[id.Name] = tn
						}
					}
				}
			}
		case *ast.DeclStmt:
			gd, ok := x.Decl.(*ast.GenDecl)
			if !ok {
				return true
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, n := range vs.Names {
					if n.Name == "_" {
						continue
					}
					names[n.Name] = true
					if vs.Type != nil {
						if tn := typeNameFromExpr(vs.Type); tn != "" {
							types[n.Name] = tn
						}
					} else if i < len(vs.Values) {
						if tn := inferredTypeName(vs.Values[i]); tn != "" {
							types[n.Name] = tn
						}
					}
				}
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{x.Key, x.Value} {
				if id, ok := e.(*ast.Ident); ok && id.Name != "_" {
					names[id.Name] = true
				}
			}
		}
		return true
	})
}

func inferredTypeName(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.CompositeLit:
		return typeNameFromExpr(x.Type)
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return inferredTypeName(x.X)
		}
	case *ast.ParenExpr:
		return inferredTypeName(x.X)
	}
	return ""
}

func collectGoBody(fset *token.FileSet, body *ast.BlockStmt, qual string, localTypes map[string]string, localNames map[string]bool, ex *Extraction) {
	callPositions := map[token.Pos]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fun := call.Fun
		for {
			switch x := fun.(type) {
			case *ast.ParenExpr:
				fun = x.X
				continue
			case *ast.IndexExpr:
				fun = x.X
				continue
			case *ast.IndexListExpr:
				fun = x.X
				continue
			}
			break
		}
		switch f := fun.(type) {
		case *ast.Ident:
			callPositions[f.Pos()] = true
			if f.Name == "_" || f.Name == "" {
				return true
			}
			ex.Calls = append(ex.Calls, RawCall{
				Name: f.Name, Enclosing: qual,
				Line: fset.Position(call.Pos()).Line,
			})
		case *ast.SelectorExpr:
			callPositions[f.Pos()] = true
			callPositions[f.Sel.Pos()] = true
			if id, ok := f.X.(*ast.Ident); ok {
				callPositions[id.Pos()] = true
				rc := RawCall{
					Name: f.Sel.Name, Enclosing: qual,
					Line: fset.Position(call.Pos()).Line,
				}
				if tn, ok := localTypes[id.Name]; ok && tn != "" {
					rc.ReceiverType = tn
				} else {
					rc.Receiver = id.Name
				}
				ex.Calls = append(ex.Calls, rc)
			} else if recv := exprChainName(f.X); recv != "" {
				ex.Calls = append(ex.Calls, RawCall{
					Name: f.Sel.Name, Receiver: recv, Enclosing: qual,
					Line: fset.Position(call.Pos()).Line,
				})
			} else {
				ex.Calls = append(ex.Calls, RawCall{
					Name: f.Sel.Name, Enclosing: qual,
					Line: fset.Position(call.Pos()).Line,
				})
			}
		}
		return true
	})

	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			// Children are walked normally; call positions are skipped below.
		case *ast.SelectorExpr:
			if callPositions[x.Pos()] {
				return true
			}
			if callPositions[x.Sel.Pos()] {
				return true
			}
			ref := RawRef{Name: x.Sel.Name, Enclosing: qual, Line: fset.Position(x.Pos()).Line}
			if id, ok := x.X.(*ast.Ident); ok {
				if tn, ok := localTypes[id.Name]; ok && tn != "" {
					ref.ReceiverType = tn
				} else {
					ref.Receiver = id.Name
				}
			} else if recv := exprChainName(x.X); recv != "" {
				ref.Receiver = recv
			}
			ex.Refs = append(ex.Refs, ref)
			return false
		case *ast.Ident:
			if callPositions[x.Pos()] || localNames[x.Name] || x.Name == "_" {
				return true
			}
			ex.Refs = append(ex.Refs, RawRef{
				Name: x.Name, Enclosing: qual,
				Line: fset.Position(x.Pos()).Line,
			})
		}
		return true
	})
}

func collectTypeRefs(fset *token.FileSet, node ast.Node, qual string, ex *Extraction) {
	if node == nil {
		return
	}
	collectGoExprRefs(fset, node, qual, nil, nil, ex)
}

func collectGoExprRefs(fset *token.FileSet, node ast.Node, qual string, localTypes map[string]string, localNames map[string]bool, ex *Extraction) {
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			ref := RawRef{Name: x.Sel.Name, Enclosing: qual, Line: fset.Position(x.Pos()).Line}
			if id, ok := x.X.(*ast.Ident); ok {
				if tn, ok := localTypes[id.Name]; ok && tn != "" {
					ref.ReceiverType = tn
				} else {
					ref.Receiver = id.Name
				}
			} else if recv := exprChainName(x.X); recv != "" {
				ref.Receiver = recv
			}
			ex.Refs = append(ex.Refs, ref)
			return false
		case *ast.Ident:
			if localNames[x.Name] || x.Name == "_" {
				return true
			}
			ex.Refs = append(ex.Refs, RawRef{
				Name: x.Name, Enclosing: qual,
				Line: fset.Position(x.Pos()).Line,
			})
		}
		return true
	})
}

func exprChainName(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		if base := exprChainName(x.X); base != "" {
			return base + "." + x.Sel.Name
		}
		return x.Sel.Name
	case *ast.ParenExpr:
		return exprChainName(x.X)
	default:
		return ""
	}
}

func isGoIdentChar(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func hasNUL(b []byte) bool {
	return bytes.IndexByte(b, 0) >= 0
}

func trimSQLName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "`\"[]")
	return s
}
