package pack

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	ignore "github.com/sabhiram/go-gitignore"
	"github.com/startracex/wangpkg/pkg/fmtutil"
)

// ignoreRule is the ignore file found in one directory.
type ignoreRule struct {
	matcher *ignore.GitIgnore
	dir     string
}

// CollectOptions controls which entries CollectFiles returns.
type CollectOptions struct {
	GlobalIgnore    *ignore.GitIgnore
	IgnoreFileNames []string
	Absolute        bool
	DirOnly         bool
	FileOnly        bool
}

// CollectFiles walks rootDir, honouring the ignore files it finds on the way, and returns the entries that survive them.
func CollectFiles(rootDir string, opts CollectOptions) ([]string, error) {
	if opts.FileOnly && opts.DirOnly {
		return nil, fmt.Errorf("cannot set both FileOnly and DirOnly")
	}

	rootDir, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve absolute path: %w", err)
	}

	var rules []ignoreRule
	var result []string

	err = filepath.WalkDir(rootDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("collect %s: %w", path, err)
		}
		if path == rootDir {
			loadIgnoreRules(path, opts.IgnoreFileNames, &rules)
			return nil
		}
		name := d.Name()
		if opts.GlobalIgnore != nil && opts.GlobalIgnore.MatchesPath(name) {
			return skip(d)
		}

		if isIgnored(path, rules) {
			return skip(d)
		}

		if d.IsDir() {
			loadIgnoreRules(path, opts.IgnoreFileNames, &rules)
			if opts.FileOnly {
				return nil
			}
			result = append(result, collectPath(rootDir, path, opts.Absolute))
			return nil
		}

		if opts.DirOnly {
			return nil
		}
		result = append(result, collectPath(rootDir, path, opts.Absolute))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("collect files under %s: %w", rootDir, err)
	}

	return result, nil
}

// loadIgnoreRules appends the ignore rules declared in dir.
func loadIgnoreRules(dir string, ignoreFileNames []string, rules *[]ignoreRule) {
	for _, ignoreName := range ignoreFileNames {
		content, err := os.ReadFile(filepath.Join(dir, ignoreName))
		if err != nil {
			continue
		}
		lines := make([]string, 0, 8)
		for _, line := range splitLines(content) {
			lines = append(lines, string(line))
		}
		if len(lines) > 0 {
			*rules = append(*rules, ignoreRule{dir: dir, matcher: ignore.CompileIgnoreLines(lines...)})
		}
		return
	}
}

func collectPath(rootDir, path string, absolute bool) string {
	if absolute {
		return path
	}
	rel, err := filepath.Rel(rootDir, path)
	if err != nil {
		return path
	}
	return rel
}

// isIgnored reports whether a path is excluded by the ignore rule of any directory above it.
func isIgnored(path string, rules []ignoreRule) bool {
	for _, rule := range rules {
		if !hasDirPrefix(path, rule.dir) {
			continue
		}
		if rule.matcher.MatchesPath(filepath.ToSlash(path[len(rule.dir)+1:])) {
			return true
		}
	}
	return false
}

// hasDirPrefix reports whether path lies inside dir, without building relative paths.
func hasDirPrefix(path, dir string) bool {
	if len(path) <= len(dir) || !strings.HasPrefix(path, dir) {
		return false
	}
	return os.IsPathSeparator(path[len(dir)])
}

// skip tells WalkDir to descend no further into a directory, and to keep going for a file.
func skip(i interface{ IsDir() bool }) error {
	if i.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

// splitLines splits normalized content into lines.
func splitLines(b []byte) [][]byte {
	return bytes.Split(fmtutil.NormalizeToLF(b), []byte{'\n'})
}
