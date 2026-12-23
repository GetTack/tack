package paths

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// dataDir est dans le profil du compte, que Windows ferme aux autres.
func dataDir() string {
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		base = `C:\`
	}
	return filepath.Join(base, "tack")
}
