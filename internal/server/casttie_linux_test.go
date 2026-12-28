package server

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHelperEndsWithUs kills a program that started a helper. The helper must
// not stay behind, because it would keep a port open to the network.
func TestHelperEndsWithUs(t *testing.T) {
	if os.Getenv("LANHALLA_TEST_PARENT") != "" {
		cmd := exec.Command("sleep", "60")
		if _, err := startTied(cmd); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("helper " + strconv.Itoa(cmd.Process.Pid) + "\n")
		time.Sleep(time.Minute)
		return
	}
	parent := exec.Command(os.Args[0], "-test.run=^TestHelperEndsWithUs$")
	parent.Env = append(os.Environ(), "LANHALLA_TEST_PARENT=1")
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	pid := ""
	for lines := bufio.NewScanner(out); pid == "" && lines.Scan(); {
		pid, _ = strings.CutPrefix(lines.Text(), "helper ")
	}
	running := func() bool {
		stat, err := os.ReadFile("/proc/" + pid + "/stat")
		return err == nil && !strings.Contains(string(stat), ") Z ") // Z has ended
	}
	if pid == "" || !running() {
		t.Fatal("the helper did not start")
	}
	parent.Process.Kill()
	parent.Wait()
	for range 50 {
		if !running() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the helper is still running")
}
