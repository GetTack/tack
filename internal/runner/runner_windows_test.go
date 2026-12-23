package runner_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gettack/tack/internal/runner"
)

func TestPowerShellStopsAtTheFirstFailure(t *testing.T) {
	cases := []struct {
		name, script string
		code         int
		want, reject string
	}{
		{"programme", "cmd /c 'exit 7'\n'never'", 7, "", "never"},
		{"dans une boucle", "foreach ($i in 0..2) { \"turn $i\"; cmd /c \"exit $i\" }\n'never'", 1, "turn 1", "turn 2"},
		{"affectation", "$x = cmd /c 'exit 5'\n'never'", 5, "", "never"},
		{"commande PowerShell", "Get-Item C:\\nowhere\n'never'", 1, "nowhere", "never"},
		{"commande inconnue", "nowhere-to-be-found\n'never'", 1, "nowhere-to-be-found", "never"},
		{"syntaxe", "if (1 {", 1, "line 1", ""},
		{"échec toléré", "try { cmd /c 'exit 4' } catch { 'tolerated' }\nif (cmd /c 'exit 3') { }\n'end'", 0, "end", ""},
		{"sortie d'erreur bavarde", "cmd /c 'echo progress 1>&2'\n'end'", 0, "end", "NativeCommandError"},
		{"code choisi", "exit 3", 3, "", ""},
		{"variables", "\"tag ${TACK_TAG} $env:TACK_TAG\"", 0, "tag été été", ""},
		{"entrée vide", "[Console]::In.ReadToEnd().Length", 0, "0", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := runner.Run(ctx, runner.Command{Script: tc.script, Env: append(os.Environ(), "TACK_TAG=été"), Stdout: &out, Stderr: &out})
			code := 0
			var exit *runner.ExitError
			if errors.As(err, &exit) {
				code = exit.Code
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tc.code || !strings.Contains(out.String(), tc.want) || (tc.reject != "" && strings.Contains(out.String(), tc.reject)) {
				t.Errorf("code %d (attendu %d), sortie :\n%s", code, tc.code, out.String())
			}
		})
	}
}

func TestStoppingAStepStopsItsDescendants(t *testing.T) {
	cause := errors.New("interrupted")
	ctx, cancel := context.WithCancelCause(context.Background())
	var out bytes.Buffer
	time.AfterFunc(5*time.Second, func() { cancel(cause) })
	start := time.Now()
	err := runner.Run(ctx, runner.Command{Script: "ping -n 60 127.0.0.1", Env: os.Environ(), Stdout: &out, Stderr: &out})
	if !errors.Is(err, cause) || time.Since(start) > 10*time.Second {
		t.Errorf("erreur %v après %s", err, time.Since(start))
	}
	// ping garde la sortie ouverte : s'il survivait, Run aurait attendu.
}
