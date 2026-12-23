package main

import "syscall"

// tack vise Linux ; macOS n'est pris en charge que pour le développement.
const ioctlReadTermios = syscall.TIOCGETA
