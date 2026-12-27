package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

//go:embed frontend
var frontendFS embed.FS

type Server struct {
	Token            string
	ConfigDir        string
	CacheDir         string
	hideFunc         func()
	configWindowFunc func()
	listener         net.Listener
	mux              *http.ServeMux

	mu          sync.Mutex
	syncRunning bool
	syncLog     string
}

func NewServer(configDir, cacheDir string) (*Server, error) {
	token, err := generateToken()
	if err != nil {
		return nil, err
	}

	s := &Server{
		Token:     token,
		ConfigDir: configDir,
		CacheDir:  cacheDir,
		mux:       http.NewServeMux(),
	}

	frontendContent, _ := fs.Sub(frontendFS, "frontend")
	s.mux.Handle("/", http.FileServer(http.FS(frontendContent)))
	s.mux.HandleFunc("/api/state", s.requireToken(s.handleState))
	s.mux.HandleFunc("/api/sync", s.requireToken(s.handleSync))
	s.mux.HandleFunc("/api/sync-log", s.requireToken(s.handleSyncLog))
	s.mux.HandleFunc("/api/inject", s.requireToken(s.handleInject))
	s.mux.HandleFunc("/api/hide", s.requireToken(s.handleHide))
	s.mux.HandleFunc("/api/config", s.requireToken(s.handleConfig))
	s.mux.HandleFunc("/api/cities", s.requireToken(s.handleCities))
	s.mux.HandleFunc("/api/languages", s.requireToken(s.handleLanguages))
	s.mux.HandleFunc("/api/detect-location", s.requireToken(s.handleDetectLocation))
	s.mux.HandleFunc("/api/service-status", s.requireToken(s.handleServiceStatus))
	s.mux.HandleFunc("/api/service-install", s.requireToken(s.handleServiceInstall))
	s.mux.HandleFunc("/api/service-uninstall", s.requireToken(s.handleServiceUninstall))
	s.mux.HandleFunc("/api/autostart-install", s.requireToken(s.handleAutostartInstall))
	s.mux.HandleFunc("/api/autostart-uninstall", s.requireToken(s.handleAutostartUninstall))
	s.mux.HandleFunc("/api/open-config", s.requireToken(s.handleOpenConfig))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s.listener = listener
	return s, nil
}

func (s *Server) Port() int {
	if s.listener == nil {
		return 0
	}
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *Server) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.Port())
}

func (s *Server) PanelURL() string {
	return fmt.Sprintf("%s/?token=%s", s.URL(), s.Token)
}

func (s *Server) ConfigURL() string {
	return fmt.Sprintf("%s/config.html?token=%s", s.URL(), s.Token)
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.validHost(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) Start() error {
	return http.Serve(s.listener, s.Handler())
}

func (s *Server) validHost(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
	port := s.Port()
	if port > 0 {
		return hostHeader == fmt.Sprintf("127.0.0.1:%d", port) ||
			strings.EqualFold(hostHeader, fmt.Sprintf("localhost:%d", port))
	}
	h, p, err := net.SplitHostPort(hostHeader)
	if err != nil || p == "" {
		return false
	}
	return h == "127.0.0.1" || strings.EqualFold(h, "localhost")
}

func (s *Server) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.validHost(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		token := r.URL.Query().Get("token")
		if token == "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				token = strings.TrimPrefix(auth, "Bearer ")
			}
		}
		if s.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.Token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	state := ReadState(s.ConfigDir, s.CacheDir)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(state)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if s.syncRunning {
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "already_running"})
		return
	}
	s.syncRunning = true
	s.syncLog = ""
	s.mu.Unlock()

	go func() {
		lw := &lockedWriter{srv: s}
		cmd := exec.Command(sapDevsBinary(), "sync", "--force")
		cmd.Stdout = lw
		cmd.Stderr = lw
		err := cmd.Run()

		s.mu.Lock()
		if err != nil {
			s.syncLog += "\nError: " + err.Error() + "\n"
		}
		s.syncRunning = false
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "started"})
}

func (s *Server) handleSyncLog(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	log := s.syncLog
	running := s.syncRunning
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"running": running,
		"log":     log,
	})
}

func (s *Server) handleInject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	go func() {
		cmd := exec.Command(sapDevsBinary(), "inject", "--no-sync")
		cmd.Stdout = nil
		cmd.Stderr = nil
		_ = cmd.Run()
	}()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "started"})
}

func (s *Server) handleHide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.hideFunc != nil {
		s.hideFunc()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleOpenConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.configWindowFunc != nil {
		s.configWindowFunc()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func sapDevsBinary() string {
	name := "sap-devs"
	if runtime.GOOS == "windows" {
		name = "sap-devs.exe"
	}
	self, selfErr := os.Executable()
	if selfErr == nil {
		sibling := filepath.Join(filepath.Dir(self), name)
		if !isSameExecutable(self, sibling) {
			if _, err := os.Stat(sibling); err == nil {
				return sibling
			}
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		if selfErr != nil || !isSameExecutable(self, path) {
			return path
		}
	}
	return name
}

func isSameExecutable(selfPath, candidatePath string) bool {
	if selfPath == "" || candidatePath == "" {
		return false
	}
	if filepath.Clean(selfPath) == filepath.Clean(candidatePath) {
		return true
	}
	selfInfo, err1 := os.Stat(selfPath)
	candInfo, err2 := os.Stat(candidatePath)
	if err1 == nil && err2 == nil {
		return os.SameFile(selfInfo, candInfo)
	}
	return false
}

func generateToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type lockedWriter struct {
	srv *Server
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.srv.mu.Lock()
	w.srv.syncLog += string(p)
	w.srv.mu.Unlock()
	return len(p), nil
}
