package main

import (
	"path/filepath"
	"testing"

	"github.com/gettack/tack/internal/config"
	"github.com/gettack/tack/internal/testutil"
)

// Ouvrir puis enregistrer un modèle ne doit pas le réécrire autrement.
func TestTemplatesSurviveTheEditor(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shop")
	testutil.WriteFile(t, filepath.Join(dir, "compose.yml"), "services: {app: {image: shop}}\n")
	for _, tmpl := range []string{genericTemplate, composeTemplate, releaseTemplate} {
		text, err := renderTemplate(dir, tmpl)
		if err != nil {
			t.Fatal(err)
		}
		d, err := config.NewDocument("tack.yml", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.Bytes()
		if err != nil || string(got) != text {
			t.Errorf("modèle réécrit (%v) :\n%s", err, got)
		}
	}
}
