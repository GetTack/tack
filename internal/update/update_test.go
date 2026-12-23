//go:build unix

package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

// release est une version publiée sur un serveur de test.
type release struct {
	files   map[string][]byte
	private ed25519.PrivateKey
	source  Source
}

// publish sert une version dont le binaire répond « tack says ».
func publish(t *testing.T, says string) *release {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := &release{files: map[string][]byte{}, private: private}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	script := []byte("#!/bin/sh\necho tack " + says + "\n")
	if err := tw.WriteHeader(&tar.Header{Name: "tack", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(script))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(script); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	r.files["tack_linux_amd64.tar.gz"] = archive.Bytes()
	r.files["SHA256SUMS"] = fmt.Appendf(nil, "%x  tack_linux_amd64.tar.gz\n", sha256.Sum256(archive.Bytes()))
	r.sign("ED")

	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/tag/v0.2.0", http.StatusFound)
	})
	mux.HandleFunc("/download/v0.2.0/{name}", func(w http.ResponseWriter, req *http.Request) {
		data, ok := r.files[req.PathValue("name")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		if _, err := w.Write(data); err != nil {
			t.Error(err)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	key := base64.StdEncoding.EncodeToString(append([]byte("Ed01234567"), public...))
	r.source = Source{url: srv.URL, publicKey: key, client: srv.Client()}
	return r
}

func (r *release) sign(algorithm string) {
	digest := blake2b.Sum512(r.files["SHA256SUMS"])
	sig := ed25519.Sign(r.private, digest[:])
	comment := "timestamp:1"
	global := ed25519.Sign(r.private, append(bytes.Clone(sig), comment...))
	encode := base64.StdEncoding.EncodeToString
	r.files["SHA256SUMS.minisig"] = fmt.Appendf(nil, "untrusted comment: x\n%s\ntrusted comment: %s\n%s\n",
		encode(append([]byte(algorithm+"01234567"), sig...)), comment, encode(global))
}

func TestInstallReplacesTheBinary(t *testing.T) {
	r := publish(t, "0.2.0")
	latest, err := r.source.Latest(context.Background())
	if err != nil || latest != "0.2.0" {
		t.Fatalf("Latest() = %q, %v", latest, err)
	}
	target := filepath.Join(t.TempDir(), "tack")
	if err := os.WriteFile(target, []byte("ancien"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.source.Install(context.Background(), latest, "linux", "amd64", target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	info, statErr := os.Stat(target)
	if err != nil || statErr != nil || !strings.Contains(string(data), "0.2.0") || info.Mode().Perm() != 0o755 {
		t.Errorf("binaire installé : %q, %v, %v", data, info, err)
	}
}

func TestInstallRefusesWhatIsNotTheSignedVersion(t *testing.T) {
	cases := []struct {
		name  string
		spoil func(r *release)
		says  string
		want  string
	}{
		{"archive modifiée", func(r *release) { r.files["tack_linux_amd64.tar.gz"] = []byte("autre") }, "0.2.0", "wrong SHA-256 checksum"},
		{"sommes modifiées", func(r *release) { r.files["SHA256SUMS"] = append(r.files["SHA256SUMS"], '\n') }, "0.2.0", "signature"},
		{"signature absente", func(r *release) { delete(r.files, "SHA256SUMS.minisig") }, "0.2.0", "status 404"},
		{"signature vide", func(r *release) { r.files["SHA256SUMS.minisig"] = nil }, "0.2.0", "unexpected format"},
		{"autre algorithme", func(r *release) { r.sign("Ed") }, "0.2.0", "unexpected format"},
		{"autre clé", func(r *release) {
			_, r.private, _ = ed25519.GenerateKey(rand.Reader)
			r.sign("ED")
		}, "0.2.0", "signature"},
		{"commentaire modifié", func(r *release) {
			r.files["SHA256SUMS.minisig"] = bytes.Replace(r.files["SHA256SUMS.minisig"], []byte("timestamp:1"), []byte("timestamp:2"), 1)
		}, "0.2.0", "signature"},
		{"ancienne version signée", func(*release) {}, "0.1.0", `says it is "tack 0.1.0"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := publish(t, tc.says)
			tc.spoil(r)
			dir := t.TempDir()
			target := filepath.Join(dir, "tack")
			if err := os.WriteFile(target, []byte("ancien"), 0o755); err != nil {
				t.Fatal(err)
			}
			err := r.source.Install(context.Background(), "0.2.0", "linux", "amd64", target)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("erreur : %v", err)
			}
			data, readErr := os.ReadFile(target)
			entries, dirErr := os.ReadDir(dir)
			if readErr != nil || dirErr != nil || string(data) != "ancien" || len(entries) != 1 {
				t.Errorf("le binaire en place a changé : %q, %v", data, entries)
			}
		})
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"0.1.0", "0.2.0", true}, {"0.9.0", "0.10.0", true}, {"0.1.0", "0.1.1", true}, {"0.9.9", "1.0.0", true},
		{"0.2.0", "0.2.0", false}, {"0.2.0", "0.1.9", false}, {"dev", "0.2.0", false}, {"0.1.0", "x", false},
	}
	for _, tc := range cases {
		if got := Newer(tc.current, tc.latest); got != tc.want {
			t.Errorf("Newer(%s, %s) = %v", tc.current, tc.latest, got)
		}
	}
}

func TestInstallScriptsUseTheSameKey(t *testing.T) {
	for file, want := range map[string]string{
		"install.sh":  `MINISIGN_PUBKEY="` + publicKey + `"`,
		"install.ps1": `$publicKey = '` + publicKey + `'`,
	} {
		script, err := os.ReadFile("../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(script), want) {
			t.Errorf("%s et tack update n'ont pas la même clé publique", file)
		}
	}
}

func TestDownloadsStayOnHTTPS(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com/tack", nil)
	if requireHTTPS(req, nil) == nil {
		t.Error("une redirection vers http doit être refusée")
	}
}
