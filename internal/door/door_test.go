package door

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// freeAddress renvoie une adresse libre en TCP et en UDP. Windows réserve des
// plages de ports différentes pour chacun : être libre en TCP ne suffit pas.
func freeAddress(t *testing.T) string {
	t.Helper()
	for range 100 {
		udp, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		// Un port refusé reste pris jusqu'au retour : le système en donne un autre.
		defer udp.Close()
		if tcp, err := net.Listen("tcp", udp.LocalAddr().String()); err == nil {
			tcp.Close()
			return udp.LocalAddr().String()
		}
	}
	t.Fatal("aucun port libre en TCP et en UDP")
	return ""
}

// openTest ouvre une porte TCP et UDP sur un même port libre.
func openTest(t *testing.T) (*Door, Config) {
	t.Helper()
	dir, err := os.MkdirTemp("", "door")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg := Config{Listen: freeAddress(t), Protocols: []string{TCP, UDP}, Socket: filepath.Join(dir, "door.sock")}
	d, err := Open(cfg, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		d.Serve(ctx)
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return d, cfg
}

func switchTo(t *testing.T, cfg Config, port int) {
	t.Helper()
	if err := Switch(context.Background(), cfg.Socket, port); err != nil {
		t.Fatal(err)
	}
}

// tcpVersion répond « nom:ligne » à chaque ligne reçue.
func tcpVersion(t *testing.T, name string) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for s := bufio.NewScanner(conn); s.Scan(); {
					fmt.Fprintf(conn, "%s:%s\n", name, s.Text())
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func udpVersion(t *testing.T, name string) (int, net.PacketConn) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteTo([]byte(name+":"+string(buf[:n])), from)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port, conn
}

func dial(t *testing.T, network, addr string) net.Conn {
	t.Helper()
	conn, err := net.Dial(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	return conn
}

func askLine(t *testing.T, conn net.Conn, line string) string {
	t.Helper()
	fmt.Fprintln(conn, line)
	got, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(got)
}

func TestTCPOpenConnectionsStayAndNewOnesMove(t *testing.T) {
	_, cfg := openTest(t)
	switchTo(t, cfg, tcpVersion(t, "v1"))
	before := dial(t, "tcp", cfg.Listen)
	if got := askLine(t, before, "x"); got != "v1:x" {
		t.Fatal(got)
	}
	switchTo(t, cfg, tcpVersion(t, "v2"))
	if got := askLine(t, before, "y"); got != "v1:y" {
		t.Errorf("connexion ouverte : %s", got)
	}
	if got := askLine(t, dial(t, "tcp", cfg.Listen), "z"); got != "v2:z" {
		t.Errorf("nouvelle connexion : %s", got)
	}
}

func TestTCPHalfCloseKeepsTheAnswer(t *testing.T) {
	_, cfg := openTest(t)
	switchTo(t, cfg, tcpVersion(t, "v1"))
	conn := dial(t, "tcp", cfg.Listen)
	fmt.Fprint(conn, "fin")
	_ = conn.(*net.TCPConn).CloseWrite()
	if got, err := io.ReadAll(conn); err != nil || string(got) != "v1:fin\n" {
		t.Errorf("%q, %v", got, err)
	}
}

func TestTCPWithoutTargetIsClosed(t *testing.T) {
	_, cfg := openTest(t)
	if _, err := dial(t, "tcp", cfg.Listen).Read(make([]byte, 1)); err == nil {
		t.Error("connexion acceptée sans version en production")
	}
}

func TestUDPClientFollowsWhenItsVersionStops(t *testing.T) {
	_, cfg := openTest(t)
	port1, v1 := udpVersion(t, "v1")
	port2, _ := udpVersion(t, "v2")
	switchTo(t, cfg, port1)
	client := dial(t, "udp", cfg.Listen)
	ask := func(conn net.Conn) string {
		buf := make([]byte, 100)
		// Un datagramme peut se perdre à l'arrêt de la version : un client UDP réessaie.
		for range 20 {
			fmt.Fprint(conn, "x")
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			if n, err := conn.Read(buf); err == nil {
				return string(buf[:n])
			}
		}
		return ""
	}
	if got := ask(client); got != "v1:x" {
		t.Fatal(got)
	}
	switchTo(t, cfg, port2)
	if got := ask(client); got != "v1:x" {
		t.Errorf("échange en cours : %s", got)
	}
	if got := ask(dial(t, "udp", cfg.Listen)); got != "v2:x" {
		t.Errorf("nouveau client : %s", got)
	}
	v1.Close()
	if got := ask(client); got != "v2:x" {
		t.Errorf("après l'arrêt de v1 : %s", got)
	}
}

func TestSecondDoorIsRefusedAndStaleSocketReplaced(t *testing.T) {
	d, cfg := openTest(t)
	if _, err := Open(cfg, t.Logf); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("seconde porte : %v", err)
	}
	if err := Check(context.Background(), cfg.Socket, cfg.Listen, cfg.Protocols); err != nil {
		t.Fatalf("la première porte ne répond plus : %v", err)
	}
	if err := Check(context.Background(), cfg.Socket, "127.0.0.1:1", cfg.Protocols); err == nil {
		t.Error("adresse différente acceptée")
	}
	d.Close()
	// Un arrêt brutal laisse le fichier du socket.
	if l, err := net.ListenUnix("unix", &net.UnixAddr{Name: cfg.Socket, Net: "unix"}); err == nil {
		l.SetUnlinkOnClose(false)
		l.Close()
	}
	again, err := Open(cfg, t.Logf)
	if err != nil {
		t.Fatalf("réouverture : %v", err)
	}
	again.Close()
}
