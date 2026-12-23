package gitx_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/testutil"
)

func TestInspectExplainsUnreadableRepositories(t *testing.T) {
	// Un compte en français sans UTF-8, comme sur beaucoup de serveurs.
	t.Setenv("LANG", "C")
	t.Setenv("LANGUAGE", "fr")

	_, err := gitx.Inspect(context.Background(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "n'est pas un dépôt Git") || !strings.Contains(err.Error(), "git init") {
		t.Errorf("dossier sans dépôt : %v", err)
	}

	dir := testutil.GitRepo(t, map[string]string{"a": "1"})
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	_, err = gitx.Inspect(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), "appartient à un autre compte") || !strings.Contains(err.Error(), "safe.directory "+dir) {
		t.Errorf("dépôt d'un autre compte : %v", err)
	}
}
