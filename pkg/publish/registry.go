package publish

import (
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/startracex/wangpkg/pkg/httputil"
	"github.com/startracex/wangpkg/pkg/manifest"
	"github.com/startracex/wangpkg/pkg/npmini"
)

func Registry(m *manifest.Manifest, ni *npmini.NpmINI) (*url.URL, error) {
	if s := m.PublishConfig.Registry; s != "" {
		u, err := url.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("invalid publishConfig.registry %q: %w", s, err)
		}
		if u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("invalid publishConfig.registry %q", s)
		}
		return u, nil
	}
	if ni == nil {
		return nil, fmt.Errorf("no npm config to resolve the registry of %s", m.Name)
	}
	u, err := ni.GetRegistry(m.Name)
	if err != nil {
		return nil, fmt.Errorf("resolve registry for %s: %w", m.Name, err)
	}
	return u, nil
}

// Published reports whether version of name is already on the registry.
func Published(reg *url.URL, rt http.RoundTripper, name, version string) (bool, error) {
	if reg == nil {
		return false, fmt.Errorf("registry is required to check whether %s@%s is published", name, version)
	}
	req, err := http.NewRequest(http.MethodGet, reg.JoinPath(name, version).String(), nil)
	if err != nil {
		return false, fmt.Errorf("build request for %s@%s: %w", name, version, err)
	}
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return false, fmt.Errorf("check whether %s@%s is published: %w", name, version, err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode >= 200 && resp.StatusCode < 300, nil
}

// Visibility reports whether name is public on the registry.
func Visibility(reg *url.URL, rt http.RoundTripper, name string) (bool, error) {
	if reg == nil {
		return false, fmt.Errorf("registry is required to read the visibility of %s", name)
	}
	req, err := http.NewRequest(http.MethodGet, reg.JoinPath(fmt.Sprintf("/-/package/%s/visibility", url.PathEscape(name))).String(), nil)
	if err != nil {
		return false, fmt.Errorf("build visibility request for %s: %w", name, err)
	}
	result, err := httputil.DecodeJSON[struct {
		Public bool `json:"public"`
	}](rt.RoundTrip(req))
	if err != nil {
		return false, fmt.Errorf("read visibility of %s: %w", name, err)
	}
	return result.Public, nil
}

// PublishContent publishes package to the registry.
func PublishContent(reg *url.URL, rt http.RoundTripper, name string, body io.Reader) error {
	if reg == nil {
		return fmt.Errorf("registry is required to publish %s", name)
	}
	req, err := http.NewRequest(http.MethodPut, reg.JoinPath(url.PathEscape(name)).String(), body)
	if err != nil {
		return fmt.Errorf("build publish request for %s: %w", name, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httputil.CheckResponse(rt.RoundTrip(req))
	if err != nil {
		return fmt.Errorf("publish %s: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	return nil
}
