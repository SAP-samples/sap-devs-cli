package tutorials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// MaxImageBytes caps a single tutorial image response at 10 MiB.
	MaxImageBytes = 10 << 20
	// MaxStepImages caps the number of inline images fetched for a single tutorial step.
	MaxStepImages = 10
	// MaxStepImageBytes caps aggregate raw image bytes fetched for a single tutorial step at 20 MiB.
	MaxStepImageBytes = 20 << 20
	// StepImagesTimeout bounds total wall-clock time spent fetching all images for a step.
	StepImagesTimeout = 20 * time.Second

	maxImageRedirects  = 5
	singleImageTimeout = 15 * time.Second
)

var (
	validSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,127}$`)
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

	allowedImageHosts = map[string]bool{
		"raw.githubusercontent.com":         true,
		"github.com":                        true,
		"user-images.githubusercontent.com": true,
		"developers.sap.com":                true,
	}

	allowedImageExts = []string{".png", ".jpg", ".gif", ".webp"}
)

// ValidateSlug checks that slug conforms to strict lowercase alphanumeric-hyphen syntax
// and contains no path traversal or separator characters.
func ValidateSlug(slug string) error {
	if !validSlugRE.MatchString(slug) {
		return fmt.Errorf("invalid tutorial slug %q", slug)
	}
	return nil
}

// ValidateImageURL enforces https:// scheme, absence of userinfo, standard HTTPS port,
// and an allowlist of official tutorial image hosts.
func ValidateImageURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid image URL: %w", err)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("image URL must use https:// (got %q)", u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("image URL must not contain user credentials")
	}
	if u.Opaque != "" || u.Host == "" {
		return nil, fmt.Errorf("image URL missing host")
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("image URL port %q is not allowed", port)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !allowedImageHosts[host] {
		return nil, fmt.Errorf("image host %q is not in the official tutorial host allowlist", host)
	}
	return u, nil
}

// IsBlockedIP reports whether ip is loopback, private (RFC1918 / RFC4193), link-local,
// multicast, unspecified, CGNAT, or otherwise non-global-unicast.
func IsBlockedIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok || !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		!addr.IsGlobalUnicast() ||
		cgnatPrefix.Contains(addr) {
		return true
	}
	return false
}

type ipLookupFunc func(ctx context.Context, host string) ([]net.IPAddr, error)
type dialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

func newSafeImageHTTPClient(lookup ipLookupFunc, rawDial dialContextFunc, tlsCfg *tls.Config) *http.Client {
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	if rawDial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second}
		rawDial = d.DialContext
	}

	transport := &http.Transport{
		TLSClientConfig: tlsCfg,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid dial address %q: %w", addr, err)
			}
			host = strings.TrimSuffix(host, ".")
			if parsedIP := net.ParseIP(host); parsedIP != nil {
				if IsBlockedIP(parsedIP) {
					return nil, fmt.Errorf("blocked IP address %s", parsedIP)
				}
				return rawDial(ctx, network, net.JoinHostPort(parsedIP.String(), port))
			}

			ips, err := lookup(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %s", host)
			}
			for _, ipAddr := range ips {
				if IsBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("blocked IP address %s for host %s", ipAddr.IP, host)
				}
			}

			var lastErr error
			for _, ipAddr := range ips {
				conn, dialErr := rawDial(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
	}

	return &http.Client{
		Timeout:   singleImageTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxImageRedirects {
				return fmt.Errorf("stopped after %d redirects", maxImageRedirects)
			}
			if _, err := ValidateImageURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			return nil
		},
	}
}

var (
	imageClientMu   sync.RWMutex
	imageHTTPClient = newSafeImageHTTPClient(nil, nil, nil)
)

// SetImageTransportHooksForTest overrides DNS lookup, dialer, and TLS config on the
// tutorial image HTTP client while keeping all URL, redirect, IP, and MIME checks active.
// Returns a cleanup function restoring the default hardened client.
func SetImageTransportHooksForTest(
	lookup func(ctx context.Context, host string) ([]net.IPAddr, error),
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
	tlsCfg *tls.Config,
) func() {
	imageClientMu.Lock()
	prev := imageHTTPClient
	imageHTTPClient = newSafeImageHTTPClient(lookup, dial, tlsCfg)
	imageClientMu.Unlock()
	return func() {
		imageClientMu.Lock()
		imageHTTPClient = prev
		imageClientMu.Unlock()
	}
}

func currentImageHTTPClient() *http.Client {
	imageClientMu.RLock()
	defer imageClientMu.RUnlock()
	return imageHTTPClient
}

// ImageRef represents a parsed image reference from tutorial markdown.
type ImageRef struct {
	Alt          string `json:"alt"`
	OriginalPath string `json:"original_path"`
	URL          string `json:"url"`
}

// ExtractImageRefs finds all markdown image references and resolves relative
// paths to full GitHub raw URLs. Absolute URLs and path traversals are left as-is.
func ExtractImageRefs(content, repo, branch, slug string) []ImageRef {
	matches := imageRE.FindAllStringSubmatch(content, -1)
	refs := make([]ImageRef, 0, len(matches))
	for _, m := range matches {
		alt, path := m[1], m[2]
		ref := ImageRef{Alt: alt, OriginalPath: path}
		ref.URL = resolveImagePath(path, repo, branch, slug)
		refs = append(refs, ref)
	}
	return refs
}

// FetchedImage holds base64-encoded image data ready for MCP ImageContent.
type FetchedImage struct {
	Alt      string `json:"alt"`
	URL      string `json:"url"`
	Data     string `json:"data"`
	MIMEType string `json:"mime_type"`
}

// FetchImage downloads an image from rawURL using ctx, validates slug, cache containment,
// host/IP safety, and magic-byte image type, caches it locally, and returns base64 data.
func FetchImage(ctx context.Context, rawURL, cacheDir, slug string) (*FetchedImage, error) {
	img, _, err := fetchImageWithLimit(ctx, rawURL, cacheDir, slug, MaxImageBytes)
	return img, err
}

func fetchImageWithLimit(ctx context.Context, rawURL, cacheDir, slug string, byteLimit int64) (*FetchedImage, int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if byteLimit <= 0 {
		return nil, 0, fmt.Errorf("image byte budget exhausted")
	}
	if byteLimit > MaxImageBytes {
		byteLimit = MaxImageBytes
	}

	if err := ValidateSlug(slug); err != nil {
		return nil, 0, err
	}
	if _, err := ValidateImageURL(rawURL); err != nil {
		return nil, 0, err
	}

	baseDir, dir, err := resolveContainedCacheDir(cacheDir, slug)
	if err != nil {
		return nil, 0, err
	}

	h := sha256.Sum256([]byte(rawURL))
	cacheKey := hex.EncodeToString(h[:16])

	// Check local cache across allowed extensions (extension is derived from sniffed MIME).
	for _, ext := range allowedImageExts {
		candidate, pathErr := resolveContainedCacheFile(baseDir, dir, cacheKey+ext)
		if pathErr != nil {
			continue
		}
		info, statErr := os.Lstat(candidate)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.Size() > byteLimit {
			return nil, 0, fmt.Errorf("cached image %s exceeds byte budget (%d > %d)", rawURL, info.Size(), byteLimit)
		}
		data, readErr := os.ReadFile(candidate)
		if readErr != nil {
			continue
		}
		if int64(len(data)) > byteLimit {
			return nil, 0, fmt.Errorf("cached image %s exceeds byte budget", rawURL)
		}
		mimeType, _, sniffErr := sniffImageMIME(data)
		if sniffErr != nil {
			continue
		}
		return &FetchedImage{
			URL:      rawURL,
			Data:     base64.StdEncoding.EncodeToString(data),
			MIMEType: mimeType,
		}, int64(len(data)), nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("create image request %s: %w", rawURL, err)
	}

	resp, err := currentImageHTTPClient().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fetch image %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("fetch image %s: HTTP %d", rawURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, byteLimit+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read image %s: %w", rawURL, err)
	}
	if int64(len(data)) > byteLimit {
		return nil, 0, fmt.Errorf("image %s exceeds size limit (%d bytes)", rawURL, byteLimit)
	}

	mimeType, ext, err := sniffImageMIME(data)
	if err != nil {
		return nil, 0, fmt.Errorf("image %s rejected: %w", rawURL, err)
	}

	if mkErr := os.MkdirAll(dir, 0755); mkErr == nil {
		if cached, pathErr := verifyRealCacheFile(baseDir, dir, cacheKey+ext); pathErr == nil {
			if lstat, lerr := os.Lstat(cached); os.IsNotExist(lerr) || (lerr == nil && lstat.Mode().IsRegular()) {
				_ = os.WriteFile(cached, data, 0644)
			}
		}
	}

	return &FetchedImage{
		URL:      rawURL,
		Data:     base64.StdEncoding.EncodeToString(data),
		MIMEType: mimeType,
	}, int64(len(data)), nil
}

// FetchStepImages fetches images for a tutorial step while enforcing caller cancellation,
// an overall 20s deadline, a maximum image count (MaxStepImages), and an aggregate byte
// budget (MaxStepImageBytes). Invalid or failing images are skipped until budget exhaustion.
func FetchStepImages(ctx context.Context, refs []ImageRef, cacheDir, slug string) []FetchedImage {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(refs) == 0 {
		return nil
	}
	if err := ValidateSlug(slug); err != nil {
		return nil
	}

	stepCtx, cancel := context.WithTimeout(ctx, StepImagesTimeout)
	defer cancel()

	var images []FetchedImage
	remainingBytes := int64(MaxStepImageBytes)
	attempts := 0

	for _, ref := range refs {
		if stepCtx.Err() != nil {
			break
		}
		if len(images) >= MaxStepImages || attempts >= MaxStepImages || remainingBytes <= 0 {
			break
		}
		if _, err := ValidateImageURL(ref.URL); err != nil {
			continue
		}
		attempts++
		img, nBytes, err := fetchImageWithLimit(stepCtx, ref.URL, cacheDir, slug, remainingBytes)
		if err != nil {
			if stepCtx.Err() != nil {
				break
			}
			continue
		}
		remainingBytes -= nBytes
		img.Alt = ref.Alt
		images = append(images, *img)
	}
	return images
}

// sniffImageMIME inspects raw image magic bytes and allows only PNG, JPEG, GIF, and WebP.
// HTML, SVG, XML, text, and unrecognized binary payloads are rejected.
func sniffImageMIME(data []byte) (mimeType string, ext string, err error) {
	if len(data) == 0 {
		return "", "", fmt.Errorf("empty response body")
	}
	detected := http.DetectContentType(data)
	switch {
	case detected == "image/png" && len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png", ".png", nil
	case detected == "image/jpeg" && len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg", ".jpg", nil
	case detected == "image/gif" && len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))):
		return "image/gif", ".gif", nil
	case detected == "image/webp" && len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp", ".webp", nil
	default:
		return "", "", fmt.Errorf("unsupported content type %q (allowed: PNG, JPEG, GIF, WebP)", detected)
	}
}

func resolveContainedCacheDir(cacheDir, slug string) (baseDir, dir string, err error) {
	if strings.TrimSpace(cacheDir) == "" {
		return "", "", fmt.Errorf("cache directory is required")
	}
	baseDir, err = filepath.Abs(filepath.Join(cacheDir, "tutorials", "images"))
	if err != nil {
		return "", "", fmt.Errorf("resolve image cache base: %w", err)
	}
	dir = filepath.Join(baseDir, slug)
	if !isStrictSubpath(baseDir, dir) {
		return "", "", fmt.Errorf("image cache path %q escapes base directory", slug)
	}
	if realBase, berr := filepath.EvalSymlinks(baseDir); berr == nil {
		if realDir, derr := filepath.EvalSymlinks(dir); derr == nil {
			if !isStrictSubpath(realBase, realDir) {
				return "", "", fmt.Errorf("image cache symlink %q escapes base directory", slug)
			}
		}
	}
	return baseDir, dir, nil
}

func resolveContainedCacheFile(baseDir, dir, filename string) (string, error) {
	if !filepath.IsLocal(filename) || strings.ContainsAny(filename, `/\`) {
		return "", fmt.Errorf("invalid cache filename %q", filename)
	}
	target := filepath.Join(dir, filename)
	if !isStrictSubpath(baseDir, target) || !isStrictSubpath(dir, target) {
		return "", fmt.Errorf("cache file %q escapes cache directory", filename)
	}
	return target, nil
}

func verifyRealCacheFile(baseDir, dir, filename string) (string, error) {
	if _, err := resolveContainedCacheFile(baseDir, dir, filename); err != nil {
		return "", err
	}
	realBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !isStrictSubpath(realBase, realDir) {
		return "", fmt.Errorf("cache directory symlink escapes image cache root")
	}
	realTarget := filepath.Join(realDir, filename)
	if !isStrictSubpath(realBase, realTarget) {
		return "", fmt.Errorf("cache file escapes image cache root")
	}
	return realTarget, nil
}

func isStrictSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return filepath.IsLocal(rel)
}
