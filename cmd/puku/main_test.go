// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package main

import (
	"flag"
	"testing"
)

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "json")
	depth := fs.Int("depth", 0, "depth")
	var rels stringList
	fs.Var(&rels, "relation", "relation")
	pos, err := parseInterspersed(fs, []string{"Symbol", "--json", "--depth", "3", "--relation", "calls", "--relation=references"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 1 || pos[0] != "Symbol" || !*jsonOut || *depth != 3 || len(rels) != 2 {
		t.Fatalf("pos=%v json=%v depth=%d rels=%v", pos, *jsonOut, *depth, rels)
	}
}
