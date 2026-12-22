// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shortSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "puku-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "puku.sock")
}

func TestRunLockLogsAndCancel(t *testing.T) {
	home := t.TempDir()
	sock := shortSocket(t)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- Run(ctx, RunOptions{Home: home, Socket: sock, Version: "test"}) }()
	deadline := time.Now().Add(5 * time.Second)
	var st Status
	for time.Now().Before(deadline) {
		st = StatusSnapshot(context.Background(), home, sock)
		if st.Running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !st.Running {
		t.Fatalf("daemon did not start: %+v", st)
	}
	if st.PID == 0 || st.LogDir == "" {
		t.Fatalf("status missing metadata: %+v", st)
	}
	if !strings.Contains(st.LogDir, filepath.Join("logs", "daemon-")) {
		t.Fatalf("log dir layout = %s", st.LogDir)
	}
	logPath := filepath.Join(st.LogDir, "daemon.log")
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read daemon log: %v", err)
	}
	if !strings.Contains(string(b), "daemon starting") || !strings.Contains(string(b), "daemon listening") {
		t.Fatalf("daemon log content = %s", b)
	}
	info, err := ReadPID(sock)
	if err != nil || info.PID != os.Getpid() || info.LogDir != st.LogDir {
		t.Fatalf("pid info = %+v err=%v", info, err)
	}
	if err := Run(context.Background(), RunOptions{Home: home, Socket: sock, Version: "test"}); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second Run error = %v, want ErrAlreadyRunning", err)
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if _, err := os.Stat(PIDPath(sock)); !os.IsNotExist(err) {
		t.Fatalf("pid file still exists: %v", err)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket still exists: %v", err)
	}
}

func TestStartLockSerializes(t *testing.T) {
	sock := shortSocket(t)
	ctx := context.Background()
	release, err := acquireStartLock(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if _, err := acquireStartLock(waitCtx, sock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second start lock error = %v, want deadline", err)
	}
	release()
	release2, err := acquireStartLock(ctx, sock)
	if err != nil {
		t.Fatalf("start lock after release: %v", err)
	}
	release2()
}

func TestStalePIDAndStopCleanup(t *testing.T) {
	home := t.TempDir()
	sock := shortSocket(t)
	info := PIDInfo{PID: 999999, Socket: sock, Home: home, LogDir: filepath.Join(home, "logs", "daemon-old")}
	b, _ := json.Marshal(info)
	if err := os.WriteFile(PIDPath(sock), b, 0o600); err != nil {
		t.Fatal(err)
	}
	st := StatusSnapshot(context.Background(), home, sock)
	if st.Running || !st.Stale {
		t.Fatalf("stale status = %+v", st)
	}
	if err := Stop(context.Background(), home, sock, time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(PIDPath(sock)); !os.IsNotExist(err) {
		t.Fatalf("stale pid file not removed: %v", err)
	}
}

func TestLogDirCreation(t *testing.T) {
	home := t.TempDir()
	d1, err := NewDaemonLogDir(home)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := NewMCPLogDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.Base(d1), "daemon-") || !strings.Contains(filepath.Base(d2), "mcp-") {
		t.Fatalf("log dirs = %s %s", d1, d2)
	}
	if info, err := os.Stat(d1); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("daemon log dir = %v err=%v", info, err)
	}
}

func TestLatestDaemonLog(t *testing.T) {
	home := t.TempDir()
	if _, err := LatestDaemonLog(home, shortSocket(t)); err == nil {
		t.Fatal("expected error with no logs")
	}
	d1, err := NewDaemonLogDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d1, "daemon.log"), []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LatestDaemonLog(home, shortSocket(t))
	if err != nil || p != filepath.Join(d1, "daemon.log") {
		t.Fatalf("latest log = %q err=%v", p, err)
	}
}
