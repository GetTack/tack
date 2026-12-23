package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// LocalFile est la forme brute de tack.local.yml : ce qui dépend du serveur,
// et ne se commite donc pas. Les étapes n'y ont pas leur place : une version
// doit se déployer partout comme son commit le décrit.
type LocalFile struct {
	EnvFile string `yaml:"env_file"`
}

// LocalPath renvoie le fichier local qui accompagne path : tack.local.yml
// pour tack.yml.
func LocalPath(path string) string {
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + ".local" + ext
}

// readLocal lit le fichier local de path. Il renvoie nil s'il n'existe pas.
func readLocal(path string) (*LocalFile, *yaml.Node, error) {
	path = LocalPath(path)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var local LocalFile
	root, issues := decodeInto(data, &local)
	if len(issues) == 0 && local.EnvFile == "" {
		issues = []Issue{{Path: "env_file", Msg: "required"}}
	}
	if len(issues) > 0 {
		issues = append(issues, Issue{Msg: "this file can only set env_file, everything else belongs in the file committed with the project"})
		return nil, nil, &ValidationError{File: path, Issues: issues}
	}
	return &local, root, nil
}
