// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ayode-institute/puku/internal/api"
	"github.com/ayode-institute/puku/internal/daemon"
	"github.com/ayode-institute/puku/internal/index"
	"github.com/ayode-institute/puku/internal/mcp"
	"github.com/ayode-institute/puku/internal/provider"
	"github.com/ayode-institute/puku/server"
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
	case "affected", "callers", "callees", "references", "symbol", "explain", "path",
		"lexical", "exact", "structure", "related", "semantic", "hybrid":
		return runQuery(args)
	case "docs":
		if len(args) < 2 {
			return errors.New("docs requires a subcommand: structure or related")
		}
		return runQuery(append([]string{args[1]}, args[2:]...))
	case "provider":
		return runProvider(args[1:])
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
  query lexical <query>    BM25 lexical search over document chunks
  query exact <query>      Literal substring search with line/column hits
  query structure <path>   Document headings and outgoing/incoming links
  query related <path>     Documents linked in either direction
  query semantic <query>   Local embedding similarity over curated chunks
  query hybrid <query>     Lexical + semantic fusion with local reranking
  docs structure <path>    Alias for query structure
  docs related <path>      Alias for query related
  provider list [path]     List repository-local provider tools
  provider status [path]   Show provider readiness and errors
  provider call <tool> [json-args] [path]
  daemon run               Run the daemon in the foreground
  daemon start             Start the daemon detached
  daemon stop|shutdown     Stop the daemon gracefully
  daemon restart           Stop and start the daemon
  daemon status            Show daemon health and metadata
  daemon logs              Show or follow the daemon log
  mcp [--listen ADDR]      Run the MCP server (stdio, or HTTP with --listen)
  version                  Print version information

Query flags: --json, --home DIR, --root PATH, --depth N, --relation R (repeatable), --limit N,
             --path-prefix DIR, --case-sensitive, --all, --candidate-limit N,
             --include-uncurated, --no-rerank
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
		fmt.Printf("  docs: %d files, %d chunks\n", stats.Docs, stats.Chunks)
		fmt.Printf("  vectors: %d (model: %s)\n", stats.Vectors, stats.EmbeddingModel)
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
	limit := fs.Int("limit", 0, "maximum results")
	pathPrefix := fs.String("path-prefix", "", "document path prefix filter")
	caseSensitive := fs.Bool("case-sensitive", false, "case-sensitive exact search")
	all := fs.Bool("all", false, "return all exact occurrences up to the output cap")
	candidateLimit := fs.Int("candidate-limit", 0, "candidates per retriever before fusion")
	includeUncurated := fs.Bool("include-uncurated", false, "include paths outside the curated selection")
	noRerank := fs.Bool("no-rerank", false, "skip reranking")
	timeout := fs.Duration("timeout", api.QueryTimeoutFromEnv(), "maximum query duration")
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
	// Query positional arguments are the symbol/query itself; index status
	// uses the explicit "puku index status [path]" command.
	if len(pos) == 0 {
		return fmt.Errorf("query %s requires an argument", sub)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	var idx *index.Index
	switch sub {
	case "lexical", "exact":
		idx, err = index.LoadSearchIndexContext(ctx, *home, root, false)
	case "semantic", "hybrid":
		idx, err = index.LoadSearchIndexContext(ctx, *home, root, true)
	default:
		idx, err = index.LoadGraphIndexContext(ctx, *home, root)
	}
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
	case "lexical":
		res := eng.SearchLexical(pos[0], index.LexicalOptions{PathPrefix: *pathPrefix, Limit: *limit})
		if *jsonOut {
			return writeJSON(res)
		}
		printLexical(res)
	case "exact":
		res := eng.SearchExact(pos[0], index.ExactOptions{
			PathPrefix: *pathPrefix, CaseSensitive: *caseSensitive, Limit: *limit, All: *all,
		})
		if *jsonOut {
			return writeJSON(res)
		}
		printExact(res)
	case "structure":
		res, err := eng.Structure(pos[0])
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printStructure(res)
	case "related":
		d := *depth
		if d == 0 {
			d = 1
		}
		res, err := eng.Related(pos[0], d)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printNeighbor("Related docs for", res)
	case "semantic":
		res, err := eng.SemanticSearch(ctx, pos[0], index.SemanticOptions{
			PathPrefix: *pathPrefix, Limit: *limit, IncludeUncurated: *includeUncurated,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printSemantic(res)
	case "hybrid":
		res, err := eng.HybridSearch(ctx, pos[0], index.HybridOptions{
			PathPrefix: *pathPrefix, Limit: *limit, CandidateLimit: *candidateLimit,
			IncludeUncurated: *includeUncurated, NoRerank: *noRerank,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		printHybrid(res)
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
	fmt.Printf("docs: %d\n", st.Docs)
	fmt.Printf("chunks: %d\n", st.Chunks)
	fmt.Printf("vectors: %d\n", st.Vectors)
	fmt.Printf("embedding_model: %s\n", st.EmbeddingModel)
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

func printLexical(res index.LexicalResult) {
	fmt.Printf("Lexical matches for %q (terms: %s)\n", res.Query, strings.Join(res.Terms, ", "))
	if len(res.Hits) == 0 {
		fmt.Println("No matches found.")
		return
	}
	fmt.Printf("Total chunks: %d\n", res.Total)
	for _, h := range res.Hits {
		loc := fmt.Sprintf("%s:L%d-L%d", h.Path, h.LineStart, h.LineEnd)
		if h.Heading != "" {
			loc += " [" + strings.Join(h.HeadingPath, " > ") + "]"
		}
		fmt.Printf("- %.4f %s\n  %s\n", h.Score, loc, h.Snippet)
	}
}

func printExact(res index.ExactResult) {
	fmt.Printf("Exact matches for %q\n", res.Query)
	if len(res.Hits) == 0 {
		fmt.Println("No matches found.")
		return
	}
	fmt.Printf("Total: %d\n", res.Total)
	if res.Limit > 0 {
		fmt.Printf("Returned: %d (limit: %d, max: %d)\n", res.Returned, res.Limit, res.MaxLimit)
	}
	for _, h := range res.Hits {
		loc := fmt.Sprintf("%s:L%d:C%d", h.Path, h.Line, h.Column)
		if h.Heading != "" {
			loc += " [" + strings.Join(h.HeadingPath, " > ") + "]"
		}
		fmt.Printf("- %s\n  %s\n", loc, h.Snippet)
	}
	if res.Truncated {
		if res.MaxLimit > 0 && res.Limit >= res.MaxLimit {
			fmt.Printf("Results truncated at the output cap of %d; narrow the query or use --path-prefix.\n", res.MaxLimit)
		} else {
			fmt.Println("Results truncated; use --all or a higher --limit.")
		}
	}
}

func printStructure(res index.DocStructure) {
	fmt.Printf("Document structure for %s\n", res.File.File)
	if res.File.ID == "" {
		fmt.Printf("file: %s\n", res.File.File)
	}
	if len(res.Headings) == 0 {
		fmt.Println("Headings: none")
	} else {
		fmt.Println("Headings:")
		for _, h := range res.Headings {
			indent := ""
			if h.Level > 1 {
				indent = strings.Repeat("  ", h.Level-1)
			}
			fmt.Printf("- %s%s (L%d)\n", indent, h.Title, h.Line)
		}
	}
	if len(res.OutgoingLinks) == 0 {
		fmt.Println("Outgoing links: none")
	} else {
		fmt.Println("Outgoing links:")
		for _, l := range res.OutgoingLinks {
			fmt.Printf("- %s [%s] L%d\n", l.TargetLabel, l.Relation, l.Line)
		}
	}
	if len(res.IncomingLinks) == 0 {
		fmt.Println("Incoming links: none")
	} else {
		fmt.Println("Incoming links:")
		for _, l := range res.IncomingLinks {
			fmt.Printf("- %s [%s] L%d\n", l.TargetLabel, l.Relation, l.Line)
		}
	}
}

func printSemantic(res index.SemanticResult) {
	fmt.Printf("Semantic matches for %q (model: %s)\n", res.Query, res.Model)
	if len(res.Hits) == 0 {
		fmt.Println("No matches found.")
		return
	}
	fmt.Printf("Total chunks: %d\n", res.Total)
	for _, h := range res.Hits {
		loc := fmt.Sprintf("%s:L%d-L%d", h.Path, h.LineStart, h.LineEnd)
		if h.Kind != "" {
			loc += " [" + h.Kind + "]"
		}
		if h.Symbol != "" {
			loc += " " + h.Symbol
		} else if h.Heading != "" {
			loc += " [" + strings.Join(h.HeadingPath, " > ") + "]"
		}
		fmt.Printf("- %.4f %s\n  %s\n", h.Score, loc, h.Snippet)
	}
}

func printHybrid(res index.HybridResult) {
	fmt.Printf("Hybrid matches for %q (embedding: %s, rerank: %s)\n", res.Query, res.Embedding, res.RerankModel)
	if len(res.Hits) == 0 {
		fmt.Println("No matches found.")
		return
	}
	fmt.Printf("Total candidates: %d\n", res.Total)
	for _, h := range res.Hits {
		loc := fmt.Sprintf("%s:L%d-L%d", h.Path, h.LineStart, h.LineEnd)
		if h.Kind != "" {
			loc += " [" + h.Kind + "]"
		}
		if h.Symbol != "" {
			loc += " " + h.Symbol
		} else if h.Heading != "" {
			loc += " [" + strings.Join(h.HeadingPath, " > ") + "]"
		}
		fmt.Printf("- %.4f %s (lex %.3f, sem %.3f, rerank %.3f)\n  %s\n", h.Score, loc, h.LexicalScore, h.SemanticScore, h.RerankScore, h.Snippet)
	}
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func runProvider(args []string) error {
	if len(args) == 0 {
		return errors.New("provider requires a subcommand: list, status, or call")
	}
	sub := args[0]
	fs := flag.NewFlagSet("provider "+sub, flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	home := fs.String("home", "", "cache home")
	rootFlag := fs.String("root", "", "repository/worktree root")
	worktreeFlag := fs.String("worktree", "", "repository/worktree root")
	argsFlag := fs.String("arguments", "", "JSON arguments for provider call")
	pos, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return err
	}
	root := "."
	if *rootFlag != "" {
		root = *rootFlag
	} else if *worktreeFlag != "" {
		root = *worktreeFlag
	} else if sub != "call" && len(pos) > 0 {
		root = pos[0]
	}
	mgr, err := provider.NewManager(root, *home)
	if err != nil {
		return err
	}
	defer mgr.Close()
	ctx := context.Background()
	switch sub {
	case "list", "status":
		tools, statuses, err := mgr.Tools(ctx)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(map[string]any{"tools": tools, "providers": statuses})
		}
		if len(statuses) == 0 {
			fmt.Println("No providers configured (.puku.json providers is empty).")
			return nil
		}
		fmt.Println("Providers:")
		for _, st := range statuses {
			fmt.Printf("- %s [%s] state=%s", st.ID, st.Transport, st.State)
			if st.Error != "" {
				fmt.Printf(" error=%s", st.Error)
			}
			fmt.Println()
		}
		if sub == "list" {
			if len(tools) == 0 {
				fmt.Println("Tools: none")
			} else {
				fmt.Println("Tools:")
				for _, t := range tools {
					fmt.Printf("- %s: %s\n", t.Name, t.Description)
				}
			}
		}
		return nil
	case "call":
		if len(pos) == 0 {
			return errors.New("provider call requires a tool name")
		}
		argsJSON := *argsFlag
		if len(pos) > 1 {
			argsJSON = pos[1]
		}
		if argsJSON == "" {
			argsJSON = "{}"
		}
		raw, err := mgr.Call(ctx, pos[0], json.RawMessage(argsJSON))
		if err != nil {
			return err
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err == nil {
			fmt.Println(pretty.String())
		} else {
			fmt.Println(string(raw))
		}
		return nil
	default:
		return fmt.Errorf("unknown provider subcommand %q", sub)
	}
}

func runDaemon(args []string) error {
	if len(args) == 0 {
		return errors.New("daemon requires a subcommand: run, start, stop, shutdown, restart, status, or logs")
	}
	sub := args[0]
	fs := flag.NewFlagSet("daemon "+sub, flag.ContinueOnError)
	socket := fs.String("socket", "", "Unix socket path")
	home := fs.String("home", "", "cache home")
	jsonOut := fs.Bool("json", false, "emit JSON")
	follow := fs.Bool("follow", false, "follow the daemon log")
	lines := fs.Int("lines", 200, "number of log lines to show")
	timeoutSec := fs.Int("timeout", 10, "stop timeout in seconds")
	if _, err := parseInterspersed(fs, args[1:]); err != nil {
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
	switch sub {
	case "run":
		return daemon.Run(ctx, daemon.RunOptions{Home: h, Socket: sock, Version: version})
	case "start":
		res, err := daemon.EnsureRunning(ctx, h, sock)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		if res.Started {
			fmt.Printf("daemon started pid=%d socket=%s log_dir=%s\n", res.Status.PID, res.Status.Socket, res.Status.LogDir)
		} else {
			fmt.Printf("daemon already running pid=%d socket=%s log_dir=%s\n", res.Status.PID, res.Status.Socket, res.Status.LogDir)
		}
		return nil
	case "stop", "shutdown":
		before := daemon.StatusSnapshot(ctx, h, sock)
		if err := daemon.Stop(ctx, h, sock, time.Duration(*timeoutSec)*time.Second); err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(daemon.StatusSnapshot(ctx, h, sock))
		}
		if before.Running {
			fmt.Println("daemon stopped")
		} else {
			fmt.Println("daemon not running")
		}
		return nil
	case "restart":
		if err := daemon.Stop(ctx, h, sock, time.Duration(*timeoutSec)*time.Second); err != nil {
			return err
		}
		res, err := daemon.EnsureRunning(ctx, h, sock)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSON(res)
		}
		fmt.Printf("daemon restarted pid=%d socket=%s log_dir=%s\n", res.Status.PID, res.Status.Socket, res.Status.LogDir)
		return nil
	case "status":
		st := daemon.StatusSnapshot(ctx, h, sock)
		if *jsonOut {
			if err := writeJSON(st); err != nil {
				return err
			}
		} else {
			printDaemonStatus(st)
		}
		if !st.Running {
			return errors.New("daemon not running")
		}
		return nil
	case "logs":
		path, err := daemon.LatestDaemonLog(h, sock)
		if err != nil {
			return err
		}
		return tailLog(ctx, path, *lines, *follow)
	default:
		return fmt.Errorf("unknown daemon subcommand %q", sub)
	}
}

func printDaemonStatus(st daemon.Status) {
	fmt.Printf("running: %t\n", st.Running)
	fmt.Printf("socket: %s\n", st.Socket)
	fmt.Printf("home: %s\n", st.Home)
	if st.PID > 0 {
		fmt.Printf("pid: %d\n", st.PID)
	}
	if st.Version != "" {
		fmt.Printf("version: %s\n", st.Version)
	}
	if st.StartedAt != "" {
		fmt.Printf("started_at: %s\n", st.StartedAt)
	}
	if st.LogDir != "" {
		fmt.Printf("log_dir: %s\n", st.LogDir)
	}
	if st.Stale {
		fmt.Println("stale: true")
	}
	if st.Error != "" && !st.Running {
		fmt.Printf("error: %s\n", st.Error)
	}
}

func tailLog(ctx context.Context, path string, lines int, follow bool) error {
	fmt.Println(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if lines > 0 {
		parts := strings.Split(string(data), "\n")
		if len(parts) > lines {
			data = []byte(strings.Join(parts[len(parts)-lines:], "\n"))
		}
	}
	if len(data) > 0 {
		if _, err := os.Stdout.Write(data); err != nil {
			return err
		}
		if data[len(data)-1] != '\n' {
			fmt.Println()
		}
	}
	if !follow {
		return nil
	}
	offset := int64(0)
	if info, err := os.Stat(path); err == nil {
		offset = info.Size()
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(250 * time.Millisecond):
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.Size() < offset {
			offset = 0
		}
		if info.Size() > offset {
			f, err := os.Open(path)
			if err != nil {
				continue
			}
			if _, err := f.Seek(offset, io.SeekStart); err == nil {
				_, _ = io.Copy(os.Stdout, f)
			}
			offset = info.Size()
			_ = f.Close()
		}
	}
}

func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	worktree := fs.String("worktree", "", "default worktree root")
	root := fs.String("root", "", "default worktree root")
	socket := fs.String("socket", "", "Unix socket path")
	home := fs.String("home", "", "cache home")
	noStart := fs.Bool("no-autostart", false, "do not auto-start daemon")
	listen := fs.String("listen", "", "serve HTTP MCP on this address instead of stdio")
	timeout := fs.Duration("timeout", api.QueryTimeoutFromEnv(), "maximum query duration")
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
	logDir, err := daemon.NewMCPLogDir(h)
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(logDir, "mcp.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	logger := log.New(logFile, "", log.LstdFlags|log.LUTC)
	logger.Printf("mcp starting pid=%d version=%s worktree=%s socket=%s home=%s", os.Getpid(), version, resolved, sock, h)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *listen != "" {
		logger.Printf("mcp http listening address=%s", *listen)
		err := server.Serve(ctx, *listen, server.Options{Worktree: resolved, Home: h, Version: version, Logger: logger, Timeout: *timeout})
		if err != nil {
			logger.Printf("mcp http exited with error: %v", err)
		} else {
			logger.Printf("mcp http stopped")
		}
		return err
	}
	if !*noStart {
		res, err := daemon.EnsureRunning(ctx, h, sock)
		if err != nil {
			logger.Printf("daemon ensure failed: %v", err)
			return err
		}
		if res.Started {
			logger.Printf("daemon started pid=%d socket=%s log_dir=%s", res.Status.PID, res.Status.Socket, res.Status.LogDir)
		} else {
			logger.Printf("daemon attached pid=%d socket=%s", res.Status.PID, res.Status.Socket)
		}
	} else {
		logger.Printf("daemon autostart disabled")
	}
	client, err := api.NewClient(sock)
	if err != nil {
		logger.Printf("daemon client failed: %v", err)
		return err
	}
	srv := mcp.NewServer(client, resolved, version)
	srv.SetLogger(logger)
	err = srv.Serve(ctx, os.Stdin, os.Stdout)
	if err != nil {
		logger.Printf("mcp exited with error: %v", err)
	} else {
		logger.Printf("mcp stopped")
	}
	return err
}
