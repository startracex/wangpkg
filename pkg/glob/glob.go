package glob

import (
	"path/filepath"
	"regexp"
	"strings"
)

func GlobToRegExpString(pattern string, globstar, caseInsensitive bool) string {
	if pattern == "" {
		return "^$"
	}

	sb := new(strings.Builder)
	if caseInsensitive {
		sb.Grow(len(pattern)*2 + 6)
		sb.WriteString("(?i)^")
	} else {
		sb.Grow(len(pattern)*2 + 2)
		sb.WriteByte('^')
	}

	inGroup := false
	escaping := false
	slashBeforeGlobstar := false
	runes := []rune(pattern)
	braces := balancedBraces(runes)

	for i := 0; i < len(runes); i++ {
		r := runes[i]

		if escaping {
			sb.WriteString(regexp.QuoteMeta(string(r)))
			escaping = false
			continue
		}

		switch r {
		case '\\':
			escaping = true

		case '/':
			// The separator before ** is emitted by the globstar branch, which also covers the zero-segment case.
			if globstar && i+2 < len(runes) && runes[i+1] == '*' && runes[i+2] == '*' {
				slashBeforeGlobstar = true
				continue
			}
			sb.WriteByte('/')

		case '.', '+', '^', '$', '(', ')', '|':
			sb.WriteByte('\\')
			sb.WriteRune(r)

		case '?':
			sb.WriteString(`[^/]`)

		case '*':
			if globstar {
				if i+1 < len(runes) && runes[i+1] == '*' {
					// ** detected
					if i+2 < len(runes) && runes[i+2] == '/' {
						// **/ pattern
						if i+3 >= len(runes) {
							if slashBeforeGlobstar {
								sb.WriteString("(?:/.*)?")
							} else {
								sb.WriteString("(?:.*)?")
							}
							i += 2
						} else {
							sb.WriteString("(?:.*/)?")
							i += 2
						}
					} else {
						switch {
						case i+2 < len(runes):
							sb.WriteString("(?:.*/)?")
							i++
						case slashBeforeGlobstar:
							// "/**" at the end keeps matching the directory itself but no longer its siblings.
							sb.WriteString("(?:/.*)?")
							i++
						case i+1 < len(runes) && runes[i+1] == '*':
							sb.WriteString("(?:.*)?")
							i++
						default:
							sb.WriteString(".*")
							i++
						}
					}
				} else {
					sb.WriteString("[^/]*")
				}
			} else {
				switch {
				case i+1 < len(runes) && runes[i+1] == '/':
					sb.WriteString("(?:.*/)?")
					i++
				default:
					sb.WriteString(".*")
				}
			}
			slashBeforeGlobstar = false

		case '[':
			end, expr, ok := parseCharClass(runes, i)
			if !ok {
				sb.WriteString(`\[`)
				continue
			}
			sb.WriteString(expr)
			i = end

		case '{':
			if !braces {
				sb.WriteString(`\{`)
				continue
			}
			inGroup = true
			sb.WriteByte('(')

		case '}':
			if !braces {
				sb.WriteString(`\}`)
				continue
			}
			inGroup = false
			sb.WriteByte(')')

		case ',':
			if inGroup {
				sb.WriteByte('|')
			} else {
				sb.WriteByte(',')
			}

		default:
			sb.WriteString(regexp.QuoteMeta(string(r)))
		}
	}

	sb.WriteByte('$')
	return sb.String()
}

func GlobToRegExp(glob string, globstar, caseInsensitive bool) *regexp.Regexp {
	return regexp.MustCompile(GlobToRegExpString(glob, globstar, caseInsensitive))
}

func parseCharClass(runes []rune, start int) (end int, class string, ok bool) {
	j := start + 1
	negate := false
	if j < len(runes) && runes[j] == '!' {
		negate = true
		j++
	}
	for ; j < len(runes) && runes[j] != ']'; j++ {
	}
	if j >= len(runes) || j == start+1 || (negate && j == start+2) {
		return 0, "", false
	}

	contentStart := start + 1
	body := new(strings.Builder)
	if negate {
		body.WriteString("[^")
		contentStart = start + 2
	} else {
		body.WriteByte('[')
	}
	writeClassBody(body, runes[contentStart:j])
	body.WriteByte(']')

	return j, body.String(), true
}

func writeClassBody(dst *strings.Builder, content []rune) {
	for k, r := range content {
		switch {
		case r != '-':
			dst.WriteString(regexp.QuoteMeta(string(r)))
		case k == 0 || k == len(content)-1 || content[k-1] > content[k+1]:
			dst.WriteString(`\-`)
		default:
			dst.WriteByte('-')
		}
	}
}

func balancedBraces(runes []rune) bool {
	depth := 0
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

type Options struct {
	Dir             string
	Absolute        bool
	DirOnly         bool
	FileOnly        bool
	CaseInsensitive bool
	FollowSymlinks  bool
	Slash           bool
	GlobStar        bool
	ExpandDirs      bool
}

func isUnderExpandedDir(relPath string, expandedDirs map[string]struct{}) bool {
	dir := relPath
	for {
		idx := strings.LastIndexByte(dir, '/')
		if idx < 0 {
			break
		}
		dir = dir[:idx]
		if _, ok := expandedDirs[dir]; ok {
			return true
		}
	}
	return false
}

func MatchPatterns(patterns []string, s string, globstar, caseInsensitive bool) bool {
	var includes, excludes []*regexp.Regexp

	for _, p := range patterns {
		p, isExclude := strings.CutPrefix(p, "!")
		p = filepath.ToSlash(filepath.Clean(p))
		re := GlobToRegExp(p, globstar, caseInsensitive)
		if isExclude {
			excludes = append(excludes, re)
		} else {
			includes = append(includes, re)
		}
	}

	for _, value := range excludes {
		if value.MatchString(s) {
			return false
		}
	}
	for _, value := range includes {
		if value.MatchString(s) {
			return true
		}
	}
	return false
}
