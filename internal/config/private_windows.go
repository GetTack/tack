package config

import (
	"fmt"
	"io/fs"
	"unsafe"

	"golang.org/x/sys/windows"
)

// everyone réunit les groupes qui contiennent tous les comptes de la machine.
var everyone = []windows.WELL_KNOWN_SID_TYPE{windows.WinWorldSid, windows.WinAuthenticatedUserSid, windows.WinBuiltinUsersSid}

// checkPrivate refuse un fichier de secrets que tout le monde peut lire.
func checkPrivate(path string, _ fs.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("cannot read the permissions of %s: %w", path, err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("cannot read the permissions of %s: %w", path, err)
	}
	open, err := readableByEveryone(acl)
	if err != nil {
		return fmt.Errorf("cannot read the permissions of %s: %w", path, err)
	}
	if open {
		return fmt.Errorf(`%s is readable by everyone: icacls "%s" /inheritance:r /grant:r "${env:USERNAME}:F"`, path, path)
	}
	return nil
}

func readableByEveryone(acl *windows.ACL) (bool, error) {
	if acl == nil {
		// Sans liste de droits, Windows autorise tout.
		return true, nil
	}
	const read = windows.FILE_READ_DATA | windows.GENERIC_READ | windows.GENERIC_ALL
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return false, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask&read == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) //nolint:gosec // le SID suit l'en-tête de l'entrée
		for _, group := range everyone {
			if sid.IsWellKnown(group) {
				return true, nil
			}
		}
	}
	return false, nil
}
