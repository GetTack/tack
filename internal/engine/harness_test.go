//go:build unix

package engine_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

// harness est un projet de test : un dépôt Git contenant tack.yml, un
// historique temporaire ($TACK_STATE_DIR) et un dossier $MARKS où les
// étapes laissent des traces.
type harness struct {
	t       *testing.T
	dir     string
	name    string
	marks   string
	root    string
	signals chan os.Signal
	console *syncBuffer
}

func newHarness(t *testing.T, tackYML string, files map[string]string) *harness {
	t.Helper()
	h := &harness{t: t, name: "app", marks: t.TempDir(), root: t.TempDir(), signals: make(chan os.Signal, 4), console: &syncBuffer{}}
	t.Setenv("TACK_STATE_DIR", h.root)
	t.Setenv("MARKS", h.marks)
	all := map[string]string{"tack.yml": tackYML}
	for k, v := range files {
		all[k] = v
	}
	h.dir = testutil.GitRepo(t, all)
	return h
}

func (h *harness) configPath() string { return filepath.Join(h.dir, "tack.yml") }

func (h *harness) options() engine.Options {
	return engine.Options{ConfigPath: h.configPath(), Console: h.console, Signals: h.signals}
}

func (h *harness) deploy(change ...func(*engine.DeployOptions)) int {
	h.t.Helper()
	opts := engine.DeployOptions{Options: h.options()}
	for _, c := range change {
		c(&opts)
	}
	return engine.Deploy(opts)
}

// commit remplace des fichiers du projet et renvoie le tag du nouveau commit.
func (h *harness) commit(files map[string]string) string {
	h.t.Helper()
	return testutil.Commit(h.t, h.dir, files, "change")[:7]
}

func (h *harness) tag() string {
	return testutil.Git(h.t, h.dir, "rev-parse", "--short=7", "HEAD")
}

func (h *harness) store() *state.Store { return state.New(h.root, h.name) }

func (h *harness) records() []*state.Record {
	h.t.Helper()
	records, err := h.store().List()
	if err != nil {
		h.t.Fatal(err)
	}
	return records
}

func (h *harness) last() *state.Record {
	h.t.Helper()
	records := h.records()
	if len(records) == 0 {
		h.t.Fatal("aucun enregistrement")
	}
	return records[0]
}

func (h *harness) logOf(id string) string {
	h.t.Helper()
	data, err := os.ReadFile(h.store().LogPath(id))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

// mark lit la trace laissée par une étape dans $MARKS.
func (h *harness) mark(name string) string {
	data, _ := os.ReadFile(filepath.Join(h.marks, name))
	return strings.TrimSpace(string(data))
}

// waitMark attend qu'une étape ait créé $MARKS/name.
func (h *harness) waitMark(name string) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(h.marks, name)); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Errorf("l'étape n'a pas créé %s", name)
}

// interruptWhen envoie SIGINT dès que $MARKS/name existe.
func (h *harness) interruptWhen(name string) {
	go func() {
		h.waitMark(name)
		h.signals <- syscall.SIGINT
	}()
}

func (h *harness) assertStatus(code, wantCode int, wantStatus, wantReason string) *state.Record {
	h.t.Helper()
	rec := h.last()
	if code != wantCode || rec.Status != wantStatus || rec.Reason != wantReason {
		h.t.Fatalf("code %d, %s (%s) ; attendu code %d, %s (%s)\nconsole :\n%s",
			code, rec.Status, rec.Reason, wantCode, wantStatus, wantReason, h.console.String())
	}
	return rec
}

func (h *harness) assertUnlocked() {
	h.t.Helper()
	lock, err := h.store().TryLock()
	if err != nil {
		h.t.Fatalf("verrou non libéré : %v", err)
	}
	_ = lock.Release()
}

// syncBuffer est un tampon partagé entre goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// webhook reçoit les notifications du canal webhook.
type webhook struct {
	mu     sync.Mutex
	bodies []string
}

// newWebhook démarre un récepteur et exporte son URL dans $HOOK.
func newWebhook(t *testing.T) *webhook {
	w := &webhook{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.bodies = append(w.bodies, string(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("HOOK", srv.URL)
	return w
}

// events renvoie les champs event des notifications reçues, dans l'ordre.
func (w *webhook) events(t *testing.T) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var events []string
	for _, body := range w.bodies {
		events = append(events, decode(t, body)["event"].(string))
	}
	return events
}

func (w *webhook) payload(t *testing.T, event string) map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, body := range w.bodies {
		if p := decode(t, body); p["event"] == event {
			return p
		}
	}
	t.Fatalf("aucune notification %s", event)
	return nil
}

func (w *webhook) all() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.bodies, "\n")
}

func decode(t *testing.T, body string) map[string]any {
	var p map[string]any
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("notification illisible : %v\n%s", err, body)
	}
	return p
}

// notifyHook est le bloc notify des tests : tous les événements vers $HOOK.
const notifyHook = `
notify:
  on: [started, succeeded, failed, rolled_back, rollback_failed, aborted]
  channels:
    - type: webhook
      url: ${HOOK}
`
