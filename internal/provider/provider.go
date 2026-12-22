// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package provider runs repository-local MCP providers and exposes their tools.
package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ProviderToolPrefix = "provider."
	providerProtocol   = 1
)

var validProviderID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Spec describes one repository-local provider in .puku.json.
type Spec struct {
	ID               string   `json:"id"`
	Protocol         int      `json:"protocol,omitempty"`
	Transport        string   `json:"transport"`
	Command          []string `json:"command,omitempty"`
	WorkingDirectory string   `json:"working_directory,omitempty"`
	URL              string   `json:"url,omitempty"`
	Tools            []string `json:"tools,omitempty"`
}

// Status reports one provider's state.
type Status struct {
	ID        string   `json:"id"`
	Transport string   `json:"transport"`
	Command   string   `json:"command,omitempty"`
	State     string   `json:"state"`
	Error     string   `json:"error,omitempty"`
	Tools     []string `json:"tools"`
}

type repoConfig struct {
	Providers []Spec `json:"providers"`
}

type runningServer struct {
	spec     Spec
	cmd      *exec.Cmd
	endpoint string
	client   *Client
	tools    []Tool
	logFile  *os.File
	done     chan struct{}
}

// Manager owns provider processes for one worktree.
type Manager struct {
	worktree   string
	home       string
	logDir     string
	specs      []Spec
	configHash string
	mu         sync.Mutex
	servers    map[string]*runningServer
	cacheMu    sync.Mutex
	cache      map[string]json.RawMessage
}

// NewManager reads provider configuration for worktree and creates a manager.
func NewManager(worktree, home string) (*Manager, error) {
	return NewManagerWithLogDir(worktree, home, "")
}

// NewManagerWithLogDir reads provider configuration and writes provider
// subprocess logs to logDir (default: <home>/providers).
func NewManagerWithLogDir(worktree, home, logDir string) (*Manager, error) {
	root, err := resolveWorktree(worktree)
	if err != nil {
		return nil, err
	}
	if home == "" {
		if v := os.Getenv("PUKU_HOME"); v != "" {
			home = v
		} else if v := os.Getenv("XDG_CACHE_HOME"); v != "" {
			home = filepath.Join(v, "puku")
		} else if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".cache", "puku")
		} else {
			home = filepath.Join(os.TempDir(), "puku")
		}
	}
	if logDir == "" {
		logDir = filepath.Join(home, "providers")
	}
	cfgPath := filepath.Join(root, ".puku.json")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return &Manager{
				worktree: root, home: home, logDir: logDir,
				servers: map[string]*runningServer{},
				cache:   map[string]json.RawMessage{},
			}, nil
		}
		return nil, err
	}
	var cfg repoConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse .puku.json: %w", err)
	}
	seen := map[string]bool{}
	for _, spec := range cfg.Providers {
		if !validProviderID.MatchString(spec.ID) {
			return nil, fmt.Errorf("invalid provider id %q", spec.ID)
		}
		if seen[spec.ID] {
			return nil, fmt.Errorf("duplicate provider id %q", spec.ID)
		}
		seen[spec.ID] = true
		if spec.Protocol != 0 && spec.Protocol != providerProtocol {
			return nil, fmt.Errorf("provider %s protocol %d is not supported", spec.ID, spec.Protocol)
		}
		if spec.Transport == "" {
			spec.Transport = "mcp-http"
		}
		if spec.Transport != "mcp-http" && spec.Transport != "http" {
			return nil, fmt.Errorf("provider %s transport %q is not supported (want mcp-http)", spec.ID, spec.Transport)
		}
		if spec.URL == "" && len(spec.Command) == 0 {
			return nil, fmt.Errorf("provider %s needs a command or url", spec.ID)
		}
	}
	sum := sha256.Sum256(b)
	return &Manager{
		worktree: root, home: home, logDir: logDir, specs: cfg.Providers,
		configHash: hex.EncodeToString(sum[:]),
		servers:    map[string]*runningServer{},
		cache:      map[string]json.RawMessage{},
	}, nil
}

func resolveWorktree(p string) (string, error) {
	if p == "" {
		p = "."
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", abs, "rev-parse", "--show-toplevel")
	if out, err := cmd.Output(); err == nil {
		if root := strings.TrimSpace(string(out)); root != "" {
			if resolved, err := filepath.EvalSymlinks(root); err == nil {
				root = resolved
			}
			return filepath.Clean(root), nil
		}
	}
	return filepath.Clean(abs), nil
}

// Close stops all provider processes started by this manager.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var firstErr error
	for id, srv := range m.servers {
		if srv.cmd != nil && srv.cmd.Process != nil {
			_ = srv.cmd.Process.Kill()
		}
		if srv.logFile != nil {
			if err := srv.logFile.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		delete(m.servers, id)
	}
	return firstErr
}

// Tools returns exposed provider tool definitions and per-provider statuses.
func (m *Manager) Tools(ctx context.Context) ([]ToolDef, []Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defs := []ToolDef{}
	statuses := make([]Status, 0, len(m.specs))
	for _, spec := range m.specs {
		st := Status{ID: spec.ID, Transport: spec.Transport, Command: strings.Join(spec.Command, " "), State: "configured"}
		srv, err := m.ensureServerLocked(ctx, spec)
		if err != nil {
			st.State = "error"
			st.Error = err.Error()
			st.Tools = []string{}
			statuses = append(statuses, st)
			continue
		}
		st.State = "ready"
		st.Tools = []string{}
		for _, t := range srv.tools {
			if !spec.allowsTool(t.Name) {
				continue
			}
			name := ProviderToolPrefix + spec.ID + "." + t.Name
			st.Tools = append(st.Tools, name)
			defs = append(defs, ToolDef{
				Name: name, Description: t.Description, InputSchema: t.InputSchema,
			})
		}
		statuses = append(statuses, st)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].ID < statuses[j].ID })
	return defs, statuses, nil
}

func (spec Spec) allowsTool(name string) bool {
	if len(spec.Tools) == 0 {
		return true
	}
	for _, t := range spec.Tools {
		if t == name {
			return true
		}
	}
	return false
}

func (m *Manager) ensureServerLocked(ctx context.Context, spec Spec) (*runningServer, error) {
	if srv, ok := m.servers[spec.ID]; ok {
		return srv, nil
	}
	srv, err := m.startServerLocked(ctx, spec)
	if err != nil {
		return nil, err
	}
	m.servers[spec.ID] = srv
	return srv, nil
}

func (m *Manager) startServerLocked(ctx context.Context, spec Spec) (*runningServer, error) {
	endpoint := strings.TrimSpace(spec.URL)
	var cmd *exec.Cmd
	var logFile *os.File
	var done chan struct{}
	if endpoint == "" {
		if len(spec.Command) == 0 {
			return nil, fmt.Errorf("provider %s has no command", spec.ID)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		args := make([]string, len(spec.Command))
		hasAddr := false
		for i, a := range spec.Command {
			if strings.Contains(a, "{addr}") {
				hasAddr = true
				a = strings.ReplaceAll(a, "{addr}", addr)
			}
			args[i] = a
		}
		if !hasAddr {
			return nil, fmt.Errorf("provider %s command must contain {addr}", spec.ID)
		}
		workingDir := m.worktree
		if spec.WorkingDirectory != "" {
			if filepath.IsAbs(spec.WorkingDirectory) {
				workingDir = spec.WorkingDirectory
			} else {
				workingDir = filepath.Join(m.worktree, spec.WorkingDirectory)
			}
		}
		program := args[0]
		if strings.Contains(program, string(os.PathSeparator)) && !filepath.IsAbs(program) {
			program = filepath.Join(workingDir, program)
		}
		cmd = exec.CommandContext(context.Background(), program, args[1:]...)
		cmd.Dir = workingDir
		logDir := m.logDir
		if logDir == "" {
			logDir = filepath.Join(m.home, "providers")
		}
		if err := os.MkdirAll(logDir, 0o700); err != nil {
			return nil, err
		}
		wtKey := worktreeKey(m.worktree)
		lf, err := os.OpenFile(filepath.Join(logDir, "provider-"+spec.ID+"-"+wtKey+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		logFile = lf
		cmd.Stdout = lf
		cmd.Stderr = lf
		if err := cmd.Start(); err != nil {
			lf.Close()
			return nil, err
		}
		done = make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		endpoint = "http://" + addr + "/mcp"
	}
	client := NewClient(endpoint)
	startDeadline := time.Now().Add(5 * time.Second)
	var lastErr error
	var tools []Tool
	for {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		initCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := client.Initialize(initCtx)
		if err == nil {
			tools, err = client.ListTools(initCtx)
		}
		cancel()
		if err == nil {
			break
		}
		lastErr = err
		if done != nil {
			select {
			case <-done:
				lastErr = fmt.Errorf("provider process exited: %w", lastErr)
				goto failed
			default:
			}
		}
		if time.Now().After(startDeadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if lastErr != nil && tools == nil {
		goto failed
	}
	return &runningServer{
		spec: spec, cmd: cmd, endpoint: endpoint, client: client, tools: tools,
		logFile: logFile, done: done,
	}, nil
failed:
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if logFile != nil {
		_ = logFile.Close()
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("provider %s failed to start", spec.ID)
	}
	return nil, lastErr
}

// Call invokes a provider tool by exposed name (provider.<id>.<tool>).
func (m *Manager) Call(ctx context.Context, exposedName string, args json.RawMessage) (json.RawMessage, error) {
	if !strings.HasPrefix(exposedName, ProviderToolPrefix) {
		return nil, fmt.Errorf("unknown provider tool %q", exposedName)
	}
	rest := strings.TrimPrefix(exposedName, ProviderToolPrefix)
	var spec *Spec
	for i := range m.specs {
		prefix := m.specs[i].ID + "."
		if strings.HasPrefix(rest, prefix) {
			if spec == nil || len(m.specs[i].ID) > len(spec.ID) {
				spec = &m.specs[i]
			}
		}
	}
	if spec == nil {
		return nil, fmt.Errorf("unknown provider tool %q", exposedName)
	}
	toolName := strings.TrimPrefix(rest, spec.ID+".")
	if toolName == "" || !spec.allowsTool(toolName) {
		return nil, fmt.Errorf("provider %s does not expose tool %q", spec.ID, toolName)
	}
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	if !json.Valid(args) {
		return nil, fmt.Errorf("provider tool arguments are not valid JSON")
	}
	m.mu.Lock()
	srv, err := m.ensureServerLocked(ctx, *spec)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	found := false
	for _, t := range srv.tools {
		if t.Name == toolName {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("provider %s does not expose tool %q", spec.ID, toolName)
	}
	key := m.cacheKey(*spec, toolName, args)
	if key != "" {
		m.cacheMu.Lock()
		if cached, ok := m.cache[key]; ok {
			m.cacheMu.Unlock()
			return cached, nil
		}
		m.cacheMu.Unlock()
	}
	result, err := srv.client.CallTool(ctx, toolName, args)
	if err != nil {
		return nil, err
	}
	if key != "" {
		m.cacheMu.Lock()
		if len(m.cache) >= 256 {
			m.cache = map[string]json.RawMessage{}
		}
		m.cache[key] = result
		m.cacheMu.Unlock()
	}
	return result, nil
}

func (m *Manager) cacheKey(spec Spec, tool string, args json.RawMessage) string {
	head, dirty, ok := gitState(m.worktree)
	if !ok || head == "" || dirty {
		return ""
	}
	h := sha256.New()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	write("puku-provider-cache-v1")
	write(head)
	write(m.configHash)
	specJSON, _ := json.Marshal(spec)
	write(string(specJSON))
	write(spec.ID)
	write(tool)
	var compact json.RawMessage
	if err := json.Unmarshal(args, &compact); err == nil {
		if b, err := json.Marshal(compact); err == nil {
			write(string(b))
		}
	} else {
		write(string(args))
	}
	if len(spec.Command) > 0 {
		p := spec.Command[0]
		if !filepath.IsAbs(p) {
			base := m.worktree
			if spec.WorkingDirectory != "" {
				if filepath.IsAbs(spec.WorkingDirectory) {
					base = spec.WorkingDirectory
				} else {
					base = filepath.Join(m.worktree, spec.WorkingDirectory)
				}
			}
			p = filepath.Join(base, p)
		}
		if info, err := os.Stat(p); err == nil {
			write(fmt.Sprintf("%s:%d:%d", p, info.Size(), info.ModTime().UnixNano()))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func gitState(root string) (head string, dirty bool, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", false, false
	}
	head = strings.TrimSpace(string(out))
	out, err = exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain").Output()
	if err != nil {
		return "", false, false
	}
	return head, strings.TrimSpace(string(out)) != "", true
}

func worktreeKey(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:8])
}
