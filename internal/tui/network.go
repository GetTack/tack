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
			put("tested on ", dim)
			put(address, plain)
			put(", the check address", dim)
			return
		}
		put("unknown port: no door, no Docker port, no network check", dim)
		return
	}
	first := listeners[0]
	put("listening on ", dim)
	put(first.Address, bold)
	put(" ("+first.Owner+"), "+reach(first.Address), dim)
	if more := len(listeners) - 1; more > 0 {
		put(fmt.Sprintf(", and %d more", more), dim)
	}
}

// reach dit d'où une adresse d'écoute est joignable, pare-feu mis à part.
func reach(address string) string {
	host, _, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	switch {
	case err != nil:
		return "unknown network"
	case host == "localhost", ip != nil && ip.IsLoopback():
		return "this server only"
	case host == "", ip != nil && ip.IsUnspecified():
		return "all networks"
	}
	return "this network only"
}
