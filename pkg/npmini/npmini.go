package npmini

import (
	"bytes"
	"os"
	"strings"

	"gopkg.in/ini.v1"
)

type NpmINI ini.File

func newOptions() ini.LoadOptions {
	return ini.LoadOptions{
		AllowShadows:             true,
		PreserveSurroundedQuote:  true,
		SpaceBeforeInlineComment: true,
		IgnoreInlineComment:      true,
		KeyValueDelimiters:       "=",
	}
}

func New() *NpmINI {
	ni, _ := Load([]byte(""))
	return ni
}

func Load(source any) (*NpmINI, error) {
	ni, err := ini.LoadSources(newOptions(), source)
	if err != nil {
		return nil, err
	}
	return (*NpmINI)(ni), nil
}

func (n *NpmINI) INI() *ini.File {
	return (*ini.File)(n)
}

func (n *NpmINI) Section(name string) *ini.Section {
	return (*ini.File)(n).Section(name)
}

func (n *NpmINI) rootSection() *ini.Section {
	return n.Section("")
}

func (n *NpmINI) getKey(name string) (*ini.Key, bool) {
	sec := n.rootSection()
	key, _ := sec.GetKey(name)
	return key, key != nil
}

func (n *NpmINI) Get(name string) (string, bool) {
	key, ok := n.getKey(name)
	if !ok {
		return "", false
	}
	return os.ExpandEnv(unquote(key.String())), true
}

// unquote strips the quotes kept by ini.LoadOptions.PreserveSurroundedQuote.
func unquote(value string) string {
	if len(value) >= 2 {
		if quote := value[0]; (quote == '"' || quote == '\'') && value[len(value)-1] == quote {
			return value[1 : len(value)-1]
		}
	}
	return value
}

func (n *NpmINI) GetArray(name string) []string {
	key, ok := n.getKey(name + "[]")
	if ok {
		vals := key.ValueWithShadows()
		var out []string
		for _, v := range vals {
			out = append(out, os.ExpandEnv(unquote(v)))
		}
		return out
	}
	return nil
}

func (n *NpmINI) Set(name, value string) bool {
	key, ok := n.getKey(name)
	if ok {
		if unquote(key.String()) == value {
			return false
		}
		key.SetValue(value)
	} else {
		_, _ = n.rootSection().NewKey(name, value)
	}
	return true
}

func (n *NpmINI) SetArray(key string, values []string) {
	sec := n.rootSection()
	sec.DeleteKey(key)
	sec.DeleteKey(key + "[]")

	for _, v := range values {
		_, _ = sec.NewKey(key+"[]", v)
	}
}

func (n *NpmINI) Delete(key string) bool {
	sec := n.rootSection()
	result := false
	if sec.HasKey(key) {
		sec.DeleteKey(key)
		result = true
	}
	if sec.HasKey(key + "[]") {
		sec.DeleteKey(key + "[]")
		result = true
	}
	return result
}

func (n *NpmINI) Bytes() []byte {
	b := new(bytes.Buffer)
	_, _ = n.INI().WriteTo(b)
	return b.Bytes()
}

func (n *NpmINI) String() string {
	b := new(strings.Builder)
	_, _ = n.INI().WriteTo(b)
	return b.String()
}

// IsSecretKey reports whether a .npmrc key holds a credential.
func IsSecretKey(name string) bool {
	colon := strings.LastIndex(name, ":")
	if colon != -1 {
		name = name[colon+1:]
	}
	switch strings.ToLower(name) {
	case "_auth", "_authtoken", "_password":
		return true
	default:
		return false
	}
}

// Redacted returns the INI content with credential values masked, for safe display.
func (n *NpmINI) Redacted() string {
	clone := n.Clone()
	for _, key := range clone.rootSection().Keys() {
		if IsSecretKey(key.Name()) {
			key.SetValue("***")
		}
	}
	return clone.String()
}

func (n *NpmINI) Merge(m ...*NpmINI) {
	sec := n.rootSection()
	for _, f := range m {
		if f == nil {
			continue
		}
		src := f.rootSection()
		mergeSection(src, sec)
	}
}

func (n *NpmINI) Clone() *NpmINI {
	return (*NpmINI)(cloneFile(n.INI()))
}

func cloneFile(f *ini.File) *ini.File {
	// Keep the same load options so shadowed (repeated) keys and quoting survive the copy.
	dst := ini.Empty(newOptions())
	for _, secName := range f.SectionStrings() {
		srcSec := f.Section(secName)
		dstSec, _ := dst.NewSection(secName)
		dstSec.Comment = srcSec.Comment
		for _, k := range srcSec.Keys() {
			// Shadowed keys ("key[]=a", "key[]=b") share one *Key; every shadow must be copied.
			for i, v := range k.ValueWithShadows() {
				newKey, err := dstSec.NewKey(k.Name(), v)
				if err != nil {
					continue
				}
				if i == 0 {
					newKey.Comment = k.Comment
				}
			}
		}
	}
	return dst
}

func mergeSection(src *ini.Section, dst *ini.Section) {
	for _, k := range src.Keys() {
		name := k.Name()
		dst.DeleteKey(name)

		for _, v := range k.ValueWithShadows() {
			_, _ = dst.NewKey(name, v)
		}
	}
}
