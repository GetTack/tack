package tui

import (
	"fmt"
	"net"

	"github.com/gettack/tack/internal/inventory"
)

// drawListening dit où le projet écoute, ou à défaut où tack l'a testé.
func drawListening(c *canvas, x, y, room int, p *inventory.Project) {
	end := x + room
	put := func(text string, s style) { x = c.put(x, y, cut(text, max(0, end-x)), s) }
	listeners := p.Listeners()
	if len(listeners) == 0 {
		if address := p.CheckedAddress(); address != "" {
			put("testé sur ", dim)
			put(address, plain)
			put(", l'adresse du check", dim)
			return
		}
		put("port inconnu : ni porte, ni port Docker, ni check réseau", dim)
		return
	}
	first := listeners[0]
	put("écoute sur ", dim)
	put(first.Address, bold)
	put(" ("+first.Owner+"), "+reach(first.Address), dim)
	if more := len(listeners) - 1; more > 0 {
		put(fmt.Sprintf(", et %d de plus", more), dim)
	}
}

// reach dit d'où une adresse d'écoute est joignable, pare-feu mis à part.
func reach(address string) string {
	host, _, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	switch {
	case err != nil:
		return "réseau inconnu"
	case host == "localhost", ip != nil && ip.IsLoopback():
		return "ce serveur seul"
	case host == "", ip != nil && ip.IsUnspecified():
		return "tous les réseaux"
	}
	return "ce réseau seul"
}
