// Package check vérifie qu'une étape a produit le résultat attendu : HTTP,
// TCP, conteneur, services compose ou commande, avec répétition.
package check

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/runner"
)

// commandGrace est le délai de grâce d'un check command dépassant son
// attempt_timeout : plus court que celui des étapes, un check est censé
// répondre vite.
const commandGrace = 2 * time.Second

// maxBody borne la lecture du corps HTTP pour « contains ».
const maxBody = 1 << 20

// Env est le contexte d'exécution d'un check.
type Env struct {
	// Dir est le dossier de travail (check command, docker compose).
	Dir string
	// Vars est l'environnement complet (CLE=valeur) des commandes lancées.
	Vars []string
	// Lookup résout les ${VAR} des paramètres.
	Lookup func(string) (string, bool)
	// Output reçoit la sortie d'un check command.
	Output io.Writer
}

// FailedError signale un check en échec après toutes ses tentatives.
type FailedError struct {
	Kind     string
	Attempts int
	Last     error
}

func (e *FailedError) Error() string {
	return fmt.Sprintf("check %s : %v après %d tentative%s", e.Kind, e.Last, e.Attempts, plural(e.Attempts))
}

func (e *FailedError) Unwrap() error { return e.Last }

func plural(n int) string {
	if n > 1 {
		return "s"
	}
	return ""
}

// Run exécute le check jusqu'à la première réussite ou l'épuisement des
// tentatives. report est appelé après chaque tentative (err nil = réussite).
// Si ctx se termine, Run renvoie context.Cause(ctx).
func Run(ctx context.Context, c config.Check, env Env, report func(attempt int, err error)) error {
	probe, err := newProbe(c, env)
	if err != nil {
		return fmt.Errorf("check %s : %w", c.Kind(), err)
	}
	if err := sleep(ctx, c.StartPeriod); err != nil {
		return err
	}
	var last error
	for attempt := 1; attempt <= c.Retries; attempt++ {
		actx, cancel := context.WithTimeout(ctx, c.AttemptTimeout)
		last = probe(actx)
		cancel()
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if errors.Is(last, context.DeadlineExceeded) {
			last = fmt.Errorf("pas de réponse en %s (attempt_timeout)", c.AttemptTimeout)
		}
		report(attempt, last)
		if last == nil {
			return nil
		}
		if attempt < c.Retries {
			if err := sleep(ctx, c.Interval); err != nil {
				return err
			}
		}
	}
	return &FailedError{Kind: c.Kind(), Attempts: c.Retries, Last: last}
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

type probe func(ctx context.Context) error

func newProbe(c config.Check, env Env) (probe, error) {
	interp := func(s string) (string, error) { return config.Interpolate(s, env.Lookup) }
	switch {
	case c.HTTP != nil:
		return httpProbe(*c.HTTP, interp)
	case c.TCP != nil:
		host, err := interp(c.TCP.Host)
		if err != nil {
			return nil, err
		}
		return tcpProbe(net.JoinHostPort(host, strconv.Itoa(c.TCP.Port))), nil
	case c.Container != nil:
		name, err := interp(c.Container.Name)
		if err != nil {
			return nil, err
		}
		return containerProbe(name, c.Container.State, env), nil
	case c.Compose != nil:
		return composeProbe(*c.Compose, env), nil
	case c.Command != nil:
		return commandProbe(c.Command.Run, env), nil
	default:
		return nil, errors.New("aucun type de check")
	}
}

func httpProbe(h config.HTTPCheck, interp func(string) (string, error)) (probe, error) {
	target, err := interp(h.URL)
	if err != nil {
		return nil, err
	}
	contains, err := interp(h.Contains)
	if err != nil {
		return nil, err
	}
	headers := http.Header{}
	for name, value := range h.Headers {
		v, err := interp(value)
		if err != nil {
			return nil, err
		}
		headers.Set(name, v)
	}
	client := &http.Client{
		Transport: &http.Transport{
			// Jamais via un proxy : le check vise le service lui-même.
			Proxy:             nil,
			DisableKeepAlives: true,
			// insecure est un choix explicite de l'utilisateur (certificat
			// auto-signé sur le serveur lui-même).
			TLSClientConfig: &tls.Config{InsecureSkipVerify: h.Insecure}, //nolint:gosec
		},
		// Les redirections ne sont pas suivies : une 302 vers /login n'est
		// pas un service en bonne santé.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, h.Method, target, nil)
		if err != nil {
			return err
		}
		for name, values := range headers {
			req.Header[name] = values
		}
		if host := headers.Get("Host"); host != "" {
			req.Host = host
		}
		resp, err := client.Do(req)
		if err != nil {
			// L'URL est retirée du message : elle peut contenir un secret.
			var urlErr *url.Error
			if errors.As(err, &urlErr) {
				err = urlErr.Err
			}
			return fmt.Errorf("requête impossible : %w", err)
		}
		defer resp.Body.Close()
		if !slices.Contains(h.Status, resp.StatusCode) {
			return fmt.Errorf("statut %d (attendu : %s)", resp.StatusCode, joinInts(h.Status))
		}
		if contains != "" {
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
			if err != nil {
				return fmt.Errorf("lecture du corps : %w", err)
			}
			if !bytes.Contains(body, []byte(contains)) {
				return fmt.Errorf("statut %d, mais le corps ne contient pas « %s »", resp.StatusCode, contains)
			}
		}
		return nil
	}, nil
}

func joinInts(values []int) string {
	s := make([]string, len(values))
	for i, v := range values {
		s[i] = strconv.Itoa(v)
	}
	return strings.Join(s, ", ")
}

func tcpProbe(addr string) probe {
	return func(ctx context.Context) error {
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("connexion à %s impossible", addr)
		}
		return conn.Close()
	}
}

func containerProbe(name, state string, env Env) probe {
	return func(ctx context.Context) error {
		st, err := docker.InspectContainer(ctx, env.Vars, name)
		if err != nil {
			return err
		}
		return checkState(name, st.Status, st.HealthStatus(), state)
	}
}

func composeProbe(c config.ComposeCheck, env Env) probe {
	return func(ctx context.Context) error {
		services := c.Services.Names
		if c.Services.All {
			var err error
			if services, err = docker.ComposeServices(ctx, env.Dir, c.File, env.Vars); err != nil {
				return err
			}
		}
		containers, err := docker.ComposePS(ctx, env.Dir, c.File, env.Vars, services)
		if err != nil {
			return err
		}
		for _, service := range services {
			found := false
			for _, ct := range containers {
				if ct.Service != service {
					continue
				}
				found = true
				if err := checkState(ct.Name, ct.State, ct.Health, c.State); err != nil {
					return fmt.Errorf("service %s : %w", service, err)
				}
			}
			if !found {
				return fmt.Errorf("service %s : aucun conteneur", service)
			}
		}
		return nil
	}
}

// checkState compare l'état d'un conteneur à l'état attendu (running ou
// healthy).
func checkState(name, status, health, want string) error {
	if status != "running" {
		return fmt.Errorf("conteneur %s %s", name, status)
	}
	if want != config.StateHealthy {
		return nil
	}
	switch health {
	case "healthy":
		return nil
	case "":
		return fmt.Errorf("conteneur %s sans healthcheck : impossible d'atteindre l'état healthy", name)
	default:
		return fmt.Errorf("conteneur %s %s", name, health)
	}
}

func commandProbe(script string, env Env) probe {
	return func(ctx context.Context) error {
		return runner.Run(ctx, runner.Command{
			Script: script,
			Dir:    env.Dir,
			Env:    env.Vars,
			Stdout: env.Output,
			Stderr: env.Output,
			Grace:  commandGrace,
		})
	}
}
