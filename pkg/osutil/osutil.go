package osutil

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"

	junction "github.com/nyaosorg/go-windows-junction"
)

func CaseInsensitive() bool {
	return runtime.GOOS == "windows"
}

func RemoveIfExist(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func RemoveDirIfEmpty(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(entries) == 0 {
		return os.Remove(path)
	}
	return nil
}

func WriteFileIfNotEqual(path string, content []byte, perm os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(content, old) {
		return nil
	}
	return os.WriteFile(path, content, perm)
}

func WriteFileIfNotExist(path string, content []byte, perm os.FileMode) error {
	_, err := os.Stat(path)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(path, content, perm)
}

func CopyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }()

	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		_ = dstFile.Close()
		return err
	}
	// Close explicitly: a deferred Close would swallow a flush error and report success
	// for a file that was never fully written.
	return dstFile.Close()
}

func CopyFileIfAbsent(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	return CopyFile(src, dst)
}

func isCrossDevice(err error) bool {
	return errors.Is(err, errNotSameDevice)
}

func MoveFile(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !isCrossDevice(err) {
		return err
	}
	if err := CopyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

func MoveFileIfAbsent(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if _, statErr := os.Lstat(dst); statErr == nil {
		_ = os.Remove(src)
		return nil
	}
	if !isCrossDevice(err) {
		return err
	}
	if copyErr := CopyFile(src, dst); copyErr != nil {
		if _, statErr := os.Lstat(dst); statErr == nil {
			_ = os.Remove(src)
			return nil
		}
		return copyErr
	}
	return os.Remove(src)
}

func Symlink(oldpath, newpath string) error {
	oldStat, err := os.Stat(oldpath)
	if err != nil {
		return err
	}

	if newInfo, err := os.Lstat(newpath); err == nil {
		isLink := newInfo.Mode()&os.ModeSymlink != 0 || newInfo.Mode()&fs.ModeIrregular != 0
		if isLink {
			if dest, err := os.Stat(newpath); err == nil && os.SameFile(dest, oldStat) {
				return nil
			}
			if err := os.Remove(newpath); err != nil {
				return err
			}
		} else if dest, err := os.Stat(newpath); err == nil && os.SameFile(dest, oldStat) {
			return nil
		} else {
			return fs.ErrExist
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return junction.Create(oldpath, newpath)
}
