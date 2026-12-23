//go:build unix

package engine

import "syscall"

const errPortUsed = syscall.EADDRINUSE
