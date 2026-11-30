//go:build windows

package osutil

import "golang.org/x/sys/windows"

// errNotSameDevice is the error a rename returns when source and destination are on different volumes.
const errNotSameDevice = windows.ERROR_NOT_SAME_DEVICE
