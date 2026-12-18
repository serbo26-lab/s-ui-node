package nodewebsite

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// Run a real managed website in a disposable copy of the test process.
// SIGKILL must bypass Runtime.Close just as it does on an agent crash.
func TestWebsiteReleasesListenersOnAgentCrash(t *testing.T) {
	if os.Getenv("SUI_WEBSITE_CRASH_CHILD") == "1" {
		runWebsiteCrashChild(t)
		return
	}
	if _, err := nginxBinary(); err != nil {
		if os.Getenv("SUI_REQUIRE_NGINX_TEST") != "" {
			t.Fatal(err)
		}
		t.Skip("nginx is not installed")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWebsiteReleasesListenersOnAgentCrash$")
	child.Env = append(os.Environ(), "TMPDIR="+t.TempDir(), "SUI_WEBSITE_CRASH_CHILD=1")
	child.ExtraFiles = []*os.File{writer}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			input.Close()
			_ = child.Wait()
		}
	}()
	writer.Close()
	if err := reader.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var httpPort, httpsPort uint16
	var masterPID int
	if _, err := fmt.Fscan(reader, &httpPort, &httpsPort, &masterPID); err != nil {
		t.Fatal("website not ready", err)
	}
	checkWebsiteCrash(t, child, masterPID, httpPort, httpsPort)
}

func checkWebsiteCrash(t *testing.T, child *exec.Cmd, masterPID int, httpPort, httpsPort uint16) {
	t.Helper()
	for _, port := range []uint16{httpPort, httpsPort} {
		conn, err := net.DialTimeout("tcp4", websiteLoopback(port), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
	}
	registerMasterCleanup(t, child.Process.Pid, masterPID)
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil || child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("expected abrupt exit")
	}
	for _, port := range []uint16{httpPort, httpsPort} {
		requireReleasedWebsiteListener(t, port)
	}
}

func websiteLoopback(port uint16) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
}

func requireReleasedWebsiteListener(t *testing.T, port uint16) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		socket, err := net.Listen("tcp4", websiteLoopback(port))
		if err == nil {
			socket.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a website listener survived the agent", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func runWebsiteCrashChild(t *testing.T) {
	t.Helper()
	site, plan := nativeWebsite(t)
	if err := site.Apply(&plan); err != nil {
		t.Fatal(err)
	}
	site.mu.Lock()
	cmd := site.command
	site.mu.Unlock()
	if cmd == nil {
		t.Fatal("master stopped during startup")
	}
	master := cmd.Process.Pid
	ready := os.NewFile(3, "ready")
	if _, err := fmt.Fprintln(ready, plan.HTTP, plan.HTTPS, master); err != nil {
		t.Fatal(err)
	}
	ready.Close()
	// The parent owns the other end. EOF permits cleanup if it exits early.
	_, _ = os.Stdin.Read(make([]byte, 1))
}

// Pin the test master's pidfd while the verified helper is still its
// parent. A failed assertion must not leave the website behind, and
// cleanup must never send a signal through a recycled numeric PID.
func registerMasterCleanup(t *testing.T, child, pid int) {
	t.Helper()
	master, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Release() })
	if err := master.WithHandle(func(uintptr) {}); err != nil {
		t.Fatal("cannot track the test master safely", err)
	}
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil || !bytes.Contains(status, []byte(fmt.Sprintf("\nPPid:\t%d\n", child))) {
		t.Fatal("unexpected website master")
	}
	t.Cleanup(func() {
		if t.Failed() {
			_ = master.Signal(syscall.SIGTERM)
		}
	})
}

func TestWebsiteDoesNotKeepFailedMaster(t *testing.T) {
	site := NewRuntime(t.TempDir())
	site.mu.Lock()
	defer site.mu.Unlock()
	cmd := exec.Command(site.root + "/missing-nginx")
	if err := site.startMaster(cmd); err == nil || err.Error() != "node_website_nginx_start_failed" {
		t.Fatal("wrong error for missing nginx", err)
	}
	if site.command != nil || site.done != nil {
		t.Fatal("failed start left a pending master")
	}
}
