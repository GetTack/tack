package check_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gettack/tack/internal/check"
	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/testutil"
)

func fast(c config.Check) config.Check {
	if c.Retries == 0 {
		c.Retries = 3
	}
	c.Interval = 10 * time.Millisecond
	c.AttemptTimeout = time.Second
	return c
}

func env(vars map[string]string) check.Env {
	list := []string{"PATH=" + os.Getenv("PATH")}
	for k, v := range vars {
		list = append(list, k+"="+v)
	}
	return check.Env{
		Vars: list,
		Lookup: func(name string) (string, bool) {
			v, ok := vars[name]
			return v, ok
		},
		Output: &bytes.Buffer{},
	}
}

// runCheck exécute c et renvoie l'erreur et le nombre de tentatives.
func runCheck(c config.Check, e check.Env) (int, error) {
	attempts := 0
	err := check.Run(context.Background(), fast(c), e, func(int, error) { attempts++ })
	return attempts, err
}

func TestHTTPCheckSucceedsOnFirstSuccessfulAttempt(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	attempts, err := runCheck(config.Check{Retries: 5, HTTP: &config.HTTPCheck{URL: srv.URL, Method: "GET", Status: []int{200}, Contains: "ok"}}, env(nil))
	if err != nil || attempts != 3 {
		t.Errorf("erreur %v après %d tentatives, attendu succès à la 3e", err, attempts)
	}
}

func TestHTTPCheckReportsLastFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	attempts, err := runCheck(config.Check{HTTP: &config.HTTPCheck{URL: srv.URL, Method: "GET", Status: []int{200, 204}}}, env(nil))
	var failed *check.FailedError
	if !errors.As(err, &failed) || attempts != 3 || err.Error() != "check http : statut 502 (attendu : 200, 204) après 3 tentatives" {
		t.Errorf("obtenu %v après %d tentatives", err, attempts)
	}
}

func TestHTTPCheckRequiresBodyContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("maintenance"))
	}))
	defer srv.Close()
	_, err := runCheck(config.Check{HTTP: &config.HTTPCheck{URL: srv.URL, Method: "GET", Status: []int{200}, Contains: "ok"}}, env(nil))
	if err == nil || !strings.Contains(err.Error(), "le corps ne contient pas « ok »") {
		t.Errorf("obtenu %v", err)
	}
}

func TestHTTPCheckDoesNotFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()
	_, err := runCheck(config.Check{HTTP: &config.HTTPCheck{URL: srv.URL + "/health", Method: "GET", Status: []int{200}}}, env(nil))
	if err == nil || !strings.Contains(err.Error(), "statut 302") {
		t.Errorf("la redirection ne doit pas être suivie : %v", err)
	}
}

func TestHTTPCheckInterpolatesAndSendsHeaders(t *testing.T) {
	var got http.Header
	var host, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, host, path = r.Header, r.Host, r.URL.Path
	}))
	defer srv.Close()
	_, err := runCheck(config.Check{HTTP: &config.HTTPCheck{
		URL:     srv.URL + "/v/${TACK_TAG}",
		Method:  "HEAD",
		Status:  []int{200},
		Headers: map[string]string{"Authorization": "Bearer ${TOKEN}", "Host": "app.example"},
	}}, env(map[string]string{"TACK_TAG": "a1b2c3d", "TOKEN": "s3cr3t"}))
	if err != nil || path != "/v/a1b2c3d" || got.Get("Authorization") != "Bearer s3cr3t" || host != "app.example" {
		t.Errorf("erreur %v, chemin %q, en-têtes %v, hôte %q", err, path, got, host)
	}
}

func TestHTTPCheckIgnoresProxyEnvironment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	if _, err := runCheck(config.Check{HTTP: &config.HTTPCheck{URL: srv.URL, Method: "GET", Status: []int{200}}}, env(nil)); err != nil {
		t.Errorf("le check ne doit jamais passer par un proxy : %v", err)
	}
}

func TestHTTPCheckRejectsUnknownVariable(t *testing.T) {
	attempts, err := runCheck(config.Check{HTTP: &config.HTTPCheck{URL: "http://x/${NOPE}", Method: "GET", Status: []int{200}}}, env(nil))
	if err == nil || attempts != 0 || !strings.Contains(err.Error(), "variable inconnue ${NOPE}") {
		t.Errorf("obtenu %v après %d tentatives", err, attempts)
	}
}

func TestHTTPCheckAttemptTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	c := fast(config.Check{Retries: 1, HTTP: &config.HTTPCheck{URL: srv.URL, Method: "GET", Status: []int{200}}})
	c.AttemptTimeout = 100 * time.Millisecond
	err := check.Run(context.Background(), c, env(nil), func(int, error) {})
	if err == nil || err.Error() != "check http : pas de réponse en 100ms (attempt_timeout) après 1 tentative" {
		t.Errorf("obtenu %v", err)
	}
}

func TestTCPCheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if _, err := runCheck(config.Check{TCP: &config.TCPCheck{Host: "127.0.0.1", Port: port}}, env(nil)); err != nil {
		t.Errorf("port ouvert : %v", err)
	}
	ln.Close()
	if _, err := runCheck(config.Check{TCP: &config.TCPCheck{Host: "127.0.0.1", Port: port}}, env(nil)); err == nil || !strings.Contains(err.Error(), "connexion à 127.0.0.1:"+strconv.Itoa(port)+" impossible") {
		t.Errorf("port fermé : %v", err)
	}
}

func TestCommandCheck(t *testing.T) {
	e := env(map[string]string{"EXPECTED": "yes"})
	e.Dir = t.TempDir()
	if _, err := runCheck(config.Check{Command: &config.CommandCheck{Run: `test "$EXPECTED" = yes`}}, e); err != nil {
		t.Errorf("commande en succès : %v", err)
	}
	attempts, err := runCheck(config.Check{Command: &config.CommandCheck{Run: "echo essai; exit 4"}}, e)
	if err == nil || attempts != 3 || !strings.Contains(err.Error(), "check command : code de sortie 4 après 3 tentatives") {
		t.Errorf("obtenu %v après %d tentatives", err, attempts)
	}
	if out := e.Output.(*bytes.Buffer).String(); strings.Count(out, "essai") != 3 {
		t.Errorf("sortie de la commande : %q", out)
	}
}

func TestCheckHonoursStartPeriodAndContext(t *testing.T) {
	c := fast(config.Check{Command: &config.CommandCheck{Run: "true"}})
	c.StartPeriod = 200 * time.Millisecond
	start := time.Now()
	if err := check.Run(context.Background(), c, env(nil), func(int, error) {}); err != nil || time.Since(start) < 200*time.Millisecond {
		t.Errorf("start_period non respecté : %v en %s", err, time.Since(start))
	}

	cause := errors.New("délai de l'étape dépassé")
	ctx, cancel := context.WithTimeoutCause(context.Background(), 150*time.Millisecond, cause)
	defer cancel()
	c = fast(config.Check{Retries: 100, Command: &config.CommandCheck{Run: "false"}})
	if err := check.Run(ctx, c, env(nil), func(int, error) {}); !errors.Is(err, cause) {
		t.Errorf("la cause du contexte est attendue, obtenu %v", err)
	}
}

const psArray = `[{"Name":"app-api-1","Service":"api","State":"running","Health":"healthy"},
{"Name":"app-worker-1","Service":"worker","State":"running","Health":""}]`

const psLines = `{"Name":"app-api-1","Service":"api","State":"running","Health":"starting"}
{"Name":"app-worker-1","Service":"worker","State":"exited","Health":""}`

func composeCheck(t *testing.T, ps string, services config.ServiceList, state string) error {
	t.Helper()
	docker := testutil.FakeDocker(t, `*" ps -a --format json"*) cat "$FAKE_DOCKER_DIR/ps.json" ;;
*" config --services") printf 'api\nworker\n' ;;`)
	testutil.WriteFile(t, filepath.Join(docker, "ps.json"), ps)
	_, err := runCheck(config.Check{Retries: 1, Compose: &config.ComposeCheck{Services: services, State: state, File: "/srv/app/compose.yml"}}, env(nil))
	return err
}

func TestComposeCheck(t *testing.T) {
	names := config.ServiceList{Names: []string{"api", "worker"}}
	all := config.ServiceList{All: true}
	cases := []struct {
		name     string
		ps       string
		services config.ServiceList
		state    string
		want     string // "" : succès
	}{
		{"tableau JSON, running", psArray, names, config.StateRunning, ""},
		{"tous les services", psArray, all, config.StateRunning, ""},
		{"healthy sans healthcheck", psArray, names, config.StateHealthy, "service worker : conteneur app-worker-1 sans healthcheck"},
		{"un objet par ligne, conteneur arrêté", psLines, names, config.StateRunning, "service worker : conteneur app-worker-1 exited"},
		{"healthcheck en cours", psLines, config.ServiceList{Names: []string{"api"}}, config.StateHealthy, "service api : conteneur app-api-1 starting"},
		{"service sans conteneur", `[{"Name":"app-api-1","Service":"api","State":"running"}]`, names, config.StateRunning, "service worker : aucun conteneur"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := composeCheck(t, tc.ps, tc.services, tc.state)
			if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("obtenu %v, attendu « %s »", err, tc.want)
			}
		})
	}
}

func TestComposeCheckPassesFileAndServices(t *testing.T) {
	docker := testutil.FakeDocker(t, `*" ps -a --format json"*) echo '[]' ;;`)
	_, _ = runCheck(config.Check{Retries: 1, Compose: &config.ComposeCheck{
		Services: config.ServiceList{Names: []string{"api"}}, State: config.StateRunning, File: "/srv/app/compose.yml",
	}}, env(nil))
	calls := testutil.DockerCalls(t, docker)
	if len(calls) != 1 || calls[0] != "compose -f /srv/app/compose.yml ps -a --format json api" {
		t.Errorf("appels : %v", calls)
	}
}

func TestContainerCheck(t *testing.T) {
	docker := testutil.FakeDocker(t, `"inspect --type container --format {{json .State}} db-1") cat "$FAKE_DOCKER_DIR/state.json" ;;
"inspect"*) echo "Error: No such container" >&2; exit 1 ;;`)
	write := func(state string) { testutil.WriteFile(t, filepath.Join(docker, "state.json"), state) }
	check := func(name, state string) error {
		_, err := runCheck(config.Check{Retries: 1, Container: &config.ContainerCheck{Name: name, State: state}}, env(map[string]string{"N": "1"}))
		return err
	}
	write(`{"Status":"running","Health":{"Status":"healthy"}}`)
	if err := check("db-${N}", config.StateHealthy); err != nil {
		t.Errorf("conteneur healthy : %v", err)
	}
	write(`{"Status":"running"}`)
	if err := check("db-1", config.StateHealthy); err == nil || !strings.Contains(err.Error(), "sans healthcheck") {
		t.Errorf("healthy sans healthcheck : %v", err)
	}
	if err := check("db-1", config.StateRunning); err != nil {
		t.Errorf("conteneur running : %v", err)
	}
	if err := check("absent", config.StateRunning); err == nil || !strings.Contains(err.Error(), "No such container") {
		t.Errorf("conteneur absent : %v", err)
	}
}
