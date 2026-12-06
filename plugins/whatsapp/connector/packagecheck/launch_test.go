// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package packagecheck

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mattv8/peppy/services/connector/bridge/plugin/launch"
	"github.com/mattv8/peppy/services/connector/bridge/plugin/pkg"
	"github.com/mattv8/peppy/services/connector/bridge/plugin/remote"
)

const (
	launchInitWait = 30 * time.Second
	// launchExitWait is how long the program may take to exit on its own after the host detaches.
	launchExitWait = 10 * time.Second
	// launchKillWait is the grace between SIGTERM and SIGKILL on a hang.
	launchKillWait = 5 * time.Second
)

// TestLaunchShippedProgram extracts the package's program for this platform and runs it through
// Peppy's launcher, then checks its init reply and that it exits normally after the host detaches.
// It skips unless PEPPY_PLUGIN_PACKAGE and PEPPY_BRIDGE_BINARY are both set; with
// PEPPY_REQUIRE_LAUNCH_TEST=1 a missing variable fails the test instead. No account, QR code or
// credential is involved.
func TestLaunchShippedProgram(t *testing.T) {
	packagePath := os.Getenv("PEPPY_PLUGIN_PACKAGE")
	bridgePath := os.Getenv("PEPPY_BRIDGE_BINARY")
	if packagePath == "" || bridgePath == "" {
		const msg = "PEPPY_PLUGIN_PACKAGE and PEPPY_BRIDGE_BINARY must both be set"
		if os.Getenv("PEPPY_REQUIRE_LAUNCH_TEST") == "1" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	exe, err := filepath.Abs(bridgePath)
	if err != nil {
		t.Fatal(err)
	}

	p, err := pkg.Open(packagePath, pkg.Pin{SHA256: readChecksum(t, packagePath+".sha256")})
	if err != nil {
		t.Fatalf("open %s with its SHA-256 pin: %v", packagePath, err)
	}
	m := p.Manifest()

	// t.TempDir removes its tree when the test ends. Cleanups run last-in, first-out, so this one is
	// registered after it and restores owner write on the sealed directories first.
	base := t.TempDir()
	t.Cleanup(func() { makeWritable(base) })

	runDir := filepath.Join(base, "run")
	extracted, err := p.Extract(runDir, pkg.Platform())
	if err != nil {
		t.Fatalf("extract %s: %v", pkg.Platform(), err)
	}
	accountsDir := filepath.Join(base, "accounts")
	tmpDir := filepath.Join(base, "tmp")
	for _, dir := range []string{accountsDir, tmpDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	prepared, err := launch.Prepare(launch.Spec{
		Executable:  exe,
		Program:     extracted.Program,
		SHA256:      extracted.SHA256,
		RunDir:      extracted.Dir,
		AccountsDir: accountsDir,
		TmpDir:      tmpDir,
	})
	if err != nil {
		t.Fatalf("prepare launch: %v", err)
	}
	if err := prepared.Cmd.Start(); err != nil {
		_ = prepared.Abort()
		t.Fatalf("start launcher: %v", err)
	}
	// Installed before AfterStart, so an AfterStart failure kills and reaps the launcher.
	proc := startLaunched(t, prepared)
	if err := prepared.AfterStart(); err != nil {
		t.Fatalf("after start: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), launchInitWait)
	defer cancel()
	if err := prepared.ExecStatus(ctx); err != nil {
		t.Fatalf("launcher could not exec the program: %v", err)
	}
	nw, err := remote.New(ctx, proc, remote.Options{
		PluginID:    pluginID,
		Version:     m.Version,
		NetworkID:   network,
		AccountsDir: accountsDir,
	})
	if err != nil {
		t.Fatalf("init the shipped program: %v", err)
	}
	if id := nw.Descriptor().ID; id != network {
		t.Fatalf("init descriptor id = %q, want %q", id, network)
	}

	// Detach closes the host end of the connection; the program then returns on EOF with status 0.
	// It is not signalled first. A program that does not exit in time is stopped and the test fails.
	nw.Detach()
	select {
	case <-proc.done:
	case <-time.After(launchExitWait):
		_ = syscall.Kill(-proc.cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-proc.done:
		case <-time.After(launchKillWait):
			_ = proc.Kill()
			<-proc.done
		}
		t.Fatalf("program did not exit within %s after detach", launchExitWait)
	}
	if proc.exit != nil {
		t.Fatalf("program did not exit cleanly after detach: %v", proc.exit)
	}
}

// launchedProcess is the remote.Process view of a launcher started by Prepare.
type launchedProcess struct {
	cmd  *exec.Cmd
	conn net.Conn
	done chan struct{}
	exit error // set before done closes
}

func (p *launchedProcess) Conn() net.Conn { return p.conn }

// Kill ends the whole process group, the launcher and the program it runs.
func (p *launchedProcess) Kill() error {
	err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (p *launchedProcess) Done() <-chan struct{} { return p.done }

// startLaunched waits for the launcher in the background and makes sure it is gone when the test
// ends, even after a failure.
func startLaunched(t *testing.T, prepared *launch.Prepared) *launchedProcess {
	t.Helper()
	proc := &launchedProcess{cmd: prepared.Cmd, conn: prepared.Conn, done: make(chan struct{})}
	go func() {
		proc.exit = proc.cmd.Wait()
		close(proc.done)
	}()
	t.Cleanup(func() {
		select {
		case <-proc.done:
		default:
			_ = proc.Kill()
			<-proc.done
		}
		_ = prepared.Abort()
	})
	return proc
}
