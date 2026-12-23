package door

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

// Check vérifie que la porte tourne et qu'elle écoute bien l'adresse
// attendue.
func Check(ctx context.Context, socket, listen string, protocols []string) error {
	res, err := call(ctx, socket, request{})
	if err != nil {
		return err
	}
	if res.Listen != listen || !slices.Equal(res.Protocols, protocols) {
		return fmt.Errorf("the door listens on %s (%s), but tack.yml asks for %s (%s): restart it",
			res.Listen, strings.Join(res.Protocols, ", "), listen, strings.Join(protocols, ", "))
	}
	return nil
}

// Switch envoie les nouvelles connexions vers le port local port. Au retour
// sans erreur, la bascule est faite.
func Switch(ctx context.Context, socket string, port int) error {
	res, err := call(ctx, socket, request{Port: port})
	if err != nil {
		return err
	}
	if res.Port != port {
		return fmt.Errorf("the door points to port %d instead of %d", res.Port, port)
	}
	return nil
}

// ForgetOthers coupe les échanges UDP qui ne visent pas la version en
// production. À appeler quand un emplacement a été vidé : sinon, un ancien
// client atteindrait l'essai suivant, qui écoute sur le même port.
func ForgetOthers(ctx context.Context, socket string) error {
	_, err := call(ctx, socket, request{ForgetOthers: true})
	return err
}

func call(ctx context.Context, socket string, req request) (response, error) {
	var res response
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return res, fmt.Errorf("the door is not responding (%w): start it with tack door", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return res, fmt.Errorf("command to the door: %w", err)
	}
	if err := json.NewDecoder(conn).Decode(&res); err != nil {
		return res, fmt.Errorf("response from the door: %w", err)
	}
	return res, nil
}
