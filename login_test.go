package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func fakeServer(t *testing.T, polls *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	send := func(w http.ResponseWriter, status int, data any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(data)
	}
	mux.HandleFunc("POST /login.json", func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]any{"url": "https://example.test/login?code=BCDF-GHJK", "code": "BCDF-GHJK", "device": "device-secret", "expires_in": 600})
	})
	mux.HandleFunc("POST /login/token.json", func(w http.ResponseWriter, r *http.Request) {
		*polls++
		switch {
		case r.FormValue("device") != "device-secret":
			send(w, 410, map[string]string{"error": "This login has expired."})
		case *polls < 3:
			send(w, 202, map[string]string{"status": "pending"})
		default:
			send(w, 200, map[string]string{"token": "gabe_test", "owner": "alex"})
		}
	})
	ended := false
	mux.HandleFunc("POST /logout.json", func(w http.ResponseWriter, r *http.Request) {
		ended = r.Header.Get("Authorization") == "Bearer gabe_test"
		send(w, 200, map[string]string{"status": "logged out"})
	})
	mux.HandleFunc("GET /whoami.json", func(w http.ResponseWriter, r *http.Request) {
		if ended || r.Header.Get("Authorization") != "Bearer gabe_test" {
			send(w, 401, map[string]string{"error": "Not logged in. Run gabe login."})
			return
		}
		send(w, 200, map[string]string{"owner": "alex"})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestLogin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	t.Setenv("GABE_TOKEN", "")
	pollEvery = time.Millisecond
	var opened string
	openBrowser = func(link string) { opened = link }

	polls := 0
	t.Setenv("GABE_URL", fakeServer(t, &polls).URL)

	var out bytes.Buffer
	if err := login(newClient(), true, nil, &out); err != nil {
		t.Fatal(err)
	}
	if opened != "https://example.test/login?code=BCDF-GHJK" || polls != 3 {
		t.Errorf("opened %q after %d polls", opened, polls)
	}
	for _, want := range []string{opened, "BCDF-GHJK", "Logged in as alex."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	path, _ := tokenPath()
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 || savedToken() != "gabe_test" {
		t.Errorf("token file: %v, saved %q", err, savedToken())
	}

	out.Reset()
	opened = ""
	if err := login(newClient(), true, nil, &out); err != nil || opened != "" || out.String() != "Already logged in as alex.\n" {
		t.Errorf("a second login: %v, opened %q, said %q", err, opened, out.String())
	}

	out.Reset()
	if err := logout(newClient(), &out); err != nil || savedToken() != "" || out.String() != "Logged out.\n" {
		t.Errorf("logout: %v, token %q, said %q", err, savedToken(), out.String())
	}
	saveToken("gabe_test")
	if owner := newClient().owner(); owner != "" {
		t.Errorf("the server still honors the token for %q after logout", owner)
	}
	os.Remove(path)
	out.Reset()
	if err := logout(newClient(), &out); err != nil || out.String() != "Not logged in.\n" {
		t.Errorf("a second logout: %v, said %q", err, out.String())
	}

	polls, opened = 0, ""
	for run := 1; run <= 3; run++ {
		out.Reset()
		err := login(newClient(), false, nil, &out)
		if err != nil || opened != "" || polls != run-1 || !strings.Contains(out.String(), "BCDF-GHJK") || !strings.HasSuffix(out.String(), "run gabe login again.\n") {
			t.Errorf("unwatched login %d: %v after %d polls, opened %q, said %q", run, err, polls, opened, out.String())
		}
		if _, err := os.Stat(pendingPath()); err != nil {
			t.Errorf("the waiting login was not kept: %v", err)
		}
	}
	out.Reset()
	if err := login(newClient(), false, nil, &out); err != nil || out.String() != "Logged in as alex.\n" || savedToken() != "gabe_test" {
		t.Errorf("finishing an unwatched login: %v, said %q", err, out.String())
	}
	if _, err := os.Stat(pendingPath()); err == nil {
		t.Error("the finished login was left waiting")
	}

	os.Remove(path)
	pollEvery = time.Hour
	out.Reset()
	if err := login(newClient(), true, strings.NewReader("x\n Q \n"), &out); err != nil || !strings.HasSuffix(out.String(), "Stopped. Nothing was logged in.\n") || savedToken() != "" {
		t.Errorf("quitting a login: %v, said %q", err, out.String())
	}
	if _, err := os.Stat(pendingPath()); err == nil {
		t.Error("a login that was quit was left waiting")
	}
	login(newClient(), false, nil, &out)
	logout(newClient(), &out)
	if _, err := os.Stat(pendingPath()); err == nil {
		t.Error("logout should clear a waiting login")
	}
}
