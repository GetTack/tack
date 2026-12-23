//go:build unix

package main

// Scripts de l'application de test, pour /bin/sh.
const (
	startScript = `nohup "$TACK_TEST_SERVER" "$TACK_PORT" "$(cat version)" > "$TACK_SLOT.log" 2>&1 &
echo $! > "$TACK_SLOT.pid"`
	stopScript = `if [ -f "$TACK_SLOT.pid" ]; then
  kill "$(cat "$TACK_SLOT.pid")" 2>/dev/null || true
  rm "$TACK_SLOT.pid"
fi`
	failScript = "sh -c 'exit 7'\necho never"
	slowScript = "sleep 60"
)
