package sync_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	sapSync "github.com/SAP-samples/sap-devs-cli/internal/sync"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeTestZip(t *testing.T, entryName, content string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	w := zip.NewWriter(buf)
	f, err := w.Create(entryName)
	require.NoError(t, err)
	_, err = f.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func withRoutedTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs:            pool,
			InsecureSkipVerify: true,
		},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	restore := sapSync.SetArchiveTransportForTest(tr)
	t.Cleanup(restore)
	return srv
}

func TestFetcher_DownloadsAndExtractsZip(t *testing.T) {
	zipBytes := makeTestZip(t, "sap-devs-cli-main/content/packs/cap/pack.yaml", "id: cap\nname: CAP\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	dest := t.TempDir()
	err := sapSync.FetchArchive(srv.URL, dest, "")
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(dest, "content", "packs", "cap", "pack.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "id: cap")
}

func TestFetcher_BlocksZipSlip(t *testing.T) {
	zipBytes := makeTestZip(t, "repo-abc123/../../evil.txt", "malicious content")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	dest := t.TempDir()
	err := sapSync.FetchArchive(srv.URL, dest, "")
	assert.Error(t, err, "zip slip should be blocked")
	assert.Contains(t, err.Error(), "zip slip blocked")
}

func TestFetcher_AuthRedirectReturnsActionableError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html>Login page</html>"))
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()

	dest := t.TempDir()
	err := sapSync.FetchArchive(srv.URL+"/repo.zip", dest, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "authentication required")
	assert.Contains(t, err.Error(), "GH_TOKEN")
	assert.Contains(t, err.Error(), "sap-devs config token")
}

func TestFetcher_SendsAuthHeaderToAllowlistedGitHubAndGHEHosts(t *testing.T) {
	zipBytes := makeTestZip(t, "repo-main/content/pack.yaml", "id: test\n")

	t.Setenv("GITHUB_ENTERPRISE_HOST", "ghe.internal.example.com")

	var gotByHost = make(map[string]string)
	withRoutedTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotByHost[r.Host] = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))

	for _, rawURL := range []string{
		"https://github.com/SAP-samples/sap-devs-cli/archive/refs/heads/main.zip",
		"https://codeload.github.com/SAP-samples/sap-devs-cli/zip/refs/heads/main",
		"https://github.tools.sap/org/repo/archive/refs/heads/main.zip",
		"https://sub.github.tools.sap/org/repo/archive/refs/heads/main.zip",
		"https://ghe.internal.example.com/org/repo/archive/refs/heads/main.zip",
	} {
		u, _ := url.Parse(rawURL)
		require.NoError(t, sapSync.FetchArchive(rawURL, t.TempDir(), "mytoken"))
		assert.Equal(t, "token mytoken", gotByHost[u.Host], "expected token for %s", rawURL)
	}
}

func TestFetcher_NeverSendsTokenToForeignHostOrAcrossForeignRedirects(t *testing.T) {
	zipBytes := makeTestZip(t, "repo-main/content/pack.yaml", "id: test\n")

	var foreignAuth, redirectTargetAuth string
	withRoutedTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "gitlab.thirdparty.example.com":
			foreignAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		case "github.com":
			assert.Equal(t, "token secret-gh-pat", r.Header.Get("Authorization"))
			http.Redirect(w, r, "https://cdn.thirdparty.example.com/archive.zip", http.StatusFound)
		case "cdn.thirdparty.example.com":
			redirectTargetAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		}
	}))

	// 1. Direct fetch from non-GitHub company_repo host must NOT attach token
	require.NoError(t, sapSync.FetchArchive("https://gitlab.thirdparty.example.com/org/repo/archive/main.zip", t.TempDir(), "secret-gh-pat"))
	assert.Empty(t, foreignAuth, "GitHub token must never be sent to foreign host")

	// 2. Redirect from github.com to third-party host must strip Authorization header
	require.NoError(t, sapSync.FetchArchive("https://github.com/org/repo/archive/main.zip", t.TempDir(), "secret-gh-pat"))
	assert.Empty(t, redirectTargetAuth, "GitHub token must be stripped on redirect to foreign host")
}

func TestFetcher_NoAuthHeaderWhenTokenEmpty(t *testing.T) {
	var gotAuth string
	zipBytes := makeTestZip(t, "repo-main/content/pack.yaml", "id: test\n")

	withRoutedTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))

	require.NoError(t, sapSync.FetchArchive("https://github.com/org/repo/archive/main.zip", t.TempDir(), ""))
	assert.Equal(t, "", gotAuth)
}

func TestFetcher_RetriesWithoutTokenOn404Or401(t *testing.T) {
	var authHeaders []string
	zipBytes := makeTestZip(t, "repo-main/content/pack.yaml", "id: test\n")

	withRoutedTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		authHeaders = append(authHeaders, auth)
		if auth != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))

	dest := t.TempDir()
	err := sapSync.FetchArchive("https://github.com/SAP-samples/sap-devs-cli/archive/refs/heads/main.zip", dest, "stale-or-ghe-token")
	require.NoError(t, err)
	assert.Equal(t, []string{"token stale-or-ghe-token", ""}, authHeaders)

	data, err := os.ReadFile(filepath.Join(dest, "content", "pack.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "id: test")
}
