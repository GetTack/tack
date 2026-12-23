package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestRootCountdownCanBeCancelled(t *testing.T) {
	var out bytes.Buffer
	if !countdownAsRoot(context.Background(), &out, time.Millisecond) || !strings.Contains(out.String(), "départ dans 5 4 3 2 1\n") {
		t.Errorf("sans annulation : %q", out.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out.Reset()
	if countdownAsRoot(ctx, &out, time.Hour) || !strings.Contains(out.String(), "rien n'a été exécuté") {
		t.Errorf("annulé : %q", out.String())
	}
}
