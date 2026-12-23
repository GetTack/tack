package config

import (
	"strings"
	"testing"
)

const commented = `# Deployment of shop
version: 1
name: shop

git:
  branch: main # the live branch
  pull: false

steps:
  # Compiles the app.
  - name: build
    run: REPLACE_ME # e.g. make

  - name: start
    run: |
      ./stop
      ./start
    check:
      http: {url: "http://127.0.0.1:8080/health"}

history:
  keep: 20
`

func document(t *testing.T, text string) *Document {
	t.Helper()
	d, err := NewDocument("tack.yml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func written(t *testing.T, d *Document) string {
	t.Helper()
	data, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDocumentRewritesAFileUnchanged(t *testing.T) {
	if got := written(t, document(t, commented)); got != commented {
		t.Errorf("fichier modifié :\n%s", got)
	}
}

func TestDocumentOnlyChangesTheEditedField(t *testing.T) {
	d := document(t, commented)
	d.SetText(Path{"git", "branch"}, "release")
	d.SetText(Path{"steps", 0, "run"}, "make build")
	d.SetRaw(Path{"git", "check"}, "60")
	want := strings.NewReplacer("branch: main", "branch: release", "run: REPLACE_ME # e.g. make", "run: make build", "pull: false\n", "pull: false\n  check: 60\n").Replace(commented)
	if got := written(t, d); got != want {
		t.Errorf("obtenu :\n%s", got)
	}
}

func TestDocumentQuotesTextThatYAMLWouldMisread(t *testing.T) {
	d := document(t, commented)
	for _, value := range []string{"true", "123", "a: b", "# x", "- x", "", "é \"q\"", "line 1\nline 2\n", "  indented\nx"} {
		d.SetText(Path{"steps", 0, "run"}, value)
		again := document(t, written(t, d))
		if got := again.Text(Path{"steps", 0, "run"}); got != value {
			t.Errorf("%q relu %q", value, got)
		}
	}
}

func TestDocumentAddsSectionsInOrder(t *testing.T) {
	d := document(t, commented)
	if err := d.SetYAML(Path{"compose"}, "services: [api]\nhealth: running\n"); err != nil {
		t.Fatal(err)
	}
	i, err := d.Append(Path{"steps"}, "uses: compose/up\n")
	if err != nil || i != 2 {
		t.Fatalf("indice %d, %v", i, err)
	}
	d.Move(Path{"steps"}, 2, 1)
	got := written(t, d)
	if !strings.Contains(got, "pull: false\n\ncompose:\n  services: [api]\n  health: running\n\nsteps:\n") {
		t.Errorf("compose mal placé :\n%s", got)
	}
	if !strings.Contains(got, "  - uses: compose/up\n\n  - name: start") {
		t.Errorf("étape mal placée :\n%s", got)
	}
	d.Delete(Path{"steps", 1})
	d.Delete(Path{"compose"})
	d.Delete(Path{"history", "keep"})
	if got = written(t, d); got != strings.TrimSuffix(commented, "\nhistory:\n  keep: 20\n") {
		t.Errorf("après retrait :\n%s", got)
	}
}

func TestDocumentRefusesWhatItCannotRewrite(t *testing.T) {
	for _, text := range []string{"", "- a\n", "a: 1\n---\nb: 2\n", "a: &x {b: 1}\nc: *x\n", "a: [\n"} {
		if _, err := NewDocument("tack.yml", []byte(text)); err == nil {
			t.Errorf("accepté : %q", text)
		}
	}
}

func TestDocumentReportsProblemsByField(t *testing.T) {
	d := document(t, commented)
	problems, _, err := d.Check()
	if err != nil || len(problems) != 1 || problems[0].Path != "steps[0].run" {
		t.Fatalf("problèmes : %+v, %v", problems, err)
	}
	first, last := Lines([]byte(written(t, d)), Path{"steps", 1, "run"})
	if first != 14 || last != 17 {
		t.Errorf("lignes %d à %d", first, last)
	}
}
