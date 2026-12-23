package state_test

import (
	"io/fs"
	"testing"
)

// Sur Windows, les droits viennent du dossier du compte et non de modes.
func setUmask(*testing.T, int) {}

func assertPerm(*testing.T, string, fs.FileMode) {}
