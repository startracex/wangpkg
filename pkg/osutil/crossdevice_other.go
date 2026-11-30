//go:build !windows

package osutil

import "syscall"

// errNotSameDevice is the error a rename returns when source and destination are on different filesystems.
const errNotSameDevice = syscall.EXDEV
