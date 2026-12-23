//go:build unix

package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/engine"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

// fakeCompose simule Docker Compose : build ajoute l'image app:$TACK_TAG,
// up note la version lancée, ps la déclare exited si elle figure dans
// « bad », image ls/rm gèrent la liste des images.
const fakeCompose = testutil.ComposeVersionCase + `
*" config --format json") echo '{"services":{"api":{"image":"app:__tack_tag_check__"},"worker":{"image":"app:__tack_tag_check__"}}}' ;;
*" build api worker") echo "$TACK_TAG" >> "$FAKE_DOCKER_DIR/images" ;;
*" up -d --no-build") echo "$TACK_TAG" > "$FAKE_DOCKER_DIR/current" ;;
*" ps -a --format json api worker")
  state=running
  grep -qx "$(cat "$FAKE_DOCKER_DIR/current")" "$FAKE_DOCKER_DIR/bad" 2>/dev/null && state=exited
  echo '{"Name":"app-api-1","Service":"api","State":"'$state'"}'
  echo '{"Name":"app-worker-1","Service":"worker","State":"running"}' ;;
"image ls --format {{.Tag}} app") cat "$FAKE_DOCKER_DIR/images"; echo latest; echo '<none>' ;;
"image rm app:"*)
  tag=${3#app:}
  grep -vx "$tag" "$FAKE_DOCKER_DIR/images" > "$FAKE_DOCKER_DIR/images.new"
  mv "$FAKE_DOCKER_DIR/images.new" "$FAKE_DOCKER_DIR/images" ;;`

const composeAppYML = `
version: 1
name: app
compose:
  services: [api, worker]
  keep_images: 2
  health_timeout: 1s
steps:
  - uses: compose/build
  - uses: compose/up
  - uses: compose/prune
`

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

func TestComposePruneKeepsRecentAndProtectedImages(t *testing.T) {
	docker := testutil.FakeDocker(t, fakeCompose)
	h := newHarness(t, composeAppYML, map[string]string{"compose.yml": "services: {}\n"})
	var tags []string
	for i := range 4 {
		if i > 0 {
			h.commit(map[string]string{"n.txt": string(rune('a' + i))})
		}
		h.assertStatus(h.deploy(), engine.ExitSucceeded, state.StatusSucceeded, "")
		tags = append(tags, h.tag())
	}
	images := readLines(t, filepath.Join(docker, "images"))
	slices.Sort(images)
	want := []string{tags[2], tags[3]}
	slices.Sort(want)
	if !slices.Equal(images, want) {
		t.Errorf("images gardées %v, attendu les 2 dernières %v", images, want)
	}
	for _, call := range testutil.DockerCalls(t, docker) {
		if strings.HasPrefix(call, "image rm") && (strings.Contains(call, "latest") || strings.Contains(call, "<none>")) {
			t.Errorf("une image non créée par tack a été supprimée : %s", call)
		}
	}
}

func TestComposeRollbackRestoresPreviousImage(t *testing.T) {
	docker := testutil.FakeDocker(t, fakeCompose)
	h := newHarness(t, composeAppYML, map[string]string{"compose.yml": "services: {}\n"})
	h.deploy()
	v1 := h.tag()
	v2 := h.commit(map[string]string{"n.txt": "b"})
	testutil.WriteFile(t, filepath.Join(docker, "bad"), v2+"\n")

	rec := h.assertStatus(h.deploy(), engine.ExitRolledBack, state.StatusRolledBack, state.ReasonStepFailed)
	if current := readLines(t, filepath.Join(docker, "current")); len(current) != 1 || current[0] != v1 {
		t.Errorf("version lancée après rollback : %v, attendu %s", current, v1)
	}
	if !strings.Contains(rec.Steps[1].Error, "service api: container app-api-1 exited") || rec.Rollback.Steps[0].Name != "compose-rollback" {
		t.Errorf("enregistrement : %+v", rec)
	}
	if !slices.Contains(readLines(t, filepath.Join(docker, "images")), v1) {
		t.Error("l'image de la cible du rollback ne doit jamais être supprimée")
	}
}
