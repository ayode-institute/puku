// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package graph defines the persisted code graph model.
package graph

// Node is one code-graph entity: a file, package, symbol, or external object.
type Node struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Package  string `json:"package,omitempty"`
	Language string `json:"language,omitempty"`
	Callable bool   `json:"callable,omitempty"`
	Level    int    `json:"level,omitempty"`
}

// Edge is one directed relation between two nodes.
type Edge struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	Relation   string `json:"relation"`
	File       string `json:"file,omitempty"`
	Line       int    `json:"line,omitempty"`
	Confidence string `json:"confidence,omitempty"`
}

// Graph is the persisted node and edge set.
type Graph struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}
