//go:build unix

package door

import "net"

// dialVersion ouvre l'échange d'un client avec une version. Une version
// arrêtée se voit aux erreurs de lecture et d'écriture.
func dialVersion(target string) (net.Conn, error) { return net.Dial("udp", target) }
