// Commande server : une petite application web pour les tests de bout en bout.
// Usage : server PORT VERSION. La version « broken » répond 500.
package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	port, version := os.Args[1], os.Args[2]
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		if version == "broken" {
			w.WriteHeader(http.StatusInternalServerError)
		}
		fmt.Fprint(w, version)
	})
	if err := http.ListenAndServe("127.0.0.1:"+port, nil); err != nil { //nolint:gosec
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
