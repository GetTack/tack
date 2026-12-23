// Package door est la porte : un relais TCP et UDP qui écoute l'adresse
// publique d'un projet et envoie le trafic vers le port de la version en
// production. Changer de version change la cible des nouvelles connexions ;
// celles déjà ouvertes finissent sur la version qui les a reçues.
package door

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

// Protocoles relayés.
const (
	TCP = "tcp"
	UDP = "udp"
)

const (
	dialTimeout    = 5 * time.Second
	controlTimeout = 5 * time.Second
	// socketPerm réserve la commande de la porte au groupe tack.
	socketPerm = 0o660
)

// Config décrit une porte.
type Config struct {
	// Listen est l'adresse publique (hôte:port).
	Listen    string
	Protocols []string
	// Socket est le chemin du socket de commande.
	Socket string
	// Port est la cible au démarrage ; 0 : aucune, les connexions sont
	// refusées jusqu'à la première bascule.
	Port int
}

// Door est une porte ouverte.
type Door struct {
	cfg     Config
	port    atomic.Int64
	tcp     net.Listener
	udp     *udpRelay
	control net.Listener
	logf    func(format string, args ...any)
}

// Open écoute l'adresse publique et le socket de commande.
func Open(cfg Config, logf func(format string, args ...any)) (*Door, error) {
	d := &Door{cfg: cfg, logf: logf}
	d.port.Store(int64(cfg.Port))
	if err := d.open(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Door) open() error {
	if err := removeStaleSocket(d.cfg.Socket); err != nil {
		return err
	}
	if slices.Contains(d.cfg.Protocols, TCP) {
		l, err := net.Listen("tcp", d.cfg.Listen)
		if err != nil {
			return err
		}
		d.tcp = l
	}
	if slices.Contains(d.cfg.Protocols, UDP) {
		conn, err := net.ListenPacket("udp", d.cfg.Listen)
		if err != nil {
			return err
		}
		d.udp = newUDPRelay(conn, d.target)
	}
	l, err := net.Listen("unix", d.cfg.Socket)
	if err != nil {
		return fmt.Errorf("socket de commande : %w", err)
	}
	d.control = l
	return os.Chmod(d.cfg.Socket, socketPerm)
}

// removeStaleSocket retire le socket laissé par une porte disparue. Il
// refuse de remplacer une porte en marche.
func removeStaleSocket(path string) error {
	conn, err := net.DialTimeout("unix", path, controlTimeout)
	if err == nil {
		_ = conn.Close()
		return errors.New("une porte tourne déjà pour ce projet")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Close arrête la porte et ferme ses écoutes.
func (d *Door) Close() {
	if d.tcp != nil {
		_ = d.tcp.Close()
	}
	if d.udp != nil {
		d.udp.close()
	}
	if d.control != nil {
		_ = d.control.Close()
	}
}

// Serve relaie le trafic jusqu'à la fin de ctx.
func (d *Door) Serve(ctx context.Context) {
	go d.serveControl()
	if d.tcp != nil {
		go d.serveTCP()
	}
	if d.udp != nil {
		go d.udp.serve()
	}
	<-ctx.Done()
	d.Close()
}

// target renvoie l'adresse de la version en production, "" s'il n'y en a pas.
func (d *Door) target() string {
	port := d.port.Load()
	if port == 0 {
		return ""
	}
	return net.JoinHostPort("127.0.0.1", strconv.FormatInt(port, 10))
}

func (d *Door) serveTCP() {
	for {
		client, err := d.tcp.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// Par exemple, trop de fichiers ouverts : la porte doit survivre.
			d.logf("connexion refusée : %v", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go d.relayTCP(client.(*net.TCPConn))
	}
}

func (d *Door) relayTCP(client *net.TCPConn) {
	defer func() { _ = client.Close() }()
	target := d.target()
	if target == "" {
		return
	}
	conn, err := net.DialTimeout("tcp", target, dialTimeout)
	if err != nil {
		d.logf("%v", err)
		return
	}
	server := conn.(*net.TCPConn)
	defer func() { _ = server.Close() }()
	done := make(chan struct{}, 2)
	go copyHalf(server, client, done)
	go copyHalf(client, server, done)
	<-done
	<-done
}

// copyHalf relaie un sens de la connexion. Il ne ferme que l'écriture : un
// client peut finir d'envoyer et attendre encore la réponse. Après une
// erreur, il ferme tout, pour débloquer l'autre sens.
func copyHalf(dst, src *net.TCPConn, done chan<- struct{}) {
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = src.Close()
	} else {
		_ = dst.CloseWrite()
	}
	done <- struct{}{}
}

// request et response sont les messages du socket de commande, en JSON.
type request struct {
	// Port est la nouvelle cible ; 0 : simple demande d'état.
	Port int `json:"port,omitempty"`
	// ForgetOthers oublie les échanges UDP avec les autres versions.
	ForgetOthers bool `json:"forget_others,omitempty"`
}

type response struct {
	Listen    string   `json:"listen"`
	Protocols []string `json:"protocols"`
	Port      int      `json:"port"`
}

func (d *Door) serveControl() {
	for {
		conn, err := d.control.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go d.handleControl(conn)
	}
}

func (d *Door) handleControl(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	var req request
	if err := json.NewDecoder(conn).Decode(&req); err != nil || req.Port < 0 || req.Port > 65535 {
		return
	}
	if req.Port != 0 {
		if before := d.port.Swap(int64(req.Port)); before != int64(req.Port) {
			d.logf("bascule : port %d → %d", before, req.Port)
		}
	}
	if req.ForgetOthers && d.udp != nil {
		d.udp.forgetOthers()
	}
	_ = json.NewEncoder(conn).Encode(response{Listen: d.cfg.Listen, Protocols: d.cfg.Protocols, Port: int(d.port.Load())})
}
