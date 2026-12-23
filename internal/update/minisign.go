package update

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// Tailles du format minisign : algorithme, identifiant de clé, puis contenu.
const (
	algorithmSize = 2
	keyIDSize     = 8
	headerSize    = algorithmSize + keyIDSize
)

var errSignature = errors.New("invalid")

// verifySignature vérifie que signature (fichier .minisig) signe message avec
// la clé publique key. Seul le format par défaut de minisign est accepté : la
// signature porte sur le BLAKE2b-512 du message.
func verifySignature(key string, message, signature []byte) error {
	public, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(public) != headerSize+ed25519.PublicKeySize || string(public[:algorithmSize]) != "Ed" {
		return errors.New("cannot read the public key")
	}
	lines := strings.Split(strings.TrimRight(string(signature), "\n"), "\n")
	if len(lines) != 4 {
		return errors.New("unexpected format")
	}
	comment, ok := strings.CutPrefix(lines[2], "trusted comment: ")
	sig, err1 := base64.StdEncoding.DecodeString(lines[1])
	global, err2 := base64.StdEncoding.DecodeString(lines[3])
	if !ok || err1 != nil || err2 != nil || len(sig) != headerSize+ed25519.SignatureSize || string(sig[:algorithmSize]) != "ED" {
		return errors.New("unexpected format")
	}
	if !bytes.Equal(sig[algorithmSize:headerSize], public[algorithmSize:headerSize]) {
		return errors.New("made with another key")
	}
	pub := ed25519.PublicKey(public[headerSize:])
	digest := blake2b.Sum512(message)
	if !ed25519.Verify(pub, digest[:], sig[headerSize:]) {
		return errSignature
	}
	// La seconde signature couvre la première et le commentaire.
	if !ed25519.Verify(pub, append(bytes.Clone(sig[headerSize:]), comment...), global) {
		return errSignature
	}
	return nil
}
