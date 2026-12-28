package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServer_RequireTokenConstantTimeAndHostValidation(t *testing.T) {
	srv, err := NewServer(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.listener.Close()

	port := srv.Port()
	validHosts := []string{
		fmt.Sprintf("127.0.0.1:%d", port),
		fmt.Sprintf("localhost:%d", port),
	}

	for _, host := range validHosts {
		req := httptest.NewRequest(http.MethodGet, "/api/state?token="+srv.Token, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for valid host %s and token, got %d", host, rec.Code)
		}
	}

	// Wrong token -> 401
	for _, badTok := range []string{"", "wrong", srv.Token + "x"} {
		req := httptest.NewRequest(http.MethodGet, "/api/state?token="+badTok, nil)
		req.Host = validHosts[0]
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for token %q, got %d", badTok, rec.Code)
		}
	}

	// DNS-rebinding / invalid Host headers -> 403 even with valid token
	for _, badHost := range []string{
		fmt.Sprintf("evil.attacker.com:%d", port),
		"127.0.0.1",
		"localhost",
		fmt.Sprintf("127.0.0.1:%d", port+1),
		"evil.com",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/state?token="+srv.Token, nil)
		req.Host = badHost
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for Host %q, got %d", badHost, rec.Code)
		}
	}

	// Empty server token must fail closed even when query token is empty
	srv.Token = ""
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Host = validHosts[0]
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when server token is empty, got %d", rec.Code)
	}
}
