//go:build !windows

package dev

import "syscall"

const connRefused = syscall.ECONNREFUSED
