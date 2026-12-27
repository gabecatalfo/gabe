package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A registry that keeps one package in memory.
func fakeRegistry(t *testing.T) *httptest.Server {
	var manifest map[string]any
	var listed []fileInfo
	stored := map[string][]byte{}
	label := ""
	mux := http.NewServeMux()
	var server *httptest.Server
	mux.HandleFunc("POST /publish.json", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gabe_alex" {
			http.Error(w, `{"error":"Not logged in. Run gabe login."}`, http.StatusUnauthorized)
			return
		}
		var asked struct {
			Manifest map[string]any
			Files    []fileInfo
			Check    bool
		}
		json.NewDecoder(r.Body).Decode(&asked)
		if asked.Check {
			asked.Manifest["version"] = 5
			json.NewEncoder(w).Encode(map[string]any{"check": true, "manifest": asked.Manifest})
			return
		}
		manifest, listed = asked.Manifest, asked.Files
		links := []map[string]any{}
		for _, f := range listed {
			links = append(links, map[string]any{"name": f.Name, "url": server.URL + "/files/" + f.Name,
				"headers": map[string]string{"x-test-header": f.Name}})
		}
		json.NewEncoder(w).Encode(map[string]any{"upload": "u1", "files": links})
	})
	mux.HandleFunc("PUT /files/{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-test-header") != r.PathValue("name") {
			http.Error(w, "the upload came without the headers the registry asked for", http.StatusForbidden)
			return
		}
		stored[r.PathValue("name")], _ = io.ReadAll(r.Body)
	})
	mux.HandleFunc("POST /publish/u1.json", func(w http.ResponseWriter, r *http.Request) {
		manifest["version"] = 4
		json.NewEncoder(w).Encode(map[string]any{"manifest": manifest})
	})
	mux.HandleFunc("GET /alex/{ref}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"manifest": manifest, "files": listed, "latest": 9, "outdated": label})
	})
	mux.HandleFunc("POST /alex/{part}/outdated.json", func(w http.ResponseWriter, r *http.Request) {
		label = r.FormValue("note")
		json.NewEncoder(w).Encode(map[string]string{"outdated": label})
	})
	mux.HandleFunc("GET /alex/{ref}/{file}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("file") == "manifest.json" {
			json.NewEncoder(w).Encode(manifest)
			return
		}
		http.Redirect(w, r, "/files/"+r.PathValue("file"), http.StatusFound)
	})
	mux.HandleFunc("GET /files/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Write(stored[r.PathValue("name")])
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestPublishAndAdd(t *testing.T) {
	t.Setenv("GABE_URL", fakeRegistry(t).URL)
	t.Setenv("GABE_TOKEN", "gabe_alex")
	start, _ := os.Getwd()
	os.Chdir(t.TempDir())
	t.Cleanup(func() { os.Chdir(start) })

	write := func(path, content string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	write("mount/manifest.json", `{"name": "alex/motor-mount", "version": 3, "parent": "alex/motor-mount@2"}`)
	if err := publish(newClient(), []string{"mount"}, false, &out); err == nil {
		t.Error("a folder with no source file should fail")
	}
	write("mount/part.step", "ISO-10303-21;")
	write("mount/source.py", "print('mount')")
	if err := publish(newClient(), []string{"mount"}, false, &out); err != nil || !strings.HasPrefix(out.String(), "Published alex/motor-mount@4\n") {
		t.Fatalf("publish: %q, %v", out.String(), err)
	}

	out.Reset()
	if err := add(newClient(), []string{"alex/motor-mount"}, &out); err != nil || out.String() != "Added alex/motor-mount@4 to parts/alex/motor-mount\n" {
		t.Fatalf("add: %q, %v", out.String(), err)
	}
	for name, want := range map[string]string{"part.step": "ISO-10303-21;", "source.py": "print('mount')"} {
		if got, _ := os.ReadFile(filepath.Join("parts/alex/motor-mount", name)); string(got) != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	pulledManifest, _ := os.ReadFile("parts/alex/motor-mount/manifest.json")
	if strings.Contains(string(pulledManifest), "parent") || !strings.Contains(string(pulledManifest), `"version":4`) {
		t.Errorf("the version and parent are the server's to set: %s", pulledManifest)
	}
	log, _ := readPulled(".")
	if hash, _ := folderHash("parts/alex/motor-mount"); log.Parts["alex/motor-mount"] != (pulledPart{4, hash}) {
		t.Errorf("gabe.json: %+v", log)
	}
	if err := add(newClient(), []string{"alex/motor-mount"}, &out); err != nil {
		t.Errorf("adding an untouched part again: %v", err)
	}

	say := func(run func() error) string {
		t.Helper()
		out.Reset()
		if err := run(); err != nil {
			return "error: " + err.Error()
		}
		return out.String()
	}
	if got := say(func() error { return list(newClient(), false, &out) }); got != "alex/motor-mount@4  newer: @9\n" {
		t.Errorf("list: %q", got)
	}
	if got := say(func() error {
		return outdated(newClient(), []string{"alex/motor-mount", "Use", "alex/mount-v2."}, false, &out)
	}); got != "alex/motor-mount is now labeled outdated.\n" {
		t.Errorf("outdated: %q", got)
	}
	if got := say(func() error { return outdated(newClient(), []string{"alex/motor-mount"}, false, &out) }); !strings.HasPrefix(got, "error: say why") {
		t.Errorf("outdated with no note: %q", got)
	}
	os.MkdirAll("parts/unlisted", 0o755)
	if from, _ := pulledFrom("parts/unlisted"); from != "" {
		t.Errorf("a folder that was never added came from %q", from)
	}
	if got := say(func() error { return publish(newClient(), []string{"mount"}, true, &out) }); got != "Ready to publish as alex/motor-mount@5. Nothing was uploaded.\n" {
		t.Errorf("publish --check: %q", got)
	}

	write("parts/alex/motor-mount/source.py", "print('edited')")
	if got := say(func() error { return list(newClient(), false, &out) }); got != "alex/motor-mount@4  newer: @9, edited, outdated: Use alex/mount-v2.\n" {
		t.Errorf("list after an edit: %q", got)
	}
	if got := say(func() error { return remove([]string{"alex/motor-mount"}, false, &out) }); !strings.Contains(got, "--force") {
		t.Errorf("removing an edited part: %q", got)
	}
	if got := say(func() error { return remove([]string{"alex/motor-mount"}, true, &out) }); got != "Removed alex/motor-mount\n" {
		t.Errorf("remove --force: %q", got)
	}
	if _, err := os.Stat("parts/alex"); err == nil {
		t.Error("the removed part's folder is still there")
	}
	if got := say(func() error { return list(newClient(), false, &out) }); !strings.HasPrefix(got, "No packages have been added here") {
		t.Errorf("list when empty: %q", got)
	}
	if got := say(func() error { return remove([]string{"alex/motor-mount"}, false, &out) }); !strings.Contains(got, "was not added here") {
		t.Errorf("removing twice: %q", got)
	}
	os.MkdirAll("My Bracket 2", 0o755)
	os.Chdir("My Bracket 2")
	if got := say(func() error { return initManifest(newClient(), &out) }); !strings.HasPrefix(got, "Wrote manifest.json for your-name/my-bracket-2.") {
		t.Errorf("init: %q", got)
	}
	if got := say(func() error { return initManifest(newClient(), &out) }); !strings.Contains(got, "already exists") {
		t.Errorf("init twice: %q", got)
	}
	os.Chdir("..")
	if err := add(newClient(), []string{"alex/motor-mount"}, &out); err != nil {
		t.Fatal(err)
	}
	write("parts/alex/motor-mount/source.py", "print('edited')")

	if err := add(newClient(), []string{"alex/motor-mount"}, &out); err == nil {
		t.Error("add should not overwrite an edited part")
	}
	write("parts/alex/motor-mount/manifest.json", `{"name": "sam/motor-mount"}`)
	if name, version := pulledFrom("parts/alex/motor-mount"); name != "alex/motor-mount" || version != 4 {
		t.Errorf("pulledFrom: %s %d", name, version)
	}

	write("gabe.json", `{"folder": "vendor/cad", "parts": {}}`)
	if err := add(newClient(), []string{"alex/motor-mount"}, &out); err != nil {
		t.Fatalf("add into a custom folder: %v", err)
	}
	if name, version := pulledFrom("vendor/cad/alex/motor-mount"); name != "alex/motor-mount" || version != 4 {
		t.Errorf("pulledFrom in a custom folder: %s %d", name, version)
	}
	write("gabe.json", `{"folder": "../outside"}`)
	if err := add(newClient(), []string{"alex/motor-mount"}, &out); err == nil {
		t.Error("a folder outside the project should be refused")
	}

	t.Setenv("GABE_TOKEN", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := publish(newClient(), []string{"mount"}, false, &out); err == nil {
		t.Error("publish should need a login")
	}
}
