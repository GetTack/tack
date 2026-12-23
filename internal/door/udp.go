package door

import (
	"errors"
	"net"
	"sync"
	"time"
)

const (
	// udpIdle est la durée sans réponse après laquelle un échange est oublié.
	// Les paquets du client ne la prolongent pas : il resterait sinon collé à
	// une version arrêtée.
	udpIdle = 60 * time.Second
	// maxUDPSessions borne la mémoire et les sockets : l'adresse source d'un
	// paquet UDP se falsifie.
	maxUDPSessions = 4096
	maxDatagram    = 64 << 10
)

// udpRelay relaie des datagrammes. UDP n'a pas de connexion : la porte
// garde un socket par client, pour lui renvoyer ses réponses et le laisser
// sur la même version tant que celle-ci répond.
type udpRelay struct {
	public net.PacketConn
	target func() string

	mu       sync.Mutex
	sessions map[string]udpSession
}

// udpSession est l'échange d'un client avec la version qui écoute target.
type udpSession struct {
	server *net.UDPConn
	target string
}

func newUDPRelay(public net.PacketConn, target func() string) *udpRelay {
	return &udpRelay{public: public, target: target, sessions: map[string]udpSession{}}
}

func (r *udpRelay) serve() {
	buf := make([]byte, maxDatagram)
	for {
		n, client, err := r.public.ReadFrom(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		r.forward(client, buf[:n])
	}
}

// forward envoie un datagramme à la version du client. Si elle a été
// arrêtée, l'échange reprend aussitôt sur la version en production.
func (r *udpRelay) forward(client net.Addr, packet []byte) {
	for range 2 {
		server := r.session(client)
		if server == nil {
			return
		}
		if _, err := server.Write(packet); err == nil {
			return
		}
		r.forget(client, server)
	}
}

func (r *udpRelay) session(client net.Addr) *net.UDPConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[client.String()]; ok {
		return s.server
	}
	target := r.target()
	if target == "" || len(r.sessions) >= maxUDPSessions {
		return nil
	}
	conn, err := net.Dial("udp", target)
	if err != nil {
		return nil
	}
	server := conn.(*net.UDPConn)
	r.sessions[client.String()] = udpSession{server: server, target: target}
	go r.reply(client, server)
	return server
}

// reply renvoie au client les réponses de sa version, jusqu'à l'inactivité
// ou l'arrêt de la version (ICMP « port injoignable »).
func (r *udpRelay) reply(client net.Addr, server *net.UDPConn) {
	defer r.forget(client, server)
	_ = server.SetReadDeadline(time.Now().Add(udpIdle))
	buf := make([]byte, maxDatagram)
	for {
		n, err := server.Read(buf)
		if err != nil {
			return
		}
		_ = server.SetReadDeadline(time.Now().Add(udpIdle))
		if _, err := r.public.WriteTo(buf[:n], client); err != nil {
			return
		}
	}
}

func (r *udpRelay) forget(client net.Addr, server *net.UDPConn) {
	_ = server.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[client.String()].server == server {
		delete(r.sessions, client.String())
	}
}

// forgetOthers oublie les échanges qui ne visent pas la version en production.
func (r *udpRelay) forgetOthers() {
	r.mu.Lock()
	defer r.mu.Unlock()
	target := r.target()
	for client, s := range r.sessions {
		if s.target != target {
			_ = s.server.Close()
			delete(r.sessions, client)
		}
	}
}

func (r *udpRelay) close() {
	_ = r.public.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.sessions {
		_ = s.server.Close()
	}
}
