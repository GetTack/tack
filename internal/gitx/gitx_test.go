package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gettack/tack/internal/gitx"
	"github.com/gettack/tack/internal/testutil"
)

func TestInspectTellsNoRepositoryFromUnreadable(t *testing.T) {
	// Un compte en français sans UTF-8, comme sur beaucoup de serveurs.
	t.Setenv("LANG", "C")
	t.Setenv("LANGUAGE", "fr")

	if src, err := gitx.Inspect(context.Background(), t.TempDir()); err != nil || !reflect.DeepEqual(src, gitx.Source{}) {
		t.Errorf("dossier sans dépôt : %+v, %v", src, err)
	}

	dir := testutil.GitRepo(t, map[string]string{"a": "1"})
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	// La machine peut faire confiance à tous les dossiers, comme en CI.
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	_, err := gitx.Inspect(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), "belongs to another account") || !strings.Contains(err.Error(), "safe.directory "+dir) {
		t.Errorf("dépôt d'un autre compte : %v", err)
	}
}

func TestInspectListsModifiedFiles(t *testing.T) {
	dir := testutil.GitRepo(t, map[string]string{"a.txt": "1", "sub/b.txt": "1", "c.txt": "1"})
	testutil.WriteFile(t, filepath.Join(dir, "a.txt"), "2")
	testutil.WriteFile(t, filepath.Join(dir, "sub", "b.txt"), "2")
	testutil.WriteFile(t, filepath.Join(dir, "untracked"), "2")
	src, err := gitx.Inspect(context.Background(), dir)
	if err != nil || !src.Dirty() || !reflect.DeepEqual(src.Modified, []string{"a.txt", "sub/b.txt"}) {
		t.Fatalf("fichiers modifiés : %q, %v", src.Modified, err)
	}
	src.Modified = make([]string, 12)
	if msg := src.ModifiedError("commit them").Error(); !strings.Contains(msg, "and 2 more") || !strings.HasSuffix(msg, "commit them") {
		t.Errorf("message :\n%s", msg)
	}
}
