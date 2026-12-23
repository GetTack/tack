package logx

import (
	"bytes"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// testNow est l'heure du logger de test, volontairement hors UTC.
var testNow = time.Date(2026, 12, 14, 16, 30, 12, 345_000_000, time.FixedZone("CET", 3600))

func newTestLogger(verbose bool, secrets ...string) (l *Logger, file, console *bytes.Buffer) {
	file, console = &bytes.Buffer{}, &bytes.Buffer{}
	l = New(file, console, NewMasker(secrets), verbose)
	l.now = func() time.Time { return testNow }
	return l, file, console
}

// fileEntries vérifie que chaque ligne du log commence par l'horodatage UTC
// de testNow, et renvoie la suite de chaque ligne.
func fileEntries(t *testing.T, file *bytes.Buffer) []string {
	t.Helper()
	if file.Len() == 0 {
		return nil
	}
	var entries []string
	for _, line := range strings.Split(strings.TrimSuffix(file.String(), "\n"), "\n") {
		stamp, rest, _ := strings.Cut(line, " ")
		ts, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || !strings.HasSuffix(stamp, "Z") || !ts.Equal(testNow) {
			t.Fatalf("ligne %q : attendu l'horodatage UTC de %v en tête", line, testNow)
		}
		entries = append(entries, rest)
	}
	return entries
}

func write(t *testing.T, w io.Writer, chunks ...string) {
	t.Helper()
	for _, c := range chunks {
		if n, err := io.WriteString(w, c); err != nil || n != len(c) {
			t.Fatalf("Write(%q) = %d, %v", c, n, err)
		}
	}
}

func assertEqual[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, attendu %#v", what, got, want)
	}
}

func TestMaskerReplacesSecretsWithStars(t *testing.T) {
	m := NewMasker([]string{"hunter2-password"})
	assertEqual(t, "Mask", m.Mask("pw=hunter2-password; again hunter2-password"), "pw=***; again ***")
}

func TestMaskerMasksLongestValueFirst(t *testing.T) {
	m := NewMasker([]string{"abcdef", "cdefgh", "abcdefghij"})
	assertEqual(t, "Mask", m.Mask("x abcdefghij y abcdef z cdefgh"), "x *** y *** z ***")
}

func TestMaskerIgnoresValuesShorterThanSixCharacters(t *testing.T) {
	m := NewMasker([]string{"", "12345", "abcdef"})
	assertEqual(t, "Mask", m.Mask("12345 abcdef"), "12345 ***")
}

func TestNilMaskerMasksNothing(t *testing.T) {
	var m *Masker
	assertEqual(t, "Mask", m.Mask("abcdefgh"), "abcdefgh")
	assertEqual(t, "Mask sans valeur", NewMasker(nil).Mask("abcdefgh"), "abcdefgh")

	file, console := &bytes.Buffer{}, &bytes.Buffer{}
	l := New(file, console, nil, true)
	l.Print("abcdefgh")
	assertEqual(t, "console", console.String(), "abcdefgh")
}

func TestOutputWritesEachCompleteLineToFileWithStepAndStream(t *testing.T) {
	l, file, _ := newTestLogger(false)
	out := l.Output("build")
	write(t, out.Stdout, "hel", "lo\nwor")
	write(t, out.Stderr, "warning\r\n")
	write(t, out.Stdout, "ld\r\n", "last")

	assertEqual(t, "log avant Close", fileEntries(t, file), []string{
		"[build] out | hello",
		"[build] err | warning",
		"[build] out | world",
	})
	out.Close()
	assertEqual(t, "log après Close", fileEntries(t, file), []string{
		"[build] out | hello",
		"[build] err | warning",
		"[build] out | world",
		"[build] out | last",
	})
	assertEqual(t, "Tail", out.Tail(), []string{"hello", "warning", "world", "last"})
}

func TestOutputCloseStripsTrailingCarriageReturn(t *testing.T) {
	l, file, _ := newTestLogger(false)
	out := l.Output("build")
	write(t, out.Stdout, "50%\r")
	out.Close()
	assertEqual(t, "log", fileEntries(t, file), []string{"[build] out | 50%"})
	assertEqual(t, "Tail", out.Tail(), []string{"50%"})
}

func TestOutputCopiesLinesToConsoleOnlyInVerboseMode(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		t.Run(fmt.Sprintf("verbose=%v", verbose), func(t *testing.T) {
			l, _, console := newTestLogger(verbose)
			out := l.Output("build")
			write(t, out.Stdout, "hello\n")
			write(t, out.Stderr, "oops")
			out.Close()
			want := ""
			if verbose {
				want = "  │ hello\n  │ oops\n"
			}
			assertEqual(t, "console", console.String(), want)
		})
	}
}

func TestOutputMasksSecretsInFileConsoleAndTail(t *testing.T) {
	const secret = "s3cr3t-token"
	l, file, console := newTestLogger(true, secret)
	out := l.Output("deploy")
	// Le secret est coupé entre deux Write.
	write(t, out.Stdout, "token=s3cr", "3t-token\n")
	write(t, out.Stderr, secret)
	out.Close()

	if strings.Contains(file.String()+console.String(), secret) {
		t.Errorf("secret visible :\nlog :\n%s\nconsole :\n%s", file, console)
	}
	assertEqual(t, "log", fileEntries(t, file), []string{"[deploy] out | token=***", "[deploy] err | ***"})
	assertEqual(t, "console", console.String(), "  │ token=***\n  │ ***\n")
	assertEqual(t, "Tail", out.Tail(), []string{"token=***", "***"})
}

func TestOutputTailKeepsLastTwentyLines(t *testing.T) {
	l, _, _ := newTestLogger(false)
	out := l.Output("build")
	var want []string
	for i := 1; i <= 25; i++ {
		write(t, out.Stdout, fmt.Sprintf("line %d\n", i))
		if i > 5 {
			want = append(want, fmt.Sprintf("line %d", i))
		}
	}
	out.Close()
	assertEqual(t, "Tail", out.Tail(), want)
}

// exec.Cmd écrit stdout et stderr depuis deux goroutines quand ce sont des
// writers distincts.
func TestOutputAcceptsConcurrentWritesOnStdoutAndStderr(t *testing.T) {
	l, file, _ := newTestLogger(false)
	out := l.Output("build")
	const lines = 200
	var wg sync.WaitGroup
	for _, w := range []io.Writer{out.Stdout, out.Stderr} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range lines {
				// Lignes découpées en deux Write pour mêler les tampons.
				io.WriteString(w, "line ")
				fmt.Fprintf(w, "%d\n", i)
			}
		}()
	}
	wg.Wait()
	out.Close()

	entries := fileEntries(t, file)
	if len(entries) != 2*lines {
		t.Fatalf("%d lignes dans le log, attendu %d", len(entries), 2*lines)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e, "[build] out | line ") && !strings.HasPrefix(e, "[build] err | line ") {
			t.Fatalf("ligne de log mêlée : %q", e)
		}
	}
	if n := len(out.Tail()); n != TailLines {
		t.Errorf("Tail() contient %d lignes, attendu %d", n, TailLines)
	}
}

func TestEventWritesMaskedMessageToFileOnly(t *testing.T) {
	l, file, console := newTestLogger(true, "secret123")
	l.Event("", "deploy started with secret123")
	l.Event("build", "step started")
	assertEqual(t, "log", fileEntries(t, file), []string{
		"[-] tack | deploy started with ***",
		"[build] tack | step started",
	})
	assertEqual(t, "console", console.String(), "")
}

func TestNoteWritesToFileAndToConsoleInVerboseMode(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		t.Run(fmt.Sprintf("verbose=%v", verbose), func(t *testing.T) {
			l, file, console := newTestLogger(verbose, "secret123")
			l.Note("check", "attempt 1 with secret123")
			assertEqual(t, "log", fileEntries(t, file), []string{"[check] tack | attempt 1 with ***"})
			want := ""
			if verbose {
				want = "  │ attempt 1 with ***\n"
			}
			assertEqual(t, "console", console.String(), want)
		})
	}
}

func TestPrintWritesMaskedTextToConsoleOnly(t *testing.T) {
	l, file, console := newTestLogger(false, "secret123")
	l.Print("using secret123\n")
	assertEqual(t, "console", console.String(), "using ***\n")
	assertEqual(t, "log", file.String(), "")
}

func TestLoggerWritesFileOnlyOnceSetFileIsCalled(t *testing.T) {
	console := &bytes.Buffer{}
	l := New(nil, console, nil, false)
	l.now = func() time.Time { return testNow }
	l.Event("", "before")
	out := l.Output("build")
	write(t, out.Stdout, "early\n")
	out.Close()
	assertEqual(t, "Tail sans fichier", out.Tail(), []string{"early"})

	file := &bytes.Buffer{}
	l.SetFile(file)
	l.Event("", "after")
	assertEqual(t, "log", fileEntries(t, file), []string{"[-] tack | after"})
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{9 * time.Second, "9s"},
		{9400 * time.Millisecond, "9s"},
		{9500 * time.Millisecond, "10s"},
		{59600 * time.Millisecond, "1m00s"},
		{61 * time.Second, "1m01s"},
		{59*time.Minute + 59*time.Second, "59m59s"},
		{2*time.Hour + 3*time.Minute, "2h03m00s"},
		{26*time.Hour + 5*time.Second, "26h00m05s"},
	}
	for _, tt := range tests {
		if got := FormatDuration(tt.d); got != tt.want {
			t.Errorf("FormatDuration(%v) = %q, attendu %q", tt.d, got, tt.want)
		}
	}
}
