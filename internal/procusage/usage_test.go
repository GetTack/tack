//go:build unix

package procusage

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/testutil"
)

// fakeProc imite /proc : 3001 (0BB9) est tenu par 1 et 20, dont 21 est
// l'enfant ; 30 n'a rien à voir ; 3002 (0BBA) n'est qu'une connexion.
func fakeProc(t *testing.T) string {
	t.Helper()
	proc := t.TempDir()
	testutil.WriteFile(t, filepath.Join(proc, "net", "tcp"), `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0BB9 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 777 1
   1: 0100007F:0BBA 0100007F:0BB9 01 00000000:00000000 00:00000000 00000000  1000        0 888 1
   2: 0100007F:0BBB 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 999 1
`)
	for _, p := range []struct{ pid, parent, ticks int }{{1, 0, 9000}, {20, 1, 50}, {21, 20, 70}, {30, 1, 8000}} {
		setProcess(t, proc, p.pid, p.parent, p.ticks)
	}
	link(t, "socket:[777]", filepath.Join(proc, "1", "fd", "3"))
	link(t, "socket:[777]", filepath.Join(proc, "20", "fd", "3"))
	link(t, "/srv/shop/api server (deleted)", filepath.Join(proc, "20", "exe"))
	testutil.WriteFile(t, filepath.Join(proc, "20", "smaps_rollup"), "00-ff ---p 0 00:00 0 [rollup]\nRss: 9999 kB\nPss: 1024 kB\n")
	return proc
}

func setProcess(t *testing.T, proc string, pid, parent, ticks int) {
	t.Helper()
	testutil.WriteFile(t, filepath.Join(proc, strconv.Itoa(pid), "stat"),
		fmt.Sprintf("%d (a) b (c) S %d 0 0 0 0 0 0 0 0 0 %d 0 0 0 0 0 1 0 5 0 2 0 0\n", pid, parent, ticks))
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestMeasureCountsTheListenerAndItsChildrenOnly(t *testing.T) {
	proc := fakeProc(t)
	go func() {
		time.Sleep(50 * time.Millisecond)
		setProcess(t, proc, 21, 20, 80)
	}()
	app, err := measure(context.Background(), proc, 3001, 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// 10 ticks, soit 100 ms de CPU, en 200 ms ou un peu plus.
	if app.Name != "api server" || app.CPU <= 5 || app.CPU > 50 {
		t.Errorf("app : %+v", app)
	}
	// Pss pour 20 ; pour 21, qui n'en a pas, deux pages.
	if want := int64(1<<20 + 2*os.Getpagesize()); app.Memory != want {
		t.Errorf("mémoire : %d, attendu %d", app.Memory, want)
	}
}

func TestMeasureSaysWhyItCannot(t *testing.T) {
	proc := fakeProc(t)
	for port, want := range map[int]string{3002: "nothing listens on port 3002", 3003: "no process found behind port 3003"} {
		if _, err := measure(context.Background(), proc, port, 0); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("port %d : %v", port, err)
		}
	}
	if os.Geteuid() == 0 {
		return // root lit tout
	}
	private := filepath.Join(proc, "30", "fd")
	if err := os.Mkdir(private, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := measure(context.Background(), proc, 3003, 0); err == nil || !strings.Contains(err.Error(), "use sudo tack") {
		t.Errorf("processus d'un autre compte : %v", err)
	}
}

func TestMeasureOnThisSystem(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	app, err := Measure(t.Context(), l.Addr().(*net.TCPAddr).Port)
	if runtime.GOOS != "linux" {
		if err == nil {
			t.Error("seul Linux est mesuré")
		}
		return
	}
	if err != nil || !strings.HasPrefix(app.Name, "procusage.test") || app.Memory < 1<<20 {
		t.Errorf("app : %+v, %v", app, err)
	}
}
