package tutorials_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SAP-samples/sap-devs-cli/internal/tutorials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractImageRefs_RelativePaths(t *testing.T) {
	content := "Some text\n![cds commands](cds_commands.png)\nMore text\n![folder](folder_structure.png)\n"
	refs := tutorials.ExtractImageRefs(content, "btp-adai", "main", "cp-apm-nodejs-create-service")
	assert.Len(t, refs, 2)
	assert.Equal(t, "cds commands", refs[0].Alt)
	assert.Equal(t, "cds_commands.png", refs[0].OriginalPath)
	assert.Equal(t, "https://raw.githubusercontent.com/sap-tutorials/btp-adai/main/tutorials/cp-apm-nodejs-create-service/cds_commands.png", refs[0].URL)
}

func TestExtractImageRefs_AbsoluteURLs(t *testing.T) {
	content := "![logo](https://example.com/logo.png)\n"
	refs := tutorials.ExtractImageRefs(content, "repo", "main", "slug")
	assert.Len(t, refs, 1)
	assert.Equal(t, "https://example.com/logo.png", refs[0].URL)
	assert.Equal(t, "https://example.com/logo.png", refs[0].OriginalPath)
}

func TestExtractImageRefs_SkipsTraversals(t *testing.T) {
	content := "![bad](../../secret.png)\n"
	refs := tutorials.ExtractImageRefs(content, "repo", "main", "slug")
	assert.Len(t, refs, 1)
	assert.Equal(t, "../../secret.png", refs[0].URL) // not resolved
}

func TestExtractImageRefs_NoImages(t *testing.T) {
	content := "Just text, no images here.\n"
	refs := tutorials.ExtractImageRefs(content, "repo", "main", "slug")
	assert.Empty(t, refs)
}

// 1x1 red PNG for testing
var testPNG = func() []byte {
	b, _ := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8/5+hHgAHggJ/PchI7wAAAABJRU5ErkJggg==")
	return b
}()

var testGIF = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
var testJPEG = append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, bytes.Repeat([]byte{0x00}, 32)...)
var testWebP = []byte("RIFF\x14\x00\x00\x00WEBPVP8 \x08\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")

// withMockOfficialTLSServer wires a local TLS server to respond for allowlisted tutorial hosts
// using a simulated public global-unicast IP so all URL, redirect, IP, and MIME checks execute.
func withMockOfficialTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	restore := tutorials.SetImageTransportHooksForTest(
		func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("185.199.108.133")}}, nil
		},
		func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
		&tls.Config{
			RootCAs:            pool,
			InsecureSkipVerify: true, // cert is for 127.0.0.1 while SNI is raw.githubusercontent.com
		},
	)
	t.Cleanup(restore)
	return srv
}

func TestValidateSlug(t *testing.T) {
	assert.NoError(t, tutorials.ValidateSlug("cap-getting-started"))
	assert.NoError(t, tutorials.ValidateSlug("a"))
	assert.NoError(t, tutorials.ValidateSlug(strings.Repeat("a", 128)))

	for _, bad := range []string{
		"",
		"../../x",
		"../secret",
		"foo/bar",
		`foo\bar`,
		"-leading",
		"UpperCase",
		"has space",
		strings.Repeat("a", 129),
	} {
		assert.Error(t, tutorials.ValidateSlug(bad), "slug %q should be rejected", bad)
	}
}

func TestFetchImage_Success(t *testing.T) {
	withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG)
	}))

	cacheDir := t.TempDir()
	img, err := tutorials.FetchImage(context.Background(), "https://raw.githubusercontent.com/sap-tutorials/repo/main/tutorials/my-slug/test.png", cacheDir, "my-slug")
	require.NoError(t, err)
	assert.Equal(t, "image/png", img.MIMEType)
	assert.NotEmpty(t, img.Data)

	decoded, err := base64.StdEncoding.DecodeString(img.Data)
	require.NoError(t, err)
	assert.Equal(t, testPNG, decoded)
}

func TestFetchImage_CacheHit(t *testing.T) {
	var hits atomic.Int32
	withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG)
	}))

	cacheDir := t.TempDir()
	imgURL := "https://raw.githubusercontent.com/sap-tutorials/repo/main/tutorials/my-slug/test.png"

	_, err := tutorials.FetchImage(context.Background(), imgURL, cacheDir, "my-slug")
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())

	// Second fetch — must come from cache without hitting server
	img, err := tutorials.FetchImage(context.Background(), imgURL, cacheDir, "my-slug")
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())
	assert.Equal(t, "image/png", img.MIMEType)
	assert.NotEmpty(t, img.Data)
}

func TestFetchImage_404(t *testing.T) {
	withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))

	cacheDir := t.TempDir()
	_, err := tutorials.FetchImage(context.Background(), "https://raw.githubusercontent.com/sap-tutorials/repo/main/tutorials/my-slug/missing.png", cacheDir, "my-slug")
	assert.Error(t, err)
}

func TestFetchImage_SlugTraversalContained(t *testing.T) {
	var hits atomic.Int32
	withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(testPNG)
	}))

	parentDir := t.TempDir()
	cacheDir := filepath.Join(parentDir, "cache")
	require.NoError(t, os.MkdirAll(cacheDir, 0755))

	for _, badSlug := range []string{"../../evil", "../outside", "a/b", `a\b`, ".."} {
		_, err := tutorials.FetchImage(
			context.Background(),
			"https://raw.githubusercontent.com/sap-tutorials/repo/main/tutorials/cap/x.png",
			cacheDir,
			badSlug,
		)
		require.Error(t, err)
	}
	assert.Equal(t, int32(0), hits.Load(), "invalid slug must be rejected before any network request")

	// Ensure nothing was created outside cacheDir
	entries, err := os.ReadDir(parentDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "cache", entries[0].Name())
}

func TestFetchImage_RejectsSchemeAndHostViolations(t *testing.T) {
	cacheDir := t.TempDir()
	badURLs := []string{
		"http://raw.githubusercontent.com/sap-tutorials/repo/main/a.png",
		"http://127.0.0.1:8080/a.png",
		"https://127.0.0.1/a.png",
		"https://evil.example.com/a.png",
		"https://raw.githubusercontent.com.evil.com/a.png",
		"https://user:pass@raw.githubusercontent.com/a.png",
		"https://raw.githubusercontent.com:8443/a.png",
		"file:///etc/passwd",
	}
	for _, u := range badURLs {
		_, err := tutorials.FetchImage(context.Background(), u, cacheDir, "my-slug")
		assert.Error(t, err, "expected URL %q to be rejected", u)
	}
}

func TestFetchImage_BlocksPrivateLoopbackLinkLocalAndSpecialIPs(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1",
		"10.0.0.5",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"224.0.0.1",
		"0.0.0.0",
		"::1",
		"fe80::1",
		"fc00::1",
		"ff02::1",
		"::",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
	}

	for _, ipStr := range blockedIPs {
		t.Run(ipStr, func(t *testing.T) {
			var dialed atomic.Bool
			restore := tutorials.SetImageTransportHooksForTest(
				func(ctx context.Context, host string) ([]net.IPAddr, error) {
					return []net.IPAddr{{IP: net.ParseIP(ipStr)}}, nil
				},
				func(ctx context.Context, network, addr string) (net.Conn, error) {
					dialed.Store(true)
					return nil, fmt.Errorf("should never dial")
				},
				nil,
			)
			defer restore()

			_, err := tutorials.FetchImage(
				context.Background(),
				"https://raw.githubusercontent.com/sap-tutorials/repo/main/a.png",
				t.TempDir(),
				"my-slug",
			)
			require.Error(t, err)
			assert.False(t, dialed.Load(), "dialer must not be invoked for blocked IP %s", ipStr)
		})
	}
}

func TestFetchImage_RedirectsEnforceHostSchemeAndMaxHops(t *testing.T) {
	t.Run("allows redirect to allowlisted https host", func(t *testing.T) {
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host == "github.com" {
				http.Redirect(w, r, "https://raw.githubusercontent.com/sap-tutorials/repo/main/ok.png", http.StatusFound)
				return
			}
			_, _ = w.Write(testPNG)
		}))

		img, err := tutorials.FetchImage(context.Background(), "https://github.com/sap-tutorials/repo/raw/main/ok.png", t.TempDir(), "my-slug")
		require.NoError(t, err)
		assert.Equal(t, "image/png", img.MIMEType)
	})

	t.Run("blocks redirect to non-allowlisted host", func(t *testing.T) {
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://attacker.example.com/pwn.png", http.StatusFound)
		}))

		_, err := tutorials.FetchImage(context.Background(), "https://github.com/sap-tutorials/repo/raw/main/ok.png", t.TempDir(), "my-slug")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "redirect blocked")
	})

	t.Run("blocks redirect downgrade to http", func(t *testing.T) {
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://raw.githubusercontent.com/sap-tutorials/repo/main/ok.png", http.StatusFound)
		}))

		_, err := tutorials.FetchImage(context.Background(), "https://github.com/sap-tutorials/repo/raw/main/ok.png", t.TempDir(), "my-slug")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "redirect blocked")
	})

	t.Run("blocks more than 5 redirects", func(t *testing.T) {
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://raw.githubusercontent.com/next", http.StatusFound)
		}))

		_, err := tutorials.FetchImage(context.Background(), "https://github.com/start", t.TempDir(), "my-slug")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stopped after 5 redirects")
	})
}

func TestFetchImage_ExtensionDerivedFromMagicBytesAndRejectsHTMLSVG(t *testing.T) {
	t.Run("derives .png/.jpg/.gif/.webp from magic bytes ignoring URL extension", func(t *testing.T) {
		cases := []struct {
			path     string
			body     []byte
			wantMIME string
			wantExt  string
		}{
			{"/payload.bat", testPNG, "image/png", ".png"},
			{"/payload.html", testJPEG, "image/jpeg", ".jpg"},
			{"/noext", testGIF, "image/gif", ".gif"},
			{"/payload.svg", testWebP, "image/webp", ".webp"},
		}
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html") // untrusted header ignored
			for _, tc := range cases {
				if r.URL.Path == tc.path {
					_, _ = w.Write(tc.body)
					return
				}
			}
			http.NotFound(w, r)
		}))

		for _, tc := range cases {
			cacheDir := t.TempDir()
			img, err := tutorials.FetchImage(context.Background(), "https://raw.githubusercontent.com"+tc.path, cacheDir, "my-slug")
			require.NoError(t, err)
			assert.Equal(t, tc.wantMIME, img.MIMEType)

			files, err := os.ReadDir(filepath.Join(cacheDir, "tutorials", "images", "my-slug"))
			require.NoError(t, err)
			require.Len(t, files, 1)
			assert.Equal(t, tc.wantExt, filepath.Ext(files[0].Name()))
		}
	})

	t.Run("rejects HTML, SVG, and plain text even when Content-Type claims image/png", func(t *testing.T) {
		badPayloads := [][]byte{
			[]byte("<!DOCTYPE html><html><script>alert(1)</script></html>"),
			[]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`),
			[]byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`),
			[]byte("plain text secret response"),
		}
		for i, payload := range badPayloads {
			withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(payload)
			}))

			cacheDir := t.TempDir()
			_, err := tutorials.FetchImage(
				context.Background(),
				fmt.Sprintf("https://raw.githubusercontent.com/bad-%d.png", i),
				cacheDir,
				"my-slug",
			)
			require.Error(t, err)
			_, statErr := os.Stat(filepath.Join(cacheDir, "tutorials", "images", "my-slug"))
			assert.True(t, os.IsNotExist(statErr), "rejected payload must not be cached")
		}
	})
}

func TestFetchStepImages_Mixed(t *testing.T) {
	withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing.png" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNG)
	}))

	refs := []tutorials.ImageRef{
		{Alt: "missing", URL: "https://raw.githubusercontent.com/missing.png"},
		{Alt: "img1", URL: "https://raw.githubusercontent.com/a.png"},
		{Alt: "img2", URL: "https://raw.githubusercontent.com/b.png"},
	}
	cacheDir := t.TempDir()
	images := tutorials.FetchStepImages(context.Background(), refs, cacheDir, "my-slug")
	require.Len(t, images, 2)
	assert.Equal(t, "img1", images[0].Alt)
	assert.NotEmpty(t, images[0].Data)
}

func TestFetchStepImages_EnforcesMaxCountAggregateBytesAndCancellation(t *testing.T) {
	t.Run("caps step images at MaxStepImages (10)", func(t *testing.T) {
		var requests atomic.Int32
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			_, _ = w.Write(testPNG)
		}))

		var refs []tutorials.ImageRef
		for i := 0; i < 16; i++ {
			refs = append(refs, tutorials.ImageRef{
				Alt: fmt.Sprintf("img-%d", i),
				URL: fmt.Sprintf("https://raw.githubusercontent.com/img-%d.png", i),
			})
		}

		got := tutorials.FetchStepImages(context.Background(), refs, t.TempDir(), "my-slug")
		assert.Len(t, got, tutorials.MaxStepImages)
		assert.Equal(t, int32(tutorials.MaxStepImages), requests.Load())
	})

	t.Run("caps aggregate step bytes at MaxStepImageBytes (20 MiB)", func(t *testing.T) {
		// Each payload is ~8 MiB valid PNG header + padding -> 2 succeed (16 MiB), 3rd exceeds 20 MiB budget.
		eightMiBPNG := append(append([]byte(nil), testPNG...), bytes.Repeat([]byte{0x00}, (8<<20)-len(testPNG))...)
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(eightMiBPNG)
		}))

		refs := []tutorials.ImageRef{
			{Alt: "1", URL: "https://raw.githubusercontent.com/big1.png"},
			{Alt: "2", URL: "https://raw.githubusercontent.com/big2.png"},
			{Alt: "3", URL: "https://raw.githubusercontent.com/big3.png"},
		}
		got := tutorials.FetchStepImages(context.Background(), refs, t.TempDir(), "my-slug")
		assert.Len(t, got, 2)
	})

	t.Run("honors caller context cancellation immediately", func(t *testing.T) {
		var requests atomic.Int32
		withMockOfficialTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			time.Sleep(5 * time.Second)
			_, _ = w.Write(testPNG)
		}))

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		refs := []tutorials.ImageRef{
			{Alt: "1", URL: "https://raw.githubusercontent.com/slow.png"},
		}
		got := tutorials.FetchStepImages(ctx, refs, t.TempDir(), "my-slug")
		assert.Empty(t, got)
		assert.Equal(t, int32(0), requests.Load())
	})
}
