package utils

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseSSPortPIDs(t *testing.T) {
	output := `LISTEN 0 512 0.0.0.0:8901 0.0.0.0:* users:(("php",pid=2196325,fd=4),("php",pid=2196324,fd=4),("php",pid=2196323,fd=4))
LISTEN 0 512 [::]:8901 [::]:* users:(("php",pid=2196325,fd=5))`
	want := []int{2196325, 2196324, 2196323}
	if got := parseSSPortPIDs(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("parseSSPortPIDs = %v, want %v", got, want)
	}
	if got := parseSSPortPIDs("LISTEN 0 512 0.0.0.0:8901 0.0.0.0:*"); len(got) != 0 {
		t.Fatalf("parseSSPortPIDs without process info = %v", got)
	}
}

func TestFindListeningPortPIDsClearsStaleCache(t *testing.T) {
	if _, err := exec.LookPath("ss"); err != nil {
		t.Skip("ss not available")
	}
	portFile := filepath.Join(t.TempDir(), "port")
	cmd := exec.Command(os.Args[0], "-test.run=^TestListeningProcessHelper$")
	cmd.Env = append(os.Environ(), "LATERCTL_LISTENER_HELPER=1", "LATERCTL_LISTENER_PORT_FILE="+portFile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	var port string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if data, err := os.ReadFile(portFile); err == nil && len(data) > 0 {
			port = strings.TrimSpace(string(data))
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if port == "" {
		t.Fatal("listener helper did not report its port")
	}

	portListMutex.Lock()
	portListCache = map[string]map[string]interface{}{
		port: {"pid": "99999999", "process": "stale"},
	}
	portListCacheTime = time.Now()
	portListMutex.Unlock()

	pids, err := findListeningPortPIDs(context.Background(), port)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{cmd.Process.Pid}
	if !reflect.DeepEqual(pids, want) {
		t.Fatalf("findListeningPortPIDs = %v, want helper PID %v", pids, want)
	}
	portListMutex.RLock()
	cached := portListCache[port]["pid"]
	portListMutex.RUnlock()
	if cached != "99999999" {
		t.Fatal("ss lookup unexpectedly populated the netstat cache")
	}
}

func TestListeningProcessHelper(t *testing.T) {
	if os.Getenv("LATERCTL_LISTENER_HELPER") != "1" {
		t.Skip("helper process")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(os.Getenv("LATERCTL_LISTENER_PORT_FILE"), []byte(port), 0644); err != nil {
		t.Fatal(err)
	}
	select {}
}

func TestKillStopsAllPortWorkers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)

	commands := []*exec.Cmd{
		exec.Command("sleep", "30"),
		exec.Command("sleep", "30"),
	}
	pids := make([]int, 0, len(commands))
	for _, cmd := range commands {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			ln.Close()
			t.Fatal(err)
		}
		pids = append(pids, cmd.Process.Pid)
	}
	defer func() {
		ln.Close()
		for _, cmd := range commands {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}()

	originalLookup := listeningPortPIDs
	lookups := 0
	listeningPortPIDs = func(context.Context, string) ([]int, error) {
		lookups++
		if lookups == 1 {
			return validateKillPIDs(pids)
		}
		return nil, errors.New("模拟端口已释放")
	}
	defer func() { listeningPortPIDs = originalLookup }()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	output, err := Kill(port)
	if err != nil {
		t.Fatalf("Kill failed: %v, output: %s", err, output)
	}
	for _, cmd := range commands {
		if _, err := cmd.Process.Wait(); err != nil {
			t.Fatalf("wait worker PID %d: %v", cmd.Process.Pid, err)
		}
	}
}
