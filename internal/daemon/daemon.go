// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package daemon implements local daemon lifecycle, locking, and logging.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ayode-institute/puku/internal/api"
	"github.com/ayode-institute/puku/internal/index"
)

// ErrAlreadyRunning is returned when a daemon already owns the PID lock.
var ErrAlreadyRunning = errors.New("daemon already running")

// PIDInfo is the daemon PID/lock metadata file content.
type PIDInfo struct {
	PID       int    `json:"pid"`
	Socket    string `json:"socket"`
	Home      string `json:"home"`
	LogDir    string `json:"log_dir"`
	StartedAt string `json:"started_at"`
	Version   string `json:"version,omitempty"`
}

// Status describes daemon health and metadata.
type Status struct {
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
	Socket    string `json:"socket"`
	Home      string `json:"home"`
	LogDir    string `json:"log_dir,omitempty"`
	Version   string `json:"version,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
	Error     string `json:"error,omitempty"`
}

// StartResult reports whether EnsureRunning started a new daemon.
type StartResult struct {
	Status  Status `json:"status"`
	Started bool   `json:"started"`
}

// RunOptions controls foreground daemon execution.
type RunOptions struct {
	Home    string
	Socket  string
	Version string
}

// PIDPath returns the PID/lock file for socket.
func PIDPath(socket string) string { return socket + ".pid" }

// StartLockPath returns the short-lived start lock path for socket.
func StartLockPath(socket string) string { return socket + ".start.lock" }

// LogsDir returns the log root under home.
func LogsDir(home string) string { return filepath.Join(home, "logs") }

// NewDaemonLogDir creates and returns a daemon log directory.
func NewDaemonLogDir(home string) (string, error) {
	return newLogDir(home, "daemon")
}

// NewMCPLogDir creates and returns a per-session MCP log directory.
func NewMCPLogDir(home string) (string, error) {
	return newLogDir(home, "mcp")
}

func newLogDir(home, prefix string) (string, error) {
	ts := time.Now().UTC().Format("20060102T150405Z")
	dir := filepath.Join(LogsDir(home), fmt.Sprintf("%s-%s-%d", prefix, ts, os.Getpid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

type pidLock struct {
	path string
	file *os.File
}

func acquirePIDLock(socket string, info PIDInfo) (*pidLock, error) {
	path := PIDPath(socket)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAlreadyRunning
		}
		return nil, err
	}
	if info.PID == 0 {
		info.PID = os.Getpid()
	}
	if info.StartedAt == "" {
		info.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := f.Truncate(0); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		f.Close()
		return nil, err
	}
	b, _ := json.MarshalIndent(info, "", "  ")
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return nil, err
	}
	return &pidLock{path: path, file: f}, nil
}

func (l *pidLock) release() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	_ = os.Remove(l.path)
	l.file = nil
}

// ReadPID reads daemon metadata for socket.
func ReadPID(socket string) (PIDInfo, error) {
	var info PIDInfo
	b, err := os.ReadFile(PIDPath(socket))
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(b, &info)
	return info, err
}

func pidLockHeld(socket string) bool {
	f, err := os.OpenFile(PIDPath(socket), os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func acquireStartLock(ctx context.Context, socket string) (func(), error) {
	path := StartLockPath(socket)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		} else if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// Run runs the daemon in the foreground until ctx is cancelled.
func Run(ctx context.Context, opts RunOptions) error {
	home := opts.Home
	if home == "" {
		home = index.Home()
	}
	socket := opts.Socket
	if socket == "" {
		socket = api.DefaultSocket(home)
	}
	if abs, err := filepath.Abs(socket); err == nil {
		socket = abs
	}
	candidateLogDir := filepath.Join(LogsDir(home), fmt.Sprintf("daemon-%s-%d", time.Now().UTC().Format("20060102T150405Z"), os.Getpid()))
	info := PIDInfo{
		PID: os.Getpid(), Socket: socket, Home: home, LogDir: candidateLogDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339), Version: opts.Version,
	}
	lock, err := acquirePIDLock(socket, info)
	if err != nil {
		return err
	}
	defer lock.release()
	if err := os.MkdirAll(candidateLogDir, 0o700); err != nil {
		return err
	}
	logPath := filepath.Join(candidateLogDir, "daemon.log")
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	logger := log.New(lf, "", log.LstdFlags|log.LUTC)
	logger.Printf("daemon starting pid=%d version=%s home=%s socket=%s", os.Getpid(), opts.Version, home, socket)
	srv := api.NewServerWithLogDir(home, candidateLogDir)
	srv.SetLogger(logger)
	logger.Printf("daemon listening socket=%s", socket)
	err = srv.Serve(ctx, socket)
	if err != nil {
		logger.Printf("daemon exited with error: %v", err)
	} else {
		logger.Printf("daemon stopped")
	}
	return err
}

// EnsureRunning attaches to a running daemon or starts one if needed.
func EnsureRunning(ctx context.Context, home, socket string) (StartResult, error) {
	if home == "" {
		home = index.Home()
	}
	if socket == "" {
		socket = api.DefaultSocket(home)
	}
	if abs, err := filepath.Abs(socket); err == nil {
		socket = abs
	}
	if st := StatusSnapshot(ctx, home, socket); st.Running {
		return StartResult{Status: st, Started: false}, nil
	}
	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	release, err := acquireStartLock(startCtx, socket)
	if err != nil {
		return StartResult{}, err
	}
	defer release()
	if st := StatusSnapshot(ctx, home, socket); st.Running {
		return StartResult{Status: st, Started: false}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return StartResult{}, err
	}
	cmd := exec.Command(exe, "daemon", "run", "--socket", socket, "--home", home)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return StartResult{}, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devnull, devnull, devnull
	if err := cmd.Start(); err != nil {
		devnull.Close()
		return StartResult{}, err
	}
	_ = cmd.Process.Release()
	devnull.Close()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := startCtx.Err(); err != nil {
			return StartResult{}, err
		}
		if st := StatusSnapshot(ctx, home, socket); st.Running {
			return StartResult{Status: st, Started: true}, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return StartResult{}, fmt.Errorf("daemon did not become ready on %s (see logs under %s)", socket, LogsDir(home))
}

// StatusSnapshot reports daemon status without starting anything.
func StatusSnapshot(ctx context.Context, home, socket string) Status {
	if home == "" {
		home = index.Home()
	}
	if socket == "" {
		socket = api.DefaultSocket(home)
	}
	if abs, err := filepath.Abs(socket); err == nil {
		socket = abs
	}
	st := Status{Socket: socket, Home: home}
	healthCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client, _ := api.NewClient(socket)
	healthErr := error(nil)
	if client != nil {
		healthErr = client.Health(healthCtx)
	}
	info, infoErr := ReadPID(socket)
	if healthErr == nil {
		st.Running = true
		if infoErr == nil {
			st.PID = info.PID
			st.LogDir = info.LogDir
			st.Version = info.Version
			st.StartedAt = info.StartedAt
		}
	} else {
		st.Error = healthErr.Error()
		if infoErr == nil {
			st.PID = info.PID
			st.LogDir = info.LogDir
			st.Version = info.Version
			st.StartedAt = info.StartedAt
			st.Stale = !pidLockHeld(socket)
		}
	}
	return st
}

// Stop gracefully stops the daemon for socket.
func Stop(ctx context.Context, home, socket string, timeout time.Duration) error {
	if home == "" {
		home = index.Home()
	}
	if socket == "" {
		socket = api.DefaultSocket(home)
	}
	if abs, err := filepath.Abs(socket); err == nil {
		socket = abs
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	info, infoErr := ReadPID(socket)
	lockHeld := pidLockHeld(socket)
	if infoErr != nil && !lockHeld {
		// No daemon and no lock.
		return nil
	}
	if infoErr == nil && !lockHeld {
		// Stale PID file without a lock owner.
		_ = os.Remove(PIDPath(socket))
		_ = os.Remove(socket)
		return nil
	}
	if infoErr == nil && info.PID > 0 && info.PID != os.Getpid() {
		if err := syscall.Kill(info.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidLockHeld(socket) {
			if _, err := os.Stat(PIDPath(socket)); os.IsNotExist(err) {
				return nil
			}
			// The lock is free; clear a leftover PID/socket.
			_ = os.Remove(PIDPath(socket))
			_ = os.Remove(socket)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return fmt.Errorf("daemon did not stop within %s", timeout)
}

// LatestDaemonLog returns the newest daemon log file for home.
func LatestDaemonLog(home, socket string) (string, error) {
	if home == "" {
		home = index.Home()
	}
	if info, err := ReadPID(socketOrDefault(home, socket)); err == nil && info.LogDir != "" {
		p := filepath.Join(info.LogDir, "daemon.log")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	entries, err := os.ReadDir(LogsDir(home))
	if err != nil {
		return "", err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) >= 7 && e.Name()[:7] == "daemon-" {
			dirs = append(dirs, e.Name())
		}
	}
	if len(dirs) == 0 {
		return "", fmt.Errorf("no daemon logs found under %s", LogsDir(home))
	}
	last := dirs[len(dirs)-1]
	return filepath.Join(LogsDir(home), last, "daemon.log"), nil
}

func socketOrDefault(home, socket string) string {
	if socket != "" {
		return socket
	}
	return api.DefaultSocket(home)
}
