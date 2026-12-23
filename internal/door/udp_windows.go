package door

import (
	"errors"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dialVersion ouvre l'échange d'un client avec une version. Go fait ignorer à
// Windows les refus « port injoignable » ; la porte en a besoin pour voir
// qu'une version est arrêtée.
func dialVersion(target string) (net.Conn, error) {
	conn, err := net.Dial("udp", target)
	if err != nil {
		return nil, err
	}
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	var ioctlErr error
	err = raw.Control(func(fd uintptr) {
		report, returned := uint32(1), uint32(0)
		ioctlErr = windows.WSAIoctl(windows.Handle(fd), windows.SIO_UDP_CONNRESET,
			(*byte)(unsafe.Pointer(&report)), uint32(unsafe.Sizeof(report)), nil, 0, &returned, nil, 0) //nolint:gosec // paramètre de WSAIoctl
	})
	if err = errors.Join(err, ioctlErr); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}
