// Package logx écrit le log d'un déploiement et la sortie console, en
// masquant les secrets.
package logx

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// minSecretLen est la longueur minimale d'une valeur masquée : en dessous,
// le masquage remplacerait des fragments de texte ordinaires.
const minSecretLen = 6

// TailLines est le nombre de lignes de sortie gardées pour l'affichage d'un
// échec.
const TailLines = 20

// Masker remplace les valeurs secrètes par ***. C'est une protection de
// dernier recours : une valeur transformée (base64, découpée) passe.
type Masker struct {
	r *strings.Replacer
}

// NewMasker masque les valeurs d'au moins 6 caractères, les plus longues
// d'abord (une valeur qui en contient une autre est masquée en entier).
func NewMasker(values []string) *Masker {
	var secrets []string
	for _, v := range values {
		if len(v) >= minSecretLen && !slices.Contains(secrets, v) {
			secrets = append(secrets, v)
		}
	}
	if len(secrets) == 0 {
		return &Masker{}
	}
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(secrets))
	for _, s := range secrets {
		pairs = append(pairs, s, "***")
	}
	return &Masker{r: strings.NewReplacer(pairs...)}
}

// Mask renvoie s avec les secrets remplacés.
func (m *Masker) Mask(s string) string {
	if m == nil || m.r == nil {
		return s
	}
	return m.r.Replace(s)
}

// Logger écrit dans le fichier de log (horodaté, masqué) et sur la console
// (masquée). Les erreurs d'écriture console sont ignorées : une session SSH
// coupée ne doit pas interrompre un déploiement.
type Logger struct {
	mu      sync.Mutex
	file    io.Writer
	console io.Writer
	verbose bool
	mask    *Masker
	now     func() time.Time
}

// New crée un logger. file peut être nil tant que le log n'existe pas. En
// mode verbose, la sortie des commandes est recopiée sur la console.
func New(file, console io.Writer, mask *Masker, verbose bool) *Logger {
	return &Logger{file: file, console: console, verbose: verbose, mask: mask, now: time.Now}
}

// SetFile branche le fichier de log.
func (l *Logger) SetFile(file io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.file = file
}

// Mask expose le masquage du logger.
func (l *Logger) Mask(s string) string { return l.mask.Mask(s) }

// Print écrit s tel quel sur la console, masqué.
func (l *Logger) Print(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = io.WriteString(l.console, l.mask.Mask(s))
}

// Event écrit un message de tack dans le log, rattaché à step ("" pour le
// déploiement).
func (l *Logger) Event(step, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeFile(step, "tack", l.mask.Mask(msg))
}

// Note écrit un message de tack dans le log, et sur la console en mode
// verbose (tentatives de check, par exemple).
func (l *Logger) Note(step, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	msg = l.mask.Mask(msg)
	l.writeFile(step, "tack", msg)
	if l.verbose {
		_, _ = fmt.Fprintf(l.console, "  │ %s\n", msg)
	}
}

// Verbose indique si la sortie des commandes est recopiée sur la console.
func (l *Logger) Verbose() bool { return l.verbose }

// writeFile écrit text, déjà masqué, dans le log ; appelé avec le verrou.
func (l *Logger) writeFile(step, stream, text string) {
	if l.file == nil {
		return
	}
	if step == "" {
		step = "-"
	}
	ts := l.now().UTC().Format("2006-01-02T15:04:05.000Z")
	for _, line := range strings.Split(text, "\n") {
		// Une erreur d'écriture du log n'arrête pas le déploiement ; celle
		// de l'enregistrement, elle, est signalée (voir engine).
		_, _ = fmt.Fprintf(l.file, "%s [%s] %s | %s\n", ts, step, stream, line)
	}
}

// Output renvoie la sortie d'une étape : deux writers (stdout, stderr) dont
// chaque ligne va au log, à la console en mode verbose, et à une mémoire
// des dernières lignes.
func (l *Logger) Output(step string) *Output {
	o := &Output{}
	o.Stdout = &lineWriter{l: l, step: step, stream: "out", out: o}
	o.Stderr = &lineWriter{l: l, step: step, stream: "err", out: o}
	return o
}

// Output est la sortie d'une étape.
type Output struct {
	Stdout, Stderr io.Writer
	tail           []string
}

// Tail renvoie les dernières lignes reçues (au plus TailLines), masquées.
func (o *Output) Tail() []string { return o.tail }

// Close écrit les dernières lignes sans retour à la ligne final.
func (o *Output) Close() {
	for _, w := range []io.Writer{o.Stdout, o.Stderr} {
		w.(*lineWriter).flush()
	}
}

type lineWriter struct {
	l      *Logger
	step   string
	stream string
	out    *Output
	buf    []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.l.mu.Lock()
	defer w.l.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.line(string(bytes.TrimSuffix(w.buf[:i], []byte("\r"))))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.l.mu.Lock()
	defer w.l.mu.Unlock()
	if len(w.buf) > 0 {
		w.line(string(bytes.TrimSuffix(w.buf, []byte("\r"))))
		w.buf = nil
	}
}

// line traite une ligne complète ; appelé avec le verrou du logger.
func (w *lineWriter) line(text string) {
	text = w.l.mask.Mask(text)
	w.l.writeFile(w.step, w.stream, text)
	if w.l.verbose {
		_, _ = fmt.Fprintf(w.l.console, "  │ %s\n", text)
	}
	w.out.tail = append(w.out.tail, text)
	if len(w.out.tail) > TailLines {
		w.out.tail = w.out.tail[len(w.out.tail)-TailLines:]
	}
}

// FormatDuration rend une durée à la seconde : 9s, 1m01s, 2h03m00s.
func FormatDuration(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	default:
		return fmt.Sprintf("%dh%02dm%02ds", s/3600, s/60%60, s%60)
	}
}
