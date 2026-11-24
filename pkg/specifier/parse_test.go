package specifier

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected Specifier
	}{
		{
			name:  "link specifier",
			input: "./local/package",
			expected: &LinkSpecifier{
				Path: "./local/package",
			},
		},
		{
			name:  "link specifier with alias",
			input: "pkg@link:./local/package",
			expected: &LinkSpecifier{
				Path:  "./local/package",
				alias: "pkg",
			},
		},
		{
			name:  "file specifier",
			input: "file:./local/package",
			expected: &FileSpecifier{
				Path: "./local/package",
			},
		},
		{
			name:  "file specifier with alias",
			input: "pkg@file:./local/package",
			expected: &FileSpecifier{
				Path:  "./local/package",
				alias: "pkg",
			},
		},
		{
			name:  "request specifier",
			input: "@scope/pkg",
			expected: &RegistrySpecifier{
				Scheme: "npm",
				Name:   "@scope/pkg",
			},
		},
		{
			name:  "request specifier",
			input: "alias@npm:@scope/pkg",
			expected: &RegistrySpecifier{
				Scheme: "npm",
				Name:   "@scope/pkg",
				alias:  "alias",
			},
		},
		{
			name:  "request specifier with proto",
			input: "jsr:@scope/pkg",
			expected: &RegistrySpecifier{
				Scheme: "jsr",
				Name:   "@scope/pkg",
			},
		},
		{
			name:  "request specifier with version",
			input: "@scope/pkg@5.6.7",
			expected: &RegistrySpecifier{
				Scheme:  "npm",
				Name:    "@scope/pkg",
				Version: "5.6.7",
			},
		},
		{
			name:  "request specifier with alias, proto, version",
			input: "alias@jsr:@scope/pkg@5.6.7",
			expected: &RegistrySpecifier{
				Scheme:  "jsr",
				Name:    "@scope/pkg",
				Version: "5.6.7",
				alias:   "alias",
			},
		},

		{
			name:  "request specifier with subpath",
			input: "@scope/pkg/path/to.js",
			expected: &RegistrySpecifier{
				Scheme:  "npm",
				Name:    "@scope/pkg",
				Subpath: "path/to.js",
			},
		},
		{
			name:  "request specifier with version and subpath",
			input: "@scope/pkg@5.6.7/path/to.js",
			expected: &RegistrySpecifier{
				Scheme:  "npm",
				Name:    "@scope/pkg",
				Version: "5.6.7",
				Subpath: "path/to.js",
			},
		},
		{
			name:  "request specifier with proto and subpath",
			input: "jsr:@scope/pkg/sub/mod.ts",
			expected: &RegistrySpecifier{
				Scheme:  "jsr",
				Name:    "@scope/pkg",
				Subpath: "sub/mod.ts",
			},
		},
		{
			name:  "unscoped request specifier with proto and subpath",
			input: "npm:pkg/lib/index.js",
			expected: &RegistrySpecifier{
				Scheme:  "npm",
				Name:    "pkg",
				Subpath: "lib/index.js",
			},
		},
		{
			name:  "request specifier with alias, proto, version and subpath",
			input: "alias@npm:@scope/pkg@5.6.7/path/to.js",
			expected: &RegistrySpecifier{
				Scheme:  "npm",
				Name:    "@scope/pkg",
				Version: "5.6.7",
				Subpath: "path/to.js",
				alias:   "alias",
			},
		},
		{
			name:  "git specifier",
			input: "user/repo",
			expected: &GitSpecifier{
				Provider: "github",
				URL:      defaultParser.joinGitURL("github", "user", "repo"),
				User:     "user",
				Repo:     "repo",
			},
		},
		{
			name:  "git specifier with commit",
			input: "user/repo#commit",
			expected: &GitSpecifier{
				Provider: "github",
				URL:      defaultParser.joinGitURL("github", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				Commit:   "commit",
			},
		},
		{
			name:  "git specifier with semver",
			input: "user/repo#semver:^1.2.3",
			expected: &GitSpecifier{
				Provider: "github",
				URL:      defaultParser.joinGitURL("github", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				Semver:   "^1.2.3",
			},
		},
		{
			name:  "git specifier with provider",
			input: "gitlab:user/repo",
			expected: &GitSpecifier{
				Provider: "gitlab",
				URL:      defaultParser.joinGitURL("gitlab", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				GitFlag:  GitFlag{},
			},
		},

		{
			name:  "git specifier with subpath",
			input: "user/repo/packages/foo",
			expected: &GitSpecifier{
				Provider: "github",
				URL:      defaultParser.joinGitURL("github", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				Subpath:  "packages/foo",
			},
		},
		{
			name:  "git specifier with subpath and commit",
			input: "user/repo/packages/foo#commit",
			expected: &GitSpecifier{
				Provider: "github",
				URL:      defaultParser.joinGitURL("github", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				Subpath:  "packages/foo",
				Commit:   "commit",
			},
		},
		{
			name:  "git specifier with path fragment",
			input: "user/repo#path:/packages/foo",
			expected: &GitSpecifier{
				Provider: "github",
				URL:      defaultParser.joinGitURL("github", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				Subpath:  "packages/foo",
			},
		},
		{
			name:  "git specifier with provider and subpath",
			input: "gitlab:user/repo/packages/foo",
			expected: &GitSpecifier{
				Provider: "gitlab",
				URL:      defaultParser.joinGitURL("gitlab", "user", "repo"),
				User:     "user",
				Repo:     "repo",
				Subpath:  "packages/foo",
				GitFlag:  GitFlag{},
			},
		},

		{
			name:  "git+https specifier",
			input: "git+https://github.com/user/repo.git",
			expected: &GitSpecifier{
				URL:     mustParseURL("https://github.com/user/repo.git"),
				GitFlag: GitFlag{},
			},
		},
		{
			name:  "git+https specifier with commit",
			input: "git+https://github.com/user/repo.git#commit",
			expected: &GitSpecifier{
				URL:    mustParseURL("https://github.com/user/repo.git#commit"),
				Commit: "commit",
			},
		},
		{
			name:  "git+https specifier with subpath",
			input: "git+https://github.com/user/repo.git#path:/packages/foo",
			expected: &GitSpecifier{
				URL:     mustParseURL("https://github.com/user/repo.git#path:/packages/foo"),
				Subpath: "packages/foo",
			},
		},
		{
			name:  "git+https specifier with subpath and commit",
			input: "git+https://github.com/user/repo.git#path:/packages/foo&abcdef",
			expected: &GitSpecifier{
				URL:     mustParseURL("https://github.com/user/repo.git#path:/packages/foo&abcdef"),
				Subpath: "packages/foo",
				Commit:  "abcdef",
			},
		},

		{
			name:  "scp-like git specifier",
			input: "git@github.com:user/repo.git",
			expected: &GitSpecifier{
				URL: mustParseURL("ssh://git@github.com/user/repo.git"),
				SCP: "git@github.com:user/repo.git",
			},
		},
		{
			name:  "scp-like git specifier with alias",
			input: "alias@git@github.com:user/repo.git",
			expected: &GitSpecifier{
				URL:   mustParseURL("ssh://git@github.com/user/repo.git"),
				SCP:   "git@github.com:user/repo.git",
				alias: "alias",
			},
		},
		{
			name:  "scp-like git specifier with commit",
			input: "git@github.com:user/repo.git#main",
			expected: &GitSpecifier{
				URL:    mustParseURL("ssh://git@github.com/user/repo.git"),
				SCP:    "git@github.com:user/repo.git",
				Commit: "main",
			},
		},
		{
			name:  "scp-like git specifier with subpath and semver",
			input: "git@github.com:user/repo.git#path:/packages/foo&semver:^1.0.0",
			expected: &GitSpecifier{
				URL:     mustParseURL("ssh://git@github.com/user/repo.git"),
				SCP:     "git@github.com:user/repo.git",
				Subpath: "packages/foo",
				Semver:  "^1.0.0",
			},
		},
		{
			name:  "url specifier",
			input: "https://example.com/package.tar.gz",
			expected: &URLSpecifier{
				URL: mustParseURL("https://example.com/package.tar.gz"),
			},
		},
		{
			name:  "url specifier with alias",
			input: "alias@https://example.com/package.tar.gz",
			expected: &URLSpecifier{
				URL:   mustParseURL("https://example.com/package.tar.gz"),
				alias: "alias",
			},
		},
		{
			name:  "url specifier with alias",
			input: "@scope/alias@https://example.com/package.tar.gz",
			expected: &URLSpecifier{
				URL:   mustParseURL("https://example.com/package.tar.gz"),
				alias: "@scope/alias",
			},
		},
		{
			name:  "workspace specifier",
			input: "workspace:*",
			expected: &WorkspaceSpecifier{
				Version: "*",
			},
		},
		{
			name:  "workspace specifier with alias",
			input: "alias@workspace:*",
			expected: &WorkspaceSpecifier{
				alias:   "alias",
				Name:    "alias",
				Version: "*",
			},
		},
		{
			name:  "workspace specifier with alias and name",
			input: "alias@workspace:@scope/pkg@*",
			expected: &WorkspaceSpecifier{
				alias:   "alias",
				Name:    "@scope/pkg",
				Version: "*",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := Parse(tc.input)
			if err != nil {
				t.Errorf("Unexpected error: %v", err)
			}
			if !reflect.DeepEqual(actual, tc.expected) {
				t.Errorf("Expected %#v, but got %#v", tc.expected, actual)
			}
		})
	}
}
