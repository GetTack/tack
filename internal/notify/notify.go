// Package notify envoie les notifications de déploiement : Discord, Slack,
// Telegram, ntfy et webhook générique signé.
//
// Un envoi ne bloque jamais le déploiement et n'en change jamais l'issue :
// un échec devient un avertissement.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/logx"
	"github.com/gettack/tack/internal/state"
)

// Politique d'envoi : 5 s par tentative, deux nouvelles tentatives après
// 1 s puis 3 s. Au pire, un canal ajoute 5+1+5+3+5 = 19 s.
const attemptTimeout = 5 * time.Second

var defaultRetryDelays = []time.Duration{time.Second, 3 * time.Second}

// telegramAPI est l'API Telegram (remplacée dans les tests du paquet).
var telegramAPI = "https://api.telegram.org"

// Limites de longueur des messages, en caractères.
const (
	discordMaxLen  = 2000
	telegramMaxLen = 4096
)

// Dispatcher envoie les événements aux canaux du projet, en parallèle.
type Dispatcher struct {
	channels    []channel
	mask        *logx.Masker
	client      *http.Client
	retryDelays []time.Duration

	wg       sync.WaitGroup
	mu       sync.Mutex
	warnings []string
}

type channel struct {
	config.ChannelSpec
	events []string
	label  string
}

// New prépare les canaux de n, champs interpolés avec lookup.
func New(n config.Notify, lookup func(string) (string, bool), mask *logx.Masker) (*Dispatcher, error) {
	d := &Dispatcher{
		mask:        mask,
		client:      &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}},
		retryDelays: defaultRetryDelays,
	}
	for i, c := range n.Channels {
		spec := c.ChannelSpec
		for _, field := range []*string{&spec.URL, &spec.BotToken, &spec.ChatID, &spec.Topic, &spec.Token, &spec.Secret} {
			value, err := config.Interpolate(*field, lookup)
			if err != nil {
				return nil, fmt.Errorf("channel %d (%s): %w", i+1, spec.Type, err)
			}
			*field = value
		}
		d.channels = append(d.channels, channel{
			ChannelSpec: spec,
			events:      c.Events,
			label:       fmt.Sprintf("channel %d (%s)", i+1, spec.Type),
		})
	}
	return d, nil
}

// Notify envoie event aux canaux abonnés, en arrière-plan. Le message est
// construit immédiatement : rec peut changer ensuite.
func (d *Dispatcher) Notify(event string, rec *state.Record) {
	msg, err := buildMessage(event, rec, d.mask)
	if err != nil {
		d.warn(fmt.Sprintf("notification %s not built: %v", event, err))
		return
	}
	d.dispatch(msg)
}

// NotifyPush annonce un nouveau commit aux canaux abonnés, en arrière-plan.
func (d *Dispatcher) NotifyPush(p Push) {
	msg, err := pushMessage(p, d.mask)
	if err != nil {
		d.warn(fmt.Sprintf("notification %s not built: %v", config.EventPush, err))
		return
	}
	d.dispatch(msg)
}

func (d *Dispatcher) dispatch(msg message) {
	for _, ch := range d.channels {
		if !slices.Contains(ch.events, msg.event) {
			continue
		}
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			if err := d.deliver(ch, msg); err != nil {
				d.warn(fmt.Sprintf("notification %s not sent (%s): %v", msg.event, ch.label, err))
			}
		}()
	}
}

// Wait attend la fin des envois en cours et renvoie les avertissements.
func (d *Dispatcher) Wait() []string {
	d.wg.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	warnings := d.warnings
	d.warnings = nil
	return warnings
}

func (d *Dispatcher) warn(msg string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.warnings = append(d.warnings, d.mask.Mask(msg))
}

// TestResult est le résultat de l'envoi de test d'un canal.
type TestResult struct {
	Channel string
	Err     error
}

// Test envoie un message de test à chaque canal, quel que soit son filtre.
func (d *Dispatcher) Test(project, host string) []TestResult {
	msg, err := testMessage(project, host)
	results := make([]TestResult, len(d.channels))
	var wg sync.WaitGroup
	for i, ch := range d.channels {
		results[i].Channel = ch.label
		if err != nil {
			results[i].Err = err
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := d.deliver(ch, msg); err != nil {
				results[i].Err = errors.New(d.mask.Mask(err.Error()))
			}
		}()
	}
	wg.Wait()
	return results
}

// statusError est une réponse HTTP hors 2xx.
type statusError struct {
	code int
}

func (e *statusError) Error() string { return fmt.Sprintf("HTTP response %d", e.code) }

// permanentError est un échec qu'une nouvelle tentative ne corrigerait pas
// (URL invalide après interpolation, type de canal inconnu).
type permanentError struct {
	msg string
}

func (e *permanentError) Error() string { return e.msg }

// retryable indique un échec temporaire : réseau, 429 ou 5xx.
func retryable(err error) bool {
	var permanent *permanentError
	var se *statusError
	switch {
	case errors.As(err, &permanent):
		return false
	case errors.As(err, &se):
		return se.code == http.StatusTooManyRequests || se.code >= 500
	default:
		return true
	}
}

func (d *Dispatcher) deliver(ch channel, msg message) error {
	for attempt := 0; ; attempt++ {
		err := d.send(ch, msg)
		if err == nil || !retryable(err) || attempt == len(d.retryDelays) {
			return err
		}
		time.Sleep(d.retryDelays[attempt])
	}
}

func (d *Dispatcher) send(ch channel, msg message) error {
	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	req, err := ch.request(ctx, msg)
	var urlErr *url.Error
	switch {
	case errors.As(err, &urlErr):
		// L'erreur d'origine n'est pas gardée : elle cite l'URL, qui peut
		// contenir un secret.
		return &permanentError{msg: "invalid URL"}
	case err != nil:
		return &permanentError{msg: err.Error()}
	case req.URL.Scheme != "http" && req.URL.Scheme != "https", req.URL.Host == "":
		return &permanentError{msg: "invalid URL: expected http:// or https:// followed by a host"}
	}
	req.Header.Set("User-Agent", "tack")
	resp, err := d.client.Do(req)
	if err != nil {
		// L'URL est retirée du message : elle contient souvent un secret
		// (webhook Discord, jeton Telegram).
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{code: resp.StatusCode}
	}
	return nil
}

func (ch channel) request(ctx context.Context, msg message) (*http.Request, error) {
	switch ch.Type {
	case "discord":
		return jsonRequest(ctx, ch.URL, map[string]string{"content": truncate(msg.text, discordMaxLen)})
	case "slack":
		return jsonRequest(ctx, ch.URL, map[string]string{"text": msg.text})
	case "telegram":
		return jsonRequest(ctx, telegramAPI+"/bot"+ch.BotToken+"/sendMessage",
			map[string]string{"chat_id": ch.ChatID, "text": truncate(msg.text, telegramMaxLen)})
	case "ntfy":
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			strings.TrimRight(ch.URL, "/")+"/"+url.PathEscape(ch.Topic), strings.NewReader(msg.text))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Title", mime.BEncoding.Encode("UTF-8", msg.title))
		req.Header.Set("Priority", msg.priority)
		if ch.Token != "" {
			req.Header.Set("Authorization", "Bearer "+ch.Token)
		}
		return req, nil
	case "webhook":
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, bytes.NewReader(msg.payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Tack-Event", msg.event)
		if ch.Secret != "" {
			req.Header.Set("X-Tack-Signature", Sign([]byte(ch.Secret), msg.payload))
		}
		return req, nil
	default:
		return nil, fmt.Errorf("unknown channel type \"%s\"", ch.Type)
	}
}

// Sign renvoie la signature d'un corps de webhook : sha256=<HMAC-SHA256 hex>.
// Le récepteur la recalcule et la compare en temps constant.
func Sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func jsonRequest(ctx context.Context, target string, body any) (*http.Request, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
