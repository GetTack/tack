package gitx_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/testutil"
)

func TestInspectTellsNoRepositoryFromUnreadable(t *testing.T) {
	// Un compte en français sans UTF-8, comme sur beaucoup de serveurs.
	t.Setenv("LANG", "C")
	t.Setenv("LANGUAGE", "fr")

	if src, err := gitx.Inspect(context.Background(), t.TempDir()); err != nil || src != (gitx.Source{}) {
		t.Errorf("dossier sans dépôt : %+v, %v", src, err)
	}

	dir := testutil.GitRepo(t, map[string]string{"a": "1"})
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	// La machine peut faire confiance à tous les dossiers, comme en CI.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	_, err := gitx.Inspect(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), "appartient à un autre compte") || !strings.Contains(err.Error(), "safe.directory "+dir) {
		t.Errorf("dépôt d'un autre compte : %v", err)
	}
}
