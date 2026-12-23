// Package update cherche les nouvelles versions de tack et installe celles
// que la clé de publication a signées.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	releasesURL = "https://github.com/gettack/tack/releases"
	// publicKey est la clé minisign des versions publiées, la même que dans
	// install.sh (voir RELEASING.md).
	publicKey = "RWQ2x6DLm0vW6V/SOdFXOrSk+cgV5ZWn29xQtwWEjRyLfxybgveMHU1U"
	// maxDownload borne chaque fichier téléchargé et le binaire extrait.
	maxDownload = 128 << 20
)

// Source est l'endroit où les versions sont publiées.
type Source struct {
	url       string
	publicKey string
	client    *http.Client
}

// GitHub renvoie la source officielle.
func GitHub() Source {
	return Source{url: releasesURL, publicKey: publicKey, client: &http.Client{CheckRedirect: requireHTTPS}}
}

func requireHTTPS(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return fmt.Errorf("redirect to %s refused: expected https", req.URL.Redacted())
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}

var versionRe = regexp.MustCompile(`^(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// Newer indique si la version latest est plus récente que current. Une version
// qui n'est pas de la forme X.Y.Z, comme « dev », ne se compare pas.
func Newer(current, latest string) bool {
	c, l := versionRe.FindStringSubmatch(current), versionRe.FindStringSubmatch(latest)
	if c == nil || l == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		// La forme est vérifiée : Atoi ne peut pas échouer.
		a, _ := strconv.Atoi(c[i])
		b, _ := strconv.Atoi(l[i])
		if a != b {
			return b > a
		}
	}
	return false
}

// Comparable indique une version publiée, que l'on peut comparer aux autres.
func Comparable(version string) bool { return versionRe.MatchString(version) }

// Latest renvoie le numéro de la dernière version publiée.
func (s Source) Latest(ctx context.Context) (string, error) {
	// GitHub redirige /latest vers /tag/vX.Y.Z : l'adresse suffit, sans API.
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.url+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("looking up the latest version: %w", err)
	}
	resp.Body.Close()
	location := resp.Header.Get("Location")
	version := strings.TrimPrefix(location[strings.LastIndex(location, "/")+1:], "v")
	if !versionRe.MatchString(version) {
		return "", fmt.Errorf("looking up the latest version: unexpected response from %s (status %d)", s.url, resp.StatusCode)
	}
	return version, nil
}

// Install remplace le binaire target par la version donnée, pour linux/arch.
// Rien n'est modifié si la signature, la somme ou le numéro ne correspond pas.
func (s Source) Install(ctx context.Context, version, arch, target string) error {
	archive := "tack_linux_" + arch + ".tar.gz"
	base := s.url + "/download/v" + version + "/"
	sums, err := s.get(ctx, base+"SHA256SUMS")
	if err != nil {
		return err
	}
	signature, err := s.get(ctx, base+"SHA256SUMS.minisig")
	if err != nil {
		return err
	}
	if err := verifySignature(s.publicKey, sums, signature); err != nil {
		return fmt.Errorf("signature of SHA256SUMS: %w", err)
	}
	data, err := s.get(ctx, base+archive)
	if err != nil {
		return err
	}
	if err := verifySum(sums, archive, data); err != nil {
		return err
	}
	binary, err := extract(data)
	if err != nil {
		return fmt.Errorf("reading %s: %w", archive, err)
	}
	return replace(ctx, target, binary, version)
}

func (s Source) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: status %d", url, resp.StatusCode)
	}
	return readAll(resp.Body)
}

func readAll(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDownload {
		return nil, fmt.Errorf("file larger than %d MB", maxDownload>>20)
	}
	return data, nil
}

func verifySum(sums []byte, name string, data []byte) error {
	sum := sha256.Sum256(data)
	for _, line := range strings.Split(string(sums), "\n") {
		if want, file, ok := strings.Cut(line, "  "); ok && file == name {
			if want != hex.EncodeToString(sum[:]) {
				return fmt.Errorf("wrong SHA-256 checksum for %s", name)
			}
			return nil
		}
	}
	return fmt.Errorf("%s is not in SHA256SUMS", name)
}

// extract renvoie le fichier tack de l'archive.
func extract(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	for r := tar.NewReader(gz); ; {
		header, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("no tack binary")
		}
		if err != nil {
			return nil, err
		}
		if header.Name == "tack" && header.Typeflag == tar.TypeReg {
			return readAll(r)
		}
	}
}

// replace écrit binary à côté de target, vérifie son numéro de version, puis
// prend sa place d'un coup. Un tack en cours garde l'ancien binaire.
func replace(ctx context.Context, target string, binary []byte, version string) error {
	f, err := os.CreateTemp(filepath.Dir(target), ".tack-*")
	if err != nil {
		return err
	}
	// Après le remplacement, il n'y a plus rien à supprimer.
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(binary)
	if err == nil {
		err = f.Chmod(0o755)
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	// La signature ne couvre pas le numéro : sans ce test, une ancienne version
	// signée pourrait être servie à la place de la nouvelle.
	out, err := exec.CommandContext(ctx, f.Name(), "version").Output()
	if err != nil {
		return fmt.Errorf("the downloaded binary does not start: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != "tack "+version {
		return fmt.Errorf("the downloaded binary says it is \"%s\", not \"tack %s\"", got, version)
	}
	return os.Rename(f.Name(), target)
}
