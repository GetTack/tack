package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// DefaultFile est le nom du fichier lu par défaut dans le dossier courant.
const DefaultFile = "tack.yml"

// Options règle le chargement.
type Options struct {
	// SkipDocker saute les vérifications qui interrogent Docker
	// (disponibilité de Compose, docker compose config). Réservé aux
	// commandes en lecture seule : Compose.Repositories reste alors vide.
	SkipDocker bool
}

// Load lit, valide et résout le fichier path. Il renvoie les
// avertissements même en cas d'erreur ; l'erreur est un *ValidationError
// quand le fichier est invalide.
func Load(path string, opts Options) (*Project, []Issue, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("%s introuvable : lancez tack depuis le dossier du projet, ou créez le fichier avec tack init", path)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("lecture de %s : %w", path, err)
	}
	file, root, issues := decode(data)
	if len(issues) > 0 {
		return nil, nil, &ValidationError{File: path, Issues: issues}
	}
	v := &validator{path: abs, dir: filepath.Dir(abs), root: root, opts: opts}
	project := v.resolve(file)
	if len(v.errors) > 0 {
		return nil, v.warnings, &ValidationError{File: path, Issues: v.errors}
	}
	return project, v.warnings, nil
}

// ReadName lit seulement le nom du projet, sans valider le reste du fichier.
func ReadName(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var file struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return "", err
	}
	if !projectNameRe.MatchString(file.Name) {
		return "", fmt.Errorf("%s : nom de projet « %s » invalide", path, file.Name)
	}
	return file.Name, nil
}

// decode lit le YAML deux fois : en arbre de nœuds, pour retrouver les
// lignes des erreurs de validation, et dans File en mode strict, où toute
// clé inconnue est refusée.
func decode(data []byte) (*File, *yaml.Node, []Issue) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, nil, decodeIssues(err)
	}
	if root.Kind == 0 {
		return nil, nil, []Issue{{Msg: "fichier vide"}}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var file File
	if err := dec.Decode(&file); err != nil {
		return nil, nil, decodeIssues(err)
	}
	return &file, &root, nil
}
