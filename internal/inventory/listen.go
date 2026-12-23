package inventory

import (
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/state"
)

// Listener est une adresse où le projet reçoit du trafic sur ce serveur.
type Listener struct {
	// Address est de la forme hôte:port ; Owner, la porte ou le service.
	Address, Owner string
}

// Listeners renvoie les adresses que tack peut établir : celle de la porte, ou
// les ports publiés par Docker. Vide si le projet n'utilise ni l'une ni l'autre.
func (p *Project) Listeners() []Listener {
	if p.Config == nil {
		return nil
	}
	if r := p.Config.Release; r != nil && r.Door != nil {
		return []Listener{{Address: r.Door.Listen, Owner: "door"}}
	}
	if p.Containers == nil {
		return nil
	}
	var found []Listener
	for _, c := range p.Containers.List {
		for _, pub := range c.Publishers {
			if pub.PublishedPort == 0 {
				continue
			}
			host := pub.URL
			if host == "::" || host == "" {
				// Docker répète chaque port en IPv6.
				host = "0.0.0.0"
			}
			l := Listener{Address: net.JoinHostPort(host, strconv.Itoa(pub.PublishedPort)), Owner: c.Service}
			if !slices.Contains(found, l) {
				found = append(found, l)
			}
		}
	}
	return found
}

// CheckedAddress renvoie l'adresse du dernier check réseau des étapes, "" s'il
// n'y en a pas. Elle dit où tack a testé le projet, pas où il écoute.
func (p *Project) CheckedAddress() string {
	if p.Config == nil {
		return ""
	}
	for _, s := range slices.Backward(p.Config.Steps) {
		if address := checkAddress(s.Check); address != "" {
			return address
		}
	}
	return ""
}

// LivePort renvoie le port local où répond la version en production, 0 s'il
// est inconnu ou si la section compose dit déjà quoi mesurer.
func (p *Project) LivePort() int {
	if p.Config == nil || p.Config.Compose != nil || p.LiveTag == "" {
		return 0
	}
	if r := p.Config.Release; r != nil && r.Ports[state.LiveSlot(p.Records)] != 0 {
		return r.Ports[state.LiveSlot(p.Records)]
	}
	host, port, err := net.SplitHostPort(p.CheckedAddress())
	ip := net.ParseIP(host)
	if err != nil || host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return 0
	}
	n, _ := strconv.Atoi(port)
	return n
}

func checkAddress(c *config.Check) string {
	switch {
	case c == nil:
		return ""
	case c.TCP != nil && c.TCP.Port != 0:
		return net.JoinHostPort(c.TCP.Host, strconv.Itoa(c.TCP.Port))
	case c.HTTP != nil:
		// L'hôte seul : le reste de l'URL peut porter un secret.
		u, err := url.Parse(c.HTTP.URL)
		if err != nil || strings.Contains(u.Host, "$") {
			return ""
		}
		return u.Host
	}
	return ""
}
