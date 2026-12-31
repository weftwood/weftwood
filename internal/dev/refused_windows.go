package dev

import "golang.org/x/sys/windows"

// The network returns this one. syscall.ECONNREFUSED never matches on Windows.
const connRefused = windows.WSAECONNREFUSED
