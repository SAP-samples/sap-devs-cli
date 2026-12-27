package sync

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	gosync "sync"
	"time"
)

var trustedGitHubHosts = map[string]bool{
	"github.com":                true,
	"api.github.com":            true,
	"codeload.github.com":       true,
	"raw.githubusercontent.com": true,
}

// IsTrustedGitHubURL reports whether u is an https:// URL on an official GitHub host,
// *.github.tools.sap, or the configured GITHUB_ENTERPRISE_HOST.
func IsTrustedGitHubURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	if trustedGitHubHosts[host] {
		return true
	}
	if host == "github.tools.sap" || strings.HasSuffix(host, ".github.tools.sap") {
		return true
	}
	if ghe := normalizeGHEHost(os.Getenv("GITHUB_ENTERPRISE_HOST")); ghe != "" {
		if host == ghe || host == "api."+ghe || host == "codeload."+ghe || host == "raw."+ghe {
			return true
		}
	}
	return false
}

// IsTrustedGitHubURLString parses rawURL and reports whether it is eligible to receive
// the user's GitHub authentication token.
func IsTrustedGitHubURLString(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return IsTrustedGitHubURL(u)
}

func normalizeGHEHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Hostname()
		}
	} else if idx := strings.IndexByte(s, '/'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if s == "" || strings.HasPrefix(s, ".") || strings.ContainsAny(s, "* \t\r\n/\\@") {
		return ""
	}
	return s
}

func newArchiveHTTPClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   2 * time.Minute,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			if !IsTrustedGitHubURL(req.URL) {
				req.Header.Del("Authorization")
			} else if len(via) > 0 {
				if auth := via[0].Header.Get("Authorization"); auth != "" && req.Header.Get("Authorization") == "" && IsTrustedGitHubURL(via[0].URL) {
					req.Header.Set("Authorization", auth)
				}
			}
			return nil
		},
	}
}

var (
	archiveClientMu   gosync.RWMutex
	archiveHTTPClient = newArchiveHTTPClient(nil)
)

// SetArchiveTransportForTest swaps the underlying RoundTripper on the archive HTTP client
// while preserving redirect token-stripping rules. Returns a restore callback.
func SetArchiveTransportForTest(rt http.RoundTripper) func() {
	archiveClientMu.Lock()
	prev := archiveHTTPClient
	archiveHTTPClient = newArchiveHTTPClient(rt)
	archiveClientMu.Unlock()
	return func() {
		archiveClientMu.Lock()
		archiveHTTPClient = prev
		archiveClientMu.Unlock()
	}
}

func currentArchiveHTTPClient() *http.Client {
	archiveClientMu.RLock()
	defer archiveClientMu.RUnlock()
	return archiveHTTPClient
}

// FetchArchive downloads a zip archive from rawURL and extracts it to destDir.
// If token is non-empty and rawURL targets an allowlisted GitHub/GHE host over https://,
// it is sent as an Authorization header (and stripped on redirects to foreign hosts).
// Existing files are overwritten; directories are created as needed.
// GitHub/GitLab archives include a top-level directory prefix which is stripped.
func FetchArchive(rawURL, destDir, token string) error {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse URL: %w", err)
	}

	effectiveToken := ""
	if token != "" && IsTrustedGitHubURL(parsedURL) {
		effectiveToken = token
	}

	resp, err := doArchiveRequest(rawURL, effectiveToken)
	if err != nil {
		return err
	}
	if effectiveToken != "" && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) {
		resp.Body.Close()
		resp, err = doArchiveRequest(rawURL, "")
		if err != nil {
			return err
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch %s: HTTP %d", rawURL, resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	// Auth redirect detection: if we ended up on the login page, surface a clear error.
	// Check resp.Request.URL (the final URL after redirects) for a /login path on the same host.
	if resp.Request != nil && resp.Request.URL != nil && resp.Request.URL.Hostname() == parsedURL.Hostname() && strings.Contains(resp.Request.URL.Path, "/login") {
		return fmt.Errorf("authentication required for %s — set GH_TOKEN or run 'sap-devs config token'", parsedURL.Host)
	}

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		if resp.StatusCode == http.StatusOK {
			return fmt.Errorf("open zip: %w — server returned non-zip content; if %s requires authentication, set GH_TOKEN or run 'sap-devs config token'", err, parsedURL.Host)
		}
		return fmt.Errorf("open zip: %w", err)
	}

	// Strip one leading path component (GitHub archives include repo-name-sha/ prefix)
	strip := zipStripPrefix(zr)

	absBase, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("resolve destDir: %w", err)
	}

	for _, f := range zr.File {
		name := strings.TrimPrefix(f.Name, strip)
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		dest := filepath.Join(absBase, filepath.FromSlash(name))
		// Zip slip guard: ensure destination is within destDir
		if !strings.HasPrefix(dest, absBase+string(os.PathSeparator)) {
			return fmt.Errorf("zip slip blocked: %q escapes destination", f.Name)
		}
		if err := extractFile(f, dest); err != nil {
			return err
		}
	}
	return nil
}

func doArchiveRequest(rawURL, token string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil) //nolint:gosec // URL comes from user config, not untrusted input
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	if token != "" && IsTrustedGitHubURL(req.URL) {
		req.Header.Set("Authorization", "token "+token)
	}
	resp, err := currentArchiveHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", rawURL, err)
	}
	return resp, nil
}

func zipStripPrefix(zr *zip.Reader) string {
	for _, f := range zr.File {
		parts := strings.SplitN(f.Name, "/", 2)
		if len(parts) == 2 {
			return parts[0] + "/"
		}
	}
	return ""
}

func extractFile(f *zip.File, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return fmt.Errorf("create dir for %s: %w", dest, err)
	}
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open zip entry %s: %w", f.Name, err)
	}
	defer rc.Close()
	out, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("create %s: %w", dest, err)
	}
	defer out.Close()
	if _, err = io.Copy(out, rc); err != nil {
		return fmt.Errorf("write %s: %w", dest, err)
	}
	return nil
}
