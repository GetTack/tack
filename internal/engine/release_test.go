//go:build unix

package engine_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gettack/tack/internal/door"
	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
)

// serverEnv transforme le binaire de test en application déployée.
const serverEnv = "TACK_TEST_SERVER"

func TestMain(m *testing.M) {
	if os.Getenv(serverEnv) != "" {
		serveVersion()
		return
	}
	os.Exit(m.Run())
}

// serveVersion répond avec TACK_TAG sur TACK_PORT, en HTTP et en UDP. Elle répond 502 si
// $MARKS/broken-<tag> existe ; les requêtes en cours finissent à l'arrêt.
func serveVersion() {
	tag := os.Getenv("TACK_TAG")
	srv := &http.Server{Addr: "127.0.0.1:" + os.Getenv("TACK_PORT"), ReadHeaderTimeout: time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := os.Stat(filepath.Join(os.Getenv("MARKS"), "broken-"+tag)); err == nil {
			w.WriteHeader(http.StatusBadGateway)
		}
		fmt.Fprint(w, tag)
	})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	if conn, err := net.ListenPacket("udp", srv.Addr); err == nil {
		go func() {
			buf := make([]byte, 100)
			for {
				_, from, err := conn.ReadFrom(buf)
				if err != nil {
					return
				}
				_, _ = conn.WriteTo([]byte(tag), from)
			}
		}()
	}
	_ = srv.ListenAndServe()
}

const releaseYML = `version: 1
name: app
steps:
  - uses: release
release:
  ports: [%d, %d]
  %s
  start: |
    echo "$TACK_SLOT $TACK_TAG" >> $MARKS/starts
    TACK_TEST_SERVER=1 "$TEST_BIN" >/dev/null 2>&1 &
    echo $! > $MARKS/pid-$TACK_SLOT
  stop: |
    if [ -f $MARKS/pid-$TACK_SLOT ]; then
      kill $(cat $MARKS/pid-$TACK_SLOT) || true
      rm $MARKS/pid-$TACK_SLOT
    fi
  check:
    http: { url: "http://127.0.0.1:${TACK_PORT}/" }
    retries: 40
    interval: 50ms
  watch: %s
`

// releaseHarness est un projet déployé par release derrière une vraie porte.
type releaseHarness struct {
	*harness
	ports    [2]int
	listen   string
	stopDoor func()
}

func newReleaseHarness(t *testing.T, watch string) *releaseHarness {
	t.Helper()
	ports := freePorts(t, 3)
	r := &releaseHarness{ports: [2]int{ports[0], ports[1]}, listen: fmt.Sprintf("127.0.0.1:%d", ports[2])}
	r.harness = newHarness(t, fmt.Sprintf(releaseYML, ports[0], ports[1], "door: { listen: \""+r.listen+"\", protocols: [tcp, udp] }", watch), nil)
	r.useShortRoot()
	r.openDoor(0)
	r.stopVersionsAtEnd()
	return r
}

// useShortRoot remplace la racine : le chemin d'un socket Unix est limité à
// une centaine de caractères.
func (h *harness) useShortRoot() {
	root, err := os.MkdirTemp("/tmp", "tack")
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = os.RemoveAll(root) })
	h.root = root
	h.t.Setenv("TACK_STATE_DIR", root)
	bin, err := os.Executable()
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Setenv("TEST_BIN", bin)
	if err := h.store().Init(); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) stopVersionsAtEnd() {
	h.t.Cleanup(func() {
		for _, slot := range []string{"a", "b"} {
			var pid int
			if _, err := fmt.Sscan(h.mark("pid-"+slot), &pid); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
}

func (r *releaseHarness) openDoor(port int) {
	r.t.Helper()
	d, err := door.Open(door.Config{Listen: r.listen, Protocols: []string{door.TCP, door.UDP}, Socket: r.store().DoorSocket(), Port: port}, r.t.Logf)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		d.Serve(ctx)
		close(done)
	}()
	var once sync.Once
	r.stopDoor = func() { once.Do(func() { cancel(); <-done }) }
	r.t.Cleanup(r.stopDoor)
}

func freePorts(t *testing.T, n int) []int {
	t.Helper()
	var ports []int
	for range n {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		ports = append(ports, l.Addr().(*net.TCPAddr).Port)
	}
	return ports
}

// get interroge l'adresse publique sur une connexion neuve.
func (r *releaseHarness) get() (string, error) {
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://" + r.listen + "/")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("statut %d de %s", resp.StatusCode, body)
	}
	return string(body), err
}

func (r *releaseHarness) assertServing(tag string) {
	r.t.Helper()
	if got, err := r.get(); err != nil || got != tag {
		r.t.Fatalf("en production : %q (%v), attendu %q\nconsole :\n%s", got, err, tag, r.console.String())
	}
}

func (r *releaseHarness) assertStopped(slot int) {
	r.t.Helper()
	addr := fmt.Sprintf("127.0.0.1:%d", r.ports[slot])
	for range 100 {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			return
		}
		conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	r.t.Errorf("la version sur %s tourne encore", addr)
}

// visitors interroge la production en continu jusqu'à l'appel de la fonction
// renvoyée, qui donne le nombre de réponses par version et les erreurs.
func (r *releaseHarness) visitors() func() (map[string]int, []error) {
	stop := make(chan struct{})
	var mu sync.Mutex
	var wg sync.WaitGroup
	seen := map[string]int{}
	var errs []error
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				tag, err := r.get()
				mu.Lock()
				if err != nil {
					errs = append(errs, err)
				} else {
					seen[tag]++
				}
				mu.Unlock()
				time.Sleep(2 * time.Millisecond)
			}
		}()
	}
	return func() (map[string]int, []error) {
		close(stop)
		wg.Wait()
		return seen, errs
	}
}

func (r *releaseHarness) deployOK() string {
	r.t.Helper()
	r.assertStatus(r.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	r.assertServing(r.tag())
	return r.tag()
}

func (h *harness) breakVersion(tag string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.marks, "broken-"+tag), nil, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func TestReleaseSwitchesWithoutLosingARequest(t *testing.T) {
	r := newReleaseHarness(t, "300ms")
	v1 := r.deployOK()
	stop := r.visitors()
	v2 := r.commit(map[string]string{"f": "2"})
	r.deployOK()
	seen, errs := stop()
	if len(errs) > 0 {
		t.Fatalf("%d requêtes perdues, dont : %v", len(errs), errs[0])
	}
	if seen[v1] == 0 || seen[v2] == 0 {
		t.Errorf("réponses par version : %v, attendu %s puis %s", seen, v1, v2)
	}
	r.assertStopped(0)
	if rec := r.last(); rec.Slot != "b" || rec.PreviousSlot != "a" || !rec.Confirmed {
		t.Errorf("enregistrement : slot %s, précédent %s, confirmé %v", rec.Slot, rec.PreviousSlot, rec.Confirmed)
	}
}

func TestReleaseFailedTrialIsNeverSeen(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	v1 := r.deployOK()
	v2 := r.commit(map[string]string{"f": "2"})
	r.breakVersion(v2)
	stop := r.visitors()
	rec := r.assertStatus(r.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	seen, errs := stop()
	if len(errs) > 0 || seen[v2] > 0 || seen[v1] == 0 {
		t.Fatalf("les visiteurs ont vu l'essai raté : %v, %v", seen, errs)
	}
	if rec.FailedStep != "trial" || rec.Activated {
		t.Errorf("étape %s, activé %v", rec.FailedStep, rec.Activated)
	}
	r.assertStopped(1)
	r.assertServing(v1)

	// L'emplacement libéré resservira au déploiement suivant.
	r.commit(map[string]string{"f": "3"})
	r.deployOK()
}

func TestReleaseReturnsWhenVersionBreaksAfterSwitch(t *testing.T) {
	r := newReleaseHarness(t, "20s")
	// Première version : inutile d'attendre toute la surveillance.
	yml, err := os.ReadFile(r.configPath())
	if err != nil {
		t.Fatal(err)
	}
	r.commit(map[string]string{"tack.yml": strings.Replace(string(yml), "watch: 20s", "watch: 0s", 1)})
	v1 := r.deployOK()
	v2 := r.commit(map[string]string{"tack.yml": string(yml) + "  watch_failures: 5\n"})
	go func() {
		for range 1000 {
			if tag, _ := r.get(); tag == v2 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		// Laisse passer les premiers contrôles : la surveillance doit durer.
		time.Sleep(500 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(r.marks, "broken-"+v2), nil, 0o600)
	}()
	rec := r.assertStatus(r.deploy(), engine.ExitRolledBack, state.StatusRolledBack, state.ReasonStepFailed)
	if !strings.Contains(rec.Error, "after 5 attempts") {
		t.Errorf("watch_failures ignoré : %s", rec.Error)
	}
	if rec.FailedStep != "watch" || rec.Rollback.TargetTag != v1 {
		t.Errorf("étape %s, retour vers %s", rec.FailedStep, rec.Rollback.TargetTag)
	}
	r.assertServing(v1)
	r.assertStopped(1)
	if got := state.LiveSlot(r.records()); got != "a" {
		t.Errorf("emplacement en production : %s", got)
	}
}

// breakBothAfterSwitch simule la panne d'une dépendance commune, dès que v2
// est en production. L'ancienne casse d'abord : tack ne la teste qu'après.
func (r *releaseHarness) breakBothAfterSwitch(v1, v2 string) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			if tag, _ := r.get(); tag == v2 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		r.breakVersion(v1)
		r.breakVersion(v2)
	}()
	return done
}

func (r *releaseHarness) repair(tags ...string) {
	for _, tag := range tags {
		_ = os.Remove(filepath.Join(r.marks, "broken-"+tag))
	}
}

func TestReleaseStaysWhenPreviousVersionFailsToo(t *testing.T) {
	r := newReleaseHarness(t, "1s")
	v1 := r.deployOK()
	v2 := r.commit(map[string]string{"f": "2"})
	r.breakBothAfterSwitch(v1, v2)
	rec := r.assertStatus(r.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if !strings.Contains(rec.Error, "previous version is failing too") || rec.Rollback != nil {
		t.Errorf("erreur %q, rollback %v", rec.Error, rec.Rollback)
	}
	r.repair(v2, v1)
	r.assertServing(v2)
	if tag, _ := state.LiveVersion(r.records()); tag != v2 || state.LiveSlot(r.records()) != "b" {
		t.Errorf("version en production d'après l'historique : %s", tag)
	}
	// Le retour manuel vers la version précédente reste possible.
	r.assertStatus(engine.Rollback(engine.RollbackOptions{Options: r.options()}), engine.ExitSucceeded, state.StatusSucceeded, "")
	r.assertServing(v1)
}

func TestReleaseSurvivesATemporarySharedFailure(t *testing.T) {
	r := newReleaseHarness(t, "2s")
	v1 := r.deployOK()
	v2 := r.commit(map[string]string{"f": "2"})
	broken := r.breakBothAfterSwitch(v1, v2)
	go func() {
		<-broken
		time.Sleep(700 * time.Millisecond)
		r.repair(v2, v1)
	}()
	rec := r.assertStatus(r.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
	if log := r.logOf(rec.ID); !strings.Contains(log, "both versions are failing") {
		t.Error("la panne commune n'a pas été vue")
	}
	r.assertServing(v2)
	r.assertStopped(0)
}

// Un client UDP resté silencieux depuis l'arrêt de sa version ne doit pas
// tomber sur l'essai suivant, qui occupe le même emplacement.
func TestReleaseTrialIsHiddenFromOldUDPClients(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	v1 := r.deployOK()
	client, err := net.Dial("udp", r.listen)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ask := func() string {
		buf := make([]byte, 100)
		_, _ = client.Write([]byte("x"))
		_ = client.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, _ := client.Read(buf)
		return string(buf[:n])
	}
	if got := ask(); got != v1 {
		t.Fatalf("réponse UDP : %q", got)
	}
	v2 := r.commit(map[string]string{"f": "2"})
	r.deployOK()
	v3 := r.commit(map[string]string{"f": "3"})
	r.breakVersion(v3)
	done := make(chan int)
	go func() { done <- r.deploy() }()
	r.waitMark("pid-a")
	for {
		select {
		case code := <-done:
			r.assertStatus(code, engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
			if got := ask(); got != v2 {
				t.Errorf("après l'essai : %q, attendu %s", got, v2)
			}
			return
		default:
			if got := ask(); got == v3 {
				t.Errorf("un client UDP a atteint l'essai")
				<-done
				return
			}
		}
	}
}

func TestReleaseInterruptedTrialIsRemoved(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	v1 := r.deployOK()
	r.breakVersion(r.commit(map[string]string{"f": "2"}))
	r.interruptWhen("pid-b")
	r.assertStatus(r.deploy(), engine.ExitAborted, state.StatusAborted, state.ReasonInterrupted)
	r.assertStopped(1)
	r.assertServing(v1)
}

func TestReleaseRefusesToStartWithoutDoor(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	r.stopDoor()
	rec := r.assertStatus(r.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if !strings.Contains(rec.Error, "tack door") || r.mark("starts") != "" {
		t.Errorf("erreur %q, démarrages %q", rec.Error, r.mark("starts"))
	}
}

func TestReleaseRefusesABusyPort(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", r.ports[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rec := r.assertStatus(r.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	if !strings.Contains(rec.Error, "already used") || r.mark("starts") != "" {
		t.Errorf("erreur %q, démarrages %q", rec.Error, r.mark("starts"))
	}
}

func TestReleaseManualRollback(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	v1 := r.deployOK()
	r.commit(map[string]string{"f": "2"})
	r.deployOK()
	stop := r.visitors()
	code := engine.Rollback(engine.RollbackOptions{Options: r.options()})
	_, errs := stop()
	rec := r.assertStatus(code, engine.ExitSucceeded, state.StatusSucceeded, "")
	if len(errs) > 0 {
		t.Errorf("%d requêtes perdues, dont : %v", len(errs), errs[0])
	}
	r.assertServing(v1)
	if tag, _ := state.LiveVersion(r.records()); tag != v1 || rec.Kind != state.KindRollback {
		t.Errorf("en production : %s, type %s", tag, rec.Kind)
	}
}

// Un processus tué juste après la bascule laisse le trafic sur l'essai : le
// déploiement suivant doit le renvoyer vers l'ancienne version avant de
// toucher à cet emplacement.
func TestReleaseRecoversFromCrashAfterSwitch(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	r.deployOK()
	r.commit(map[string]string{"f": "2"})
	r.deployOK()
	live := r.last()
	// Rejoue l'état laissé par le crash : essai dans a, trafic vers a.
	crashed := *live
	crashed.ID = r.store().NewID(time.Now(), "crash")
	crashed.StartedAt = time.Now()
	crashed.Status, crashed.Confirmed, crashed.Activated = state.StatusRunning, false, true
	crashed.Slot, crashed.PreviousSlot = "a", "b"
	if err := r.store().Save(&crashed); err != nil {
		t.Fatal(err)
	}
	if err := door.Switch(context.Background(), r.store().DoorSocket(), r.ports[0]); err != nil {
		t.Fatal(err)
	}
	r.breakVersion(r.commit(map[string]string{"f": "3"}))
	r.assertStatus(r.deploy(), engine.ExitFailed, state.StatusFailed, state.ReasonStepFailed)
	r.assertServing(live.Tag)
}

func TestReleaseWithOwnSwitchScript(t *testing.T) {
	ports := freePorts(t, 2)
	h := newHarness(t, fmt.Sprintf(releaseYML, ports[0], ports[1], `switch: echo "$TACK_SLOT $TACK_PORT" > $MARKS/target`, "0s"), nil)
	h.useShortRoot()
	h.stopVersionsAtEnd()
	for i, slot := range []string{"a", "b", "a"} {
		h.commit(map[string]string{"f": fmt.Sprint(i)})
		h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
		if want := fmt.Sprintf("%s %d", slot, ports[i%2]); h.mark("target") != want {
			t.Errorf("bascule vers %q, attendu %q", h.mark("target"), want)
		}
	}
}

func TestReleasePlan(t *testing.T) {
	r := newReleaseHarness(t, "0s")
	r.deployOK()
	if code := engine.Plan(engine.DeployOptions{Options: r.options()}); code != engine.ExitSucceeded {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{fmt.Sprintf("slot b (port %d)", r.ports[1]), r.listen, "stop-old", "switch-back"} {
		if !strings.Contains(r.console.String(), want) {
			t.Errorf("« %s » absent du plan :\n%s", want, r.console.String())
		}
	}
}
