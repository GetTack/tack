package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

var noSecrets = logx.NewMasker(nil)

// received est une requête reçue par un faux canal.
type received struct {
	method string
	path   string
	header http.Header
	body   []byte
	at     time.Time
}

// recorder est un faux canal qui enregistre les requêtes et répond avec les
// statuts donnés, dans l'ordre ; le dernier se répète (200 si aucun).
type recorder struct {
	url  string
	mu   sync.Mutex
	reqs []received
}

func newRecorder(t *testing.T, statuses ...int) *recorder {
	t.Helper()
	r := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("lecture du corps : %v", err)
		}
		r.mu.Lock()
		n := len(r.reqs)
		r.reqs = append(r.reqs, received{req.Method, req.URL.Path, req.Header.Clone(), body, time.Now()})
		r.mu.Unlock()
		status := http.StatusOK
		if len(statuses) > 0 {
			status = statuses[min(n, len(statuses)-1)]
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

func (r *recorder) requests() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.reqs)
}

// only renvoie l'unique requête reçue par r.
func only(t *testing.T, r *recorder) received {
	t.Helper()
	reqs := r.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requêtes reçues, 1 attendue", len(reqs))
	}
	return reqs[0]
}

// blockingServer est un faux canal qui garde chaque requête ouverte jusqu'à
// release ou jusqu'à l'abandon du client, et signale chaque arrivée.
type blockingServer struct {
	url     string
	arrived chan struct{}
	release func()
}

func newBlockingServer(t *testing.T) *blockingServer {
	t.Helper()
	released := make(chan struct{})
	b := &blockingServer{
		arrived: make(chan struct{}, 10),
		release: sync.OnceFunc(func() { close(released) }),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.arrived <- struct{}{}
		select {
		case <-released:
		case <-r.Context().Done():
		}
	}))
	// Ordre inverse à l'exécution : libérer les requêtes avant de fermer.
	t.Cleanup(srv.Close)
	t.Cleanup(b.release)
	b.url = srv.URL
	return b
}

// closedAddr renvoie une adresse locale où plus rien n'écoute.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func noVars(string) (string, bool) { return "", false }

func subscribed(spec config.ChannelSpec, events ...string) config.Channel {
	return config.Channel{ChannelSpec: spec, Events: events}
}

func slackAt(url string) config.ChannelSpec   { return config.ChannelSpec{Type: "slack", URL: url} }
func webhookAt(url string) config.ChannelSpec { return config.ChannelSpec{Type: "webhook", URL: url} }

// newDispatcher crée un Dispatcher sans variables, avec des délais de nouvelle
// tentative de 1 ms pour garder les tests rapides.
func newDispatcher(t *testing.T, mask *logx.Masker, channels ...config.Channel) *Dispatcher {
	t.Helper()
	d, err := New(config.Notify{Channels: channels}, noVars, mask)
	if err != nil {
		t.Fatalf("New : %v", err)
	}
	d.retryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	return d
}

func useTelegramAPI(t *testing.T, url string) {
	t.Helper()
	previous := telegramAPI
	telegramAPI = url
	t.Cleanup(func() { telegramAPI = previous })
}

// deliverOne notifie event à un canal unique abonné à tout, pointé vers un
// faux serveur, et renvoie la requête reçue.
func deliverOne(t *testing.T, spec config.ChannelSpec, event string, rec *state.Record, mask *logx.Masker) received {
	t.Helper()
	r := newRecorder(t)
	if spec.Type == "telegram" {
		useTelegramAPI(t, r.url)
	} else {
		spec.URL = r.url
	}
	d := newDispatcher(t, mask, subscribed(spec, config.Events...))
	d.Notify(event, rec)
	if warnings := d.Wait(); len(warnings) > 0 {
		t.Fatalf("avertissements inattendus : %q", warnings)
	}
	return only(t, r)
}

func decodeJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("corps JSON invalide : %v\n%s", err, data)
	}
	return v
}

func stringField(t *testing.T, data []byte, key string) string {
	t.Helper()
	s, ok := decodeJSON(t, data)[key].(string)
	if !ok {
		t.Fatalf("champ texte %q absent de %s", key, data)
	}
	return s
}

func assertJSONPost(t *testing.T, req received) {
	t.Helper()
	if req.method != http.MethodPost {
		t.Errorf("méthode %s, POST attendu", req.method)
	}
	if ct := req.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type %q, application/json attendu", ct)
	}
}

func TestNotifySendsOnlyToSubscribedChannels(t *testing.T) {
	all := newRecorder(t)
	failedOnly := newRecorder(t)
	startedOnly := newRecorder(t)
	defaults := newRecorder(t)
	d := newDispatcher(t, noSecrets,
		subscribed(webhookAt(all.url), config.Events...),
		subscribed(webhookAt(failedOnly.url), config.EventFailed),
		subscribed(webhookAt(startedOnly.url), config.EventStarted),
		subscribed(webhookAt(defaults.url), config.DefaultEvents...),
	)
	for _, event := range config.Events {
		if event == config.EventPush {
			d.NotifyPush(Push{Project: "shop", Remote: "origin", Branch: "main", SHA: "a1b2c3d4e5f6", Host: "prod-1"})
		} else {
			d.Notify(event, recordFor(t, event))
		}
		if warnings := d.Wait(); len(warnings) > 0 {
			t.Fatalf("avertissements inattendus : %q", warnings)
		}
	}

	cases := []struct {
		name string
		r    *recorder
		want []string
	}{
		{"tous", all, config.Events},
		{"failed seul", failedOnly, []string{config.EventFailed}},
		{"started seul", startedOnly, []string{config.EventStarted}},
		{"par défaut", defaults, config.DefaultEvents},
	}
	for _, c := range cases {
		var got []string
		for _, req := range c.r.requests() {
			got = append(got, req.header.Get("X-Tack-Event"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("canal %s : événements %q, attendus %q", c.name, got, c.want)
		}
	}
}

func TestNotifyReturnsBeforeDeliveryCompletes(t *testing.T) {
	srv := newBlockingServer(t)
	d := newDispatcher(t, noSecrets, subscribed(slackAt(srv.url), config.Events...))

	start := time.Now()
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("Notify a bloqué %s pendant l'envoi", elapsed)
	}
	select {
	case <-srv.arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("aucune requête reçue")
	}
	srv.release()
	if warnings := d.Wait(); len(warnings) > 0 {
		t.Errorf("avertissements inattendus : %q", warnings)
	}
}

func TestChannelsAreNotifiedInParallel(t *testing.T) {
	a := newBlockingServer(t)
	b := newBlockingServer(t)
	d := newDispatcher(t, noSecrets,
		subscribed(slackAt(a.url), config.Events...),
		subscribed(slackAt(b.url), config.Events...),
	)

	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	// Chaque serveur garde sa requête ouverte : les deux ne reçoivent la leur
	// avant libération que si les envois sont simultanés.
	for _, srv := range []*blockingServer{a, b} {
		select {
		case <-srv.arrived:
		case <-time.After(3 * time.Second):
			t.Fatal("les canaux n'ont pas été contactés en parallèle")
		}
	}
	a.release()
	b.release()
	if warnings := d.Wait(); len(warnings) > 0 {
		t.Errorf("avertissements inattendus : %q", warnings)
	}
}

func TestRetryPolicyByStatusCode(t *testing.T) {
	cases := []struct {
		status   int
		attempts int
	}{
		{http.StatusOK, 1},
		{http.StatusNoContent, 1},
		{http.StatusBadRequest, 1},
		{http.StatusUnauthorized, 1},
		{http.StatusForbidden, 1},
		{http.StatusNotFound, 1},
		{http.StatusTooManyRequests, 3},
		{http.StatusInternalServerError, 3},
		{http.StatusBadGateway, 3},
		{http.StatusServiceUnavailable, 3},
	}
	for _, c := range cases {
		t.Run(strconv.Itoa(c.status), func(t *testing.T) {
			r := newRecorder(t, c.status)
			d := newDispatcher(t, noSecrets, subscribed(webhookAt(r.url), config.Events...))
			d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
			warnings := d.Wait()

			if got := len(r.requests()); got != c.attempts {
				t.Errorf("%d tentatives, %d attendues", got, c.attempts)
			}
			wantWarnings := 1
			if c.status < 300 {
				wantWarnings = 0
			}
			if len(warnings) != wantWarnings {
				t.Errorf("avertissements %q, %d attendu(s)", warnings, wantWarnings)
			}
		})
	}
}

func TestRetryThatSucceedsLeavesNoWarning(t *testing.T) {
	r := newRecorder(t, http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusOK)
	d := newDispatcher(t, noSecrets, subscribed(webhookAt(r.url), config.Events...))
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	warnings := d.Wait()

	if got := len(r.requests()); got != 3 {
		t.Errorf("%d tentatives, 3 attendues", got)
	}
	if len(warnings) > 0 {
		t.Errorf("avertissements inattendus : %q", warnings)
	}
}

func TestRetriesWaitOneThenThreeSeconds(t *testing.T) {
	t.Parallel()
	r := newRecorder(t, http.StatusInternalServerError)
	d, err := New(config.Notify{Channels: []config.Channel{subscribed(webhookAt(r.url), config.Events...)}}, noVars, noSecrets)
	if err != nil {
		t.Fatal(err)
	}
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	warnings := d.Wait()

	reqs := r.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d tentatives, 3 attendues", len(reqs))
	}
	for i, want := range []time.Duration{time.Second, 3 * time.Second} {
		if gap := reqs[i+1].at.Sub(reqs[i].at); gap < want || gap > want+time.Second {
			t.Errorf("délai avant la tentative %d : %s, %s attendu", i+2, gap, want)
		}
	}
	if len(warnings) != 1 {
		t.Errorf("avertissements %q, 1 attendu", warnings)
	}
}

func TestUnreachableChannelWarnsWithinTwentySeconds(t *testing.T) {
	t.Parallel()
	const token = "tok-unreachable-0042"
	target := "http://" + closedAddr(t) + "/hooks/" + token
	d, err := New(config.Notify{Channels: []config.Channel{subscribed(webhookAt(target), config.Events...)}}, noVars, noSecrets)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	warnings := d.Wait()
	elapsed := time.Since(start)

	if elapsed >= 20*time.Second {
		t.Errorf("Wait a rendu la main après %s, moins de 20 s attendu", elapsed)
	}
	// Connexion refusée = erreur réseau : deux nouvelles tentatives, après 1 s puis 3 s.
	if elapsed < 4*time.Second {
		t.Errorf("Wait a rendu la main après %s : les nouvelles tentatives n'ont pas eu lieu", elapsed)
	}
	if len(warnings) != 1 {
		t.Fatalf("avertissements %q, 1 attendu", warnings)
	}
	if strings.Contains(warnings[0], token) {
		t.Errorf("l'avertissement cite l'URL : %q", warnings[0])
	}
}

func TestAttemptTimesOutAfterFiveSeconds(t *testing.T) {
	t.Parallel()
	srv := newBlockingServer(t)
	d := newDispatcher(t, noSecrets, subscribed(slackAt(srv.url), config.Events...))
	d.retryDelays = nil

	start := time.Now()
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	warnings := d.Wait()

	if elapsed := time.Since(start); elapsed < 5*time.Second || elapsed > 7*time.Second {
		t.Errorf("tentative abandonnée après %s, 5 s attendues", elapsed)
	}
	if len(warnings) != 1 {
		t.Errorf("avertissements %q, 1 attendu", warnings)
	}
}

func TestInvalidURLIsNotRetriedNorQuoted(t *testing.T) {
	const token = "tok-invalid-0042"
	cases := []struct{ name, url string }{
		{"espace dans l'hôte", "https://hooks example.invalid/" + token},
		{"caractère de contrôle", "https://hooks.example.invalid/" + token + "\n"},
		{"schéma absent", "hooks.example.invalid/" + token},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			const delay = 300 * time.Millisecond
			d := newDispatcher(t, noSecrets, subscribed(webhookAt(c.url), config.Events...))
			d.retryDelays = []time.Duration{delay, delay}

			start := time.Now()
			d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
			warnings := d.Wait()

			if elapsed := time.Since(start); elapsed >= delay {
				t.Errorf("URL invalide réessayée : Wait a rendu la main après %s", elapsed)
			}
			if len(warnings) != 1 {
				t.Fatalf("avertissements %q, 1 attendu", warnings)
			}
			if strings.Contains(warnings[0], token) {
				t.Errorf("l'avertissement cite l'URL : %q", warnings[0])
			}
			results := d.Test("shop", "prod-1")
			if results[0].Err == nil {
				t.Fatal("Test : erreur attendue")
			}
			if strings.Contains(results[0].Err.Error(), token) {
				t.Errorf("l'erreur de Test cite l'URL : %q", results[0].Err)
			}
		})
	}
}

func TestWarningsAndTestErrorsAreMasked(t *testing.T) {
	const secret = "s3cr3t-reflected-0042"
	// net/http cite un en-tête Location invalide dans son erreur : le serveur
	// fait ainsi apparaître le secret dans l'avertissement.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://[::1/"+secret)
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	channel := subscribed(webhookAt(srv.URL), config.Events...)

	unmasked := newDispatcher(t, noSecrets, channel)
	unmasked.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	if w := unmasked.Wait(); len(w) != 1 || !strings.Contains(w[0], secret) {
		t.Fatalf("prérequis : sans masquage, l'avertissement devrait citer le secret ; obtenu %q", w)
	}

	d := newDispatcher(t, logx.NewMasker([]string{secret}), channel)
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	warnings := d.Wait()
	if len(warnings) != 1 {
		t.Fatalf("avertissements %q, 1 attendu", warnings)
	}
	if strings.Contains(warnings[0], secret) || !strings.Contains(warnings[0], "***") {
		t.Errorf("avertissement non masqué : %q", warnings[0])
	}
	results := d.Test("shop", "prod-1")
	if results[0].Err == nil {
		t.Fatal("Test : erreur attendue")
	}
	if strings.Contains(results[0].Err.Error(), secret) {
		t.Errorf("erreur de Test non masquée : %q", results[0].Err)
	}
}

func TestDiscordPostsContentJSON(t *testing.T) {
	req := deliverOne(t, config.ChannelSpec{Type: "discord"}, config.EventSucceeded, recordFor(t, config.EventSucceeded), noSecrets)
	assertJSONPost(t, req)
	body := decodeJSON(t, req.body)
	if len(body) != 1 {
		t.Errorf("champs %v, seul content attendu", body)
	}
	if content := stringField(t, req.body, "content"); !strings.HasPrefix(content, "[OK] ") {
		t.Errorf("content ne commence pas par [OK] :\n%s", content)
	}
}

func TestDiscordContentIsAtMost2000Characters(t *testing.T) {
	cases := []struct{ name, unit string }{{"ascii", "x"}, {"multioctet", "é"}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := recordFor(t, config.EventFailed)
			rec.Error = strings.Repeat(c.unit, 5000)
			req := deliverOne(t, config.ChannelSpec{Type: "discord"}, config.EventFailed, rec, noSecrets)
			content := stringField(t, req.body, "content")

			if n := utf8.RuneCountInString(content); n > 2000 {
				t.Errorf("content de %d caractères, 2000 au plus attendus", n)
			}
			if !utf8.ValidString(content) {
				t.Error("content n'est pas de l'UTF-8 valide")
			}
			if !strings.HasPrefix(content, "[FAILED] ") {
				t.Errorf("content tronqué au début : %.80q", content)
			}
		})
	}
}

func TestSlackPostsTextJSON(t *testing.T) {
	req := deliverOne(t, config.ChannelSpec{Type: "slack"}, config.EventFailed, recordFor(t, config.EventFailed), noSecrets)
	assertJSONPost(t, req)
	if body := decodeJSON(t, req.body); len(body) != 1 {
		t.Errorf("champs %v, seul text attendu", body)
	}
	if text := stringField(t, req.body, "text"); !strings.HasPrefix(text, "[FAILED] ") {
		t.Errorf("text ne commence pas par [FAILED] :\n%s", text)
	}
}

func TestTelegramPostsChatIDAndTextToBotEndpoint(t *testing.T) {
	spec := config.ChannelSpec{Type: "telegram", BotToken: "123456:AAbb-cc_dd", ChatID: "-1001234567"}
	req := deliverOne(t, spec, config.EventRolledBack, recordFor(t, config.EventRolledBack), noSecrets)
	assertJSONPost(t, req)

	if want := "/bot123456:AAbb-cc_dd/sendMessage"; req.path != want {
		t.Errorf("chemin %q, %q attendu", req.path, want)
	}
	if chatID := decodeJSON(t, req.body)["chat_id"]; chatID != "-1001234567" {
		t.Errorf("chat_id = %#v, \"-1001234567\" attendu", chatID)
	}
	if text := stringField(t, req.body, "text"); !strings.HasPrefix(text, "[ROLLBACK] ") {
		t.Errorf("text ne commence pas par [ROLLBACK] :\n%s", text)
	}
}

func TestNtfyPostsTextToTopicWithHeaders(t *testing.T) {
	spec := config.ChannelSpec{Type: "ntfy", Topic: "deploys", Token: "tk_0123456789"}
	req := deliverOne(t, spec, config.EventFailed, recordFor(t, config.EventFailed), noSecrets)

	if req.method != http.MethodPost {
		t.Errorf("méthode %s, POST attendu", req.method)
	}
	if req.path != "/deploys" {
		t.Errorf("chemin %q, /deploys attendu", req.path)
	}
	if !strings.HasPrefix(string(req.body), "[FAILED] ") {
		t.Errorf("corps ne commençant pas par [FAILED] :\n%s", req.body)
	}
	if got := req.header.Get("Authorization"); got != "Bearer tk_0123456789" {
		t.Errorf("Authorization = %q, \"Bearer tk_0123456789\" attendu", got)
	}

	raw := req.header.Get("Title")
	if strings.ContainsFunc(raw, func(r rune) bool { return r > 0x7f }) {
		t.Errorf("Title non ASCII, encodage RFC 2047 attendu : %q", raw)
	}
	title, err := new(mime.WordDecoder).DecodeHeader(raw)
	if err != nil {
		t.Fatalf("Title %q non décodable : %v", raw, err)
	}
	if !strings.HasPrefix(title, "[FAILED] shop") {
		t.Errorf("Title décodé %q, « [FAILED] shop… » attendu", title)
	}
}

func TestNtfyOmitsAuthorizationWithoutToken(t *testing.T) {
	req := deliverOne(t, config.ChannelSpec{Type: "ntfy", Topic: "deploys"}, config.EventFailed, recordFor(t, config.EventFailed), noSecrets)
	if got := req.header.Get("Authorization"); got != "" {
		t.Errorf("Authorization = %q, absent attendu", got)
	}
}

func TestWebhookPostsJSONWithEventHeader(t *testing.T) {
	req := deliverOne(t, config.ChannelSpec{Type: "webhook"}, config.EventRollbackFailed, recordFor(t, config.EventRollbackFailed), noSecrets)
	assertJSONPost(t, req)
	if got := req.header.Get("X-Tack-Event"); got != config.EventRollbackFailed {
		t.Errorf("X-Tack-Event = %q, %q attendu", got, config.EventRollbackFailed)
	}
	if got := stringField(t, req.body, "event"); got != config.EventRollbackFailed {
		t.Errorf("event = %q, %q attendu", got, config.EventRollbackFailed)
	}
}

func TestWebhookWithoutSecretIsNotSigned(t *testing.T) {
	req := deliverOne(t, config.ChannelSpec{Type: "webhook"}, config.EventFailed, recordFor(t, config.EventFailed), noSecrets)
	if got := req.header.Get("X-Tack-Signature"); got != "" {
		t.Errorf("X-Tack-Signature = %q, absent attendu", got)
	}
}

func TestWebhookSignsBodyWithHMAC(t *testing.T) {
	const secret = "whsec-0123456789"
	req := deliverOne(t, config.ChannelSpec{Type: "webhook", Secret: secret}, config.EventFailed, recordFor(t, config.EventFailed), noSecrets)

	sig := req.header.Get("X-Tack-Signature")
	digest, ok := strings.CutPrefix(sig, "sha256=")
	if !ok {
		t.Fatalf("X-Tack-Signature = %q, préfixe sha256= attendu", sig)
	}
	got, err := hex.DecodeString(digest)
	if err != nil {
		t.Fatalf("X-Tack-Signature = %q, hexadécimal attendu : %v", sig, err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(req.body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		t.Errorf("X-Tack-Signature = %q ne correspond pas au HMAC-SHA256 du corps", sig)
	}
	if want := Sign([]byte(secret), req.body); sig != want {
		t.Errorf("X-Tack-Signature = %q, Sign donne %q", sig, want)
	}
}

func TestNewInterpolatesChannelFields(t *testing.T) {
	tg := newRecorder(t)
	useTelegramAPI(t, tg.url)
	nt := newRecorder(t)
	wh := newRecorder(t)
	vars := map[string]string{
		"TG_TOKEN": "111:tg-token", "TG_CHAT": "4242",
		"NTFY_URL": nt.url, "NTFY_TOPIC": "alerts", "NTFY_TOKEN": "tk_ntfy_0042",
		"WH_URL": wh.url, "WH_SECRET": "whsec-interpolated",
	}
	lookup := func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
	n := config.Notify{Channels: []config.Channel{
		subscribed(config.ChannelSpec{Type: "telegram", BotToken: "${TG_TOKEN}", ChatID: "${TG_CHAT}"}, config.Events...),
		subscribed(config.ChannelSpec{Type: "ntfy", URL: "${NTFY_URL}", Topic: "${NTFY_TOPIC}", Token: "${NTFY_TOKEN}"}, config.Events...),
		subscribed(config.ChannelSpec{Type: "webhook", URL: "${WH_URL}/hook", Secret: "${WH_SECRET}"}, config.Events...),
	}}
	d, err := New(n, lookup, noSecrets)
	if err != nil {
		t.Fatalf("New : %v", err)
	}
	d.retryDelays = nil
	d.Notify(config.EventFailed, recordFor(t, config.EventFailed))
	if warnings := d.Wait(); len(warnings) > 0 {
		t.Fatalf("avertissements inattendus : %q", warnings)
	}

	tgReq := only(t, tg)
	if tgReq.path != "/bot111:tg-token/sendMessage" {
		t.Errorf("telegram : chemin %q, bot_token non interpolé", tgReq.path)
	}
	if chatID := decodeJSON(t, tgReq.body)["chat_id"]; chatID != "4242" {
		t.Errorf("telegram : chat_id = %#v, chat_id non interpolé", chatID)
	}
	ntReq := only(t, nt)
	if ntReq.path != "/alerts" {
		t.Errorf("ntfy : chemin %q, topic non interpolé", ntReq.path)
	}
	if got := ntReq.header.Get("Authorization"); got != "Bearer tk_ntfy_0042" {
		t.Errorf("ntfy : Authorization = %q, token non interpolé", got)
	}
	whReq := only(t, wh)
	if whReq.path != "/hook" {
		t.Errorf("webhook : chemin %q, url non interpolée", whReq.path)
	}
	if got, want := whReq.header.Get("X-Tack-Signature"), Sign([]byte("whsec-interpolated"), whReq.body); got != want {
		t.Errorf("webhook : signature %q, %q attendue (secret non interpolé)", got, want)
	}
}

func TestNewRejectsUnknownVariable(t *testing.T) {
	cases := []struct {
		field string
		set   func(*config.ChannelSpec)
	}{
		{"url", func(s *config.ChannelSpec) { s.URL = "https://hooks.example.invalid/${MISSING_VAR}" }},
		{"bot_token", func(s *config.ChannelSpec) { s.BotToken = "${MISSING_VAR}" }},
		{"chat_id", func(s *config.ChannelSpec) { s.ChatID = "${MISSING_VAR}" }},
		{"topic", func(s *config.ChannelSpec) { s.Topic = "${MISSING_VAR}" }},
		{"token", func(s *config.ChannelSpec) { s.Token = "${MISSING_VAR}" }},
		{"secret", func(s *config.ChannelSpec) { s.Secret = "${MISSING_VAR}" }},
	}
	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			spec := webhookAt("https://hooks.example.invalid")
			c.set(&spec)
			_, err := New(config.Notify{Channels: []config.Channel{subscribed(spec, config.Events...)}}, noVars, noSecrets)
			if err == nil {
				t.Fatal("erreur attendue pour une variable inconnue")
			}
			if !strings.Contains(err.Error(), "MISSING_VAR") {
				t.Errorf("l'erreur ne nomme pas la variable : %v", err)
			}
		})
	}
}

func TestTestSendsToEveryChannelRegardlessOfFilter(t *testing.T) {
	startedOnly := newRecorder(t)
	unsubscribed := newRecorder(t)
	failing := newRecorder(t, http.StatusInternalServerError)
	d := newDispatcher(t, noSecrets,
		subscribed(slackAt(startedOnly.url), config.EventStarted),
		subscribed(webhookAt(unsubscribed.url)),
		subscribed(slackAt(failing.url), config.Events...),
	)

	results := d.Test("shop", "prod-1")

	if len(results) != 3 {
		t.Fatalf("%d résultats, 3 attendus (un par canal)", len(results))
	}
	for i, r := range []*recorder{startedOnly, unsubscribed, failing} {
		if len(r.requests()) == 0 {
			t.Errorf("canal %d non contacté", i+1)
		}
	}
	if results[0].Err != nil || results[1].Err != nil {
		t.Errorf("erreurs inattendues : %v, %v", results[0].Err, results[1].Err)
	}
	if results[2].Err == nil {
		t.Error("canal en échec : erreur attendue")
	}
	labels := map[string]bool{}
	for _, r := range results {
		labels[r.Channel] = true
	}
	if len(labels) != 3 || labels[""] {
		t.Errorf("canaux mal identifiés : %+v", results)
	}
	text := stringField(t, only(t, startedOnly).body, "text")
	if !strings.Contains(text, "shop") || !strings.Contains(text, "prod-1") {
		t.Errorf("le message de test ne cite pas le projet et l'hôte :\n%s", text)
	}
}
