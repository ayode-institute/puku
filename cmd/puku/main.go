// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ayode-institute/puku/internal/api"
	"github.com/ayode-institute/puku/internal/index"
	"github.com/ayode-institute/puku/internal/mcp"
)

const version = "0.1.0"

var (
	buildRevision = "unknown"
	buildDate     = "unknown"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "puku:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("missing command")
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage()
		return nil
	case "version", "--version":
		fmt.Printf("puku %s (revision %s, built %s)\n", version, buildRevision, buildDate)
		return nil
	case "index":
		return runIndex(args[1:])
	case "query":
		return runQuery(args[1:])
	case "affected", "callers", "callees", "references", "symbol", "explain", "path", "status":
		return runQuery(args)
	case "daemon":
		return runDaemon(args[1:])
	case "mcp":
		return runMCP(args[1:])
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `Usage: puku <command> [options]

Commands:
  index build [path]       Build a new code-graph index (fails if one exists)
  index refresh [path]     Incrementally refresh an existing index
  index rebuild [path]     Delete and rebuild an index
  index status [path]      Report index metadata and staleness
  query affected <symbol>  Reverse traversal over dependency relations
  query callers <symbol>   Reverse call traversal
  query callees <symbol>   Forward call traversal
  query references <symbol> Reverse reference traversal
  query symbol <query>     Search symbols by name or path
  query explain <symbol>   Show node details and incident edges
  query path <from> <to>   Shortest undirected path
  query status [path]      Report index status
  daemon                   Run the local query daemon
  mcp                      Run the stdio MCP server
  version                  Print version information

Query flags: --json, --home DIR, --root PATH, --depth N, --relation R (repeatable), --limit N
Index flags: --json, --home DIR
`)
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type boolFlag interface{ IsBoolFlag() bool }

func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(a, "-")
			if idx := strings.Index(name, "="); idx >= 0 {
				flagArgs = append(flagArgs, a)
				continue
			}
			f := fs.Lookup(name)
			if f == nil {
				flagArgs = append(flagArgs, a)
				continue
			}
			if _, ok := f.Value.(boolFlag); ok {
				flagArgs = append(flagArgs, a)
				continue
			}
			if _, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
				flagArgs = append(flagArgs, a)
				continue
			}
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag %s requires a value", a)
			}
			flagArgs = append(flagArgs, a, args[i+1])
			i++
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	return pos, nil
}

func runIndex(args []string) error {
	if len(args) == 0 {
		return errors.New("index requires a subcommand: build, refresh, rebuild, or status")
	}
	sub := args[0]
	fs := flag.NewFlagSet("index "+sub, flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	home := fs.String("home", "", "cache home")
	pos, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return err
	}
	root := "."
	if len(pos) > 0 {
		root = pos[0]
	}
	opts := index.Options{Home: *home, Root: root}
	switch sub {
	case "build", "refresh", "rebuild":
		var stats index.UpdateStats
		var err error
		switch sub {
		case "build":
			stats, err = index.Build(opts)
		case "refresh":
			stats, err = index.Refresh(opts)
		case "rebuild":
			stats, err = index.Rebuild(opts)
		}
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(stats)
		}
		fmt.Printf("%s index: %s\n", stats.Mode, stats.Root)
		fmt.Printf("  index: %s\n", stats.IndexPath)
		fmt.Printf("  files: %d (added %d, changed %d, removed %d, unchanged %d)\n", stats.Files, stats.Added, stats.Changed, stats.Removed, stats.Unchanged)
		fmt.Printf("  graph: %d nodes, %d edges\n", stats.Nodes, stats.Edges)
		if stats.Warnings > 0 {
			fmt.Printf("  warnings: %d\n", stats.Warnings)
		}
		return nil
	case "status":
		st, err := index.Status(opts)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(st)
		}
		printStatus(st)
		return nil
	default:
		return fmt.Errorf("unknown index subcommand %q", sub)
	}
}

func runQuery(args []string) error {
	if len(args) == 0 {
		return errors.New("query requires a subcommand")
	}
	sub := args[0]
	fs := flag.NewFlagSet("query "+sub, flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	home := fs.String("home", "", "cache home")
	rootFlag := fs.String("root", "", "repository/worktree root")
	worktreeFlag := fs.String("worktree", "", "repository/worktree root")
	depth := fs.Int("depth", 0, "traversal depth")
	limit := fs.Int("limit", 50, "maximum symbol matches")
	var rels stringList
	fs.Var(&rels, "relation", "relation filter (repeatable)")
	pos, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return err
	}
	root := "."
	if *rootFlag != "" {
		root = *rootFlag
	} else if *worktreeFlag != "" {
		root = *worktreeFlag
	}
	// Allow a trailing path for status only; query symbol positional args are
	// the symbol/query itself.
	if sub == "status" && len(pos) > 0 {
		root = pos[0]
	}
	opts := index.Options{Home: *home, Root: root}
	if sub == "status" {
		st, err := index.Status(opts)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(st)
		}
		printStatus(st)
		return nil
	}
	if len(pos) == 0 {
		return fmt.Errorf("query %s requires an argument", sub)
	}
	idx, err := index.LoadIndex(*home, root)
	if err != nil {
		return err
	}
	eng := index.NewEngine(idx)
	switch sub {
	case "affected":
		d := *depth
		if d == 0 {
			d = 2
		}
		res, err := eng.Affected(pos[0], rels, d)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printNeighbor("Affected nodes for", res)
	case "callers":
		d := *depth
		if d == 0 {
			d = 1
		}
		res, err := eng.Callers(pos[0], d)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printNeighbor("Callers for", res)
	case "callees":
		d := *depth
		if d == 0 {
			d = 1
		}
		res, err := eng.Callees(pos[0], d)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printNeighbor("Callees for", res)
	case "references":
		d := *depth
		if d == 0 {
			d = 1
		}
		res, err := eng.References(pos[0], d)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printNeighbor("References for", res)
	case "symbol":
		res := eng.FindSymbol(pos[0], *limit)
		if *jsonOut {
			return writeJSON(res)
		}
		if len(res.Matches) == 0 {
			fmt.Println("No matching symbols.")
			return nil
		}
		for _, n := range res.Matches {
			fmt.Printf("- %s [%s] %s:%d (%s)\n", n.Label, n.Kind, n.File, n.Line, n.ID)
		}
	case "explain":
		res, err := eng.Explain(pos[0])
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printExplain(res)
	case "path":
		if len(pos) < 2 {
			return errors.New("query path requires two arguments")
		}
		res, err := eng.Path(pos[0], pos[1])
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printPath(res)
	default:
		return fmt.Errorf("unknown query subcommand %q", sub)
	}
	return nil
}

func printStatus(st index.StatusInfo) {
	fmt.Printf("root: %s\n", st.Root)
	fmt.Printf("index: %s\n", st.IndexPath)
	if !st.Exists {
		fmt.Println("exists: no")
		return
	}
	fmt.Println("exists: yes")
	fmt.Printf("schema_version: %d\n", st.SchemaVersion)
	fmt.Printf("built_at: %s\n", st.BuiltAt)
	fmt.Printf("built_at_commit: %s\n", st.BuiltAtCommit)
	fmt.Printf("current_commit: %s\n", st.CurrentCommit)
	fmt.Printf("dirty: %t\n", st.Dirty)
	fmt.Printf("stale: %t\n", st.Stale)
	fmt.Printf("files: %d\n", st.Files)
	fmt.Printf("nodes: %d\n", st.Nodes)
	fmt.Printf("edges: %d\n", st.Edges)
	if st.Warnings > 0 {
		fmt.Printf("warnings: %d\n", st.Warnings)
	}
}

func printNeighbor(title string, res index.NeighborResult) {
	fmt.Printf("%s %s\n", title, res.Seed.Label)
	fmt.Printf("Relations: %s\n", strings.Join(res.Relations, ", "))
	fmt.Printf("Depth: %d\n", res.Depth)
	if len(res.Hits) == 0 {
		fmt.Println("No affected nodes found.")
		return
	}
	for _, h := range res.Hits {
		file := h.ViaFile
		if file == "" {
			file = h.Node.File
		}
		if file == "" {
			file = "-"
		}
		if h.ViaLine > 0 {
			fmt.Printf("- %s [%s] %s:L%d\n", h.Node.Label, h.Relation, file, h.ViaLine)
		} else {
			fmt.Printf("- %s [%s] %s\n", h.Node.Label, h.Relation, file)
		}
	}
}

func printExplain(res index.ExplainResult) {
	n := res.Node
	fmt.Printf("%s [%s]\n", n.Label, n.Kind)
	if n.File != "" {
		fmt.Printf("file: %s:%d\n", n.File, n.Line)
	}
	if n.Package != "" {
		fmt.Printf("package: %s\n", n.Package)
	}
	fmt.Printf("id: %s\n", n.ID)
	if len(res.Incoming) > 0 {
		fmt.Println("Incoming:")
		for _, e := range res.Incoming {
			fmt.Printf("- %s [%s] %s:%d\n", e.Node.Label, e.Relation, e.File, e.Line)
		}
	}
	if len(res.Outgoing) > 0 {
		fmt.Println("Outgoing:")
		for _, e := range res.Outgoing {
			fmt.Printf("- %s [%s] %s:%d\n", e.Node.Label, e.Relation, e.File, e.Line)
		}
	}
}

func printPath(res index.PathResult) {
	if !res.Found {
		fmt.Printf("No path found between %q and %q.\n", res.From, res.To)
		return
	}
	for i, step := range res.Steps {
		if i == 0 {
			fmt.Printf("%s\n", step.Node.Label)
			continue
		}
		fmt.Printf("  --[%s]--> %s\n", step.Relation, step.Node.Label)
	}
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	socket := fs.String("socket", "", "Unix socket path")
	home := fs.String("home", "", "cache home")
	if _, err := parseInterspersed(fs, args); err != nil {
		return err
	}
	h := *home
	if h == "" {
		h = index.Home()
	}
	sock := *socket
	if sock == "" {
		sock = api.DefaultSocket(h)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := api.NewServer(h)
	return srv.Serve(ctx, sock)
}

func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	worktree := fs.String("worktree", "", "default worktree root")
	root := fs.String("root", "", "default worktree root")
	socket := fs.String("socket", "", "Unix socket path")
	home := fs.String("home", "", "cache home")
	noStart := fs.Bool("no-autostart", false, "do not auto-start daemon")
	if _, err := parseInterspersed(fs, args); err != nil {
		return err
	}
	h := *home
	if h == "" {
		h = index.Home()
	}
	rootPath := *worktree
	if rootPath == "" {
		rootPath = *root
	}
	if rootPath == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		rootPath = wd
	}
	resolved, err := index.ResolveRoot(rootPath)
	if err != nil {
		return err
	}
	sock := *socket
	if sock == "" {
		sock = api.DefaultSocket(h)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !*noStart {
		if err := api.EnsureDaemon(ctx, sock, h, filepath.Join(h, "daemon.log")); err != nil {
			return err
		}
	}
	client, err := api.NewClient(sock)
	if err != nil {
		return err
	}
	srv := mcp.NewServer(client, resolved, version)
	return srv.Serve(ctx, os.Stdin, os.Stdout)
}
