package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A registry that keeps packages in memory and assigns versions.
func fakeRegistry(t *testing.T) *httptest.Server {
	type version struct {
		manifest project
		listed   []fileInfo
		files    map[string][]byte
	}
	versions := map[string]version{}
	latest := map[string]int{}
	flags := map[string]string{}
	var pending version
	mux := http.NewServeMux()
	var server *httptest.Server
	find := func(owner, ref string) (version, bool) {
		ref = strings.TrimSuffix(ref, ".json")
		if !strings.Contains(ref, "@") {
			ref = fmt.Sprintf("%s@%d", ref, latest[owner+"/"+ref])
		}
		found, ok := versions[owner+"/"+ref]
		return found, ok
	}
	mux.HandleFunc("POST /publish.json", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gabe_alex" {
			http.Error(w, `{"error":"Not logged in. Run gabe login."}`, http.StatusUnauthorized)
			return
		}
		var asked struct {
			Manifest json.RawMessage
			Files    []fileInfo
			Check    bool
		}
		json.NewDecoder(r.Body).Decode(&asked)
		manifest, err := parseProject(asked.Manifest)
		if err != nil || manifest.Folder != "" || manifest.Version != 0 {
			http.Error(w, `{"error":"gabe.json is not valid"}`, http.StatusBadRequest)
			return
		}
		manifest.Version = latest[manifest.Name] + 1
		if asked.Check {
			json.NewEncoder(w).Encode(map[string]any{"check": true, "manifest": manifest})
			return
		}
		pending = version{manifest, asked.Files, map[string][]byte{}}
		links := []map[string]any{}
		for _, f := range asked.Files {
			links = append(links, map[string]any{"name": f.Name, "url": server.URL + "/upload/" + f.Name,
				"headers": map[string]string{"x-test-header": f.Name}})
		}
		json.NewEncoder(w).Encode(map[string]any{"upload": "u1", "files": links})
	})
	mux.HandleFunc("PUT /upload/{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-test-header") != r.PathValue("name") {
			http.Error(w, "the upload came without the headers the registry asked for", http.StatusForbidden)
			return
		}
		pending.files[r.PathValue("name")], _ = io.ReadAll(r.Body)
	})
	mux.HandleFunc("POST /publish/u1.json", func(w http.ResponseWriter, r *http.Request) {
		versions[pending.manifest.ref()] = pending
		latest[pending.manifest.Name] = pending.manifest.Version
		json.NewEncoder(w).Encode(map[string]any{"manifest": pending.manifest})
	})
	mux.HandleFunc("GET /{owner}/{ref}", func(w http.ResponseWriter, r *http.Request) {
		found, ok := find(r.PathValue("owner"), r.PathValue("ref"))
		if !ok {
			http.Error(w, `{"error":"No package."}`, http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"manifest": found.manifest, "files": found.listed,
			"latest": latest[found.manifest.Name], "flag": flags[found.manifest.Name]})
	})
	mux.HandleFunc("POST /{owner}/{part}/flag.json", func(w http.ResponseWriter, r *http.Request) {
		flags[r.PathValue("owner")+"/"+r.PathValue("part")] = r.FormValue("note")
	})
	mux.HandleFunc("GET /{owner}/{ref}/{file}", func(w http.ResponseWriter, r *http.Request) {
		found, _ := find(r.PathValue("owner"), r.PathValue("ref"))
		w.Write(found.files[r.PathValue("file")])
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestProject(t *testing.T) {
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
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	var out bytes.Buffer
	say := func(run func() error) string {
		t.Helper()
		out.Reset()
		if err := run(); err != nil {
			return "error: " + err.Error()
		}
		return out.String()
	}
	c := newClient()

	write("tire/gabe.json", `{"name": "alex/tire", "description": "A tire.", "uses": []}`)
	if got := say(func() error { return publish(c, []string{"tire"}, false, &out) }); !strings.Contains(got, `no field "uses"`) || !strings.Contains(got, "README.md") {
		t.Errorf("an unknown field: %q", got)
	}
	write("tire/gabe.json", `{"name": "alex/tire", "description": "A tire."}`)
	if got := say(func() error { return publish(c, []string{"tire"}, false, &out) }); !strings.Contains(got, "no part.step") {
		t.Errorf("a folder with no part.step: %q", got)
	}
	write("tire/part.step", tinyStep)
	write("tire/README.md", "Presses onto alex/rim.")
	write("tire/source.py", "print('tire')")
	if got := say(func() error { return publish(c, []string{"tire"}, true, &out) }); got != "Ready to publish as alex/tire@1. Nothing was uploaded.\n" {
		t.Errorf("publish --check: %q", got)
	}
	if got := say(func() error { return publish(c, []string{"tire"}, false, &out) }); !strings.HasPrefix(got, "Published alex/tire@1\n") {
		t.Fatalf("publish: %q", got)
	}
	if got := read("tire/gabe.json"); !strings.Contains(got, `"version": 1`) {
		t.Errorf("publishing should record the version: %s", got)
	}
	write("rim/gabe.json", `{"name": "alex/rim", "description": "A rim."}`)
	write("rim/part.step", tinyStep)
	if got := say(func() error { return publish(c, []string{"rim"}, false, &out) }); !strings.HasPrefix(got, "Published alex/rim@1\n") {
		t.Fatalf("a package with a part.step and nothing else: %q", got)
	}

	write("wheel/gabe.json", `{"name": "alex/wheel", "description": "A wheel."}`)
	os.Chdir("wheel")
	if got := say(func() error { return add(c, []string{"alex/tire"}, false, &out) }); got != "Added alex/tire@1 to parts/alex/tire\n" {
		t.Fatalf("add: %q", got)
	}
	say(func() error { return add(c, []string{"alex/rim@1"}, false, &out) })
	if got := read("parts/alex/tire/README.md") + read("parts/alex/tire/source.py"); got != "Presses onto alex/rim.print('tire')" {
		t.Errorf("an added package should come whole: %q", got)
	}
	want := `{
  "name": "alex/wheel",
  "description": "A wheel.",
  "parts": [
    { "part": "alex/tire@1" },
    { "part": "alex/rim@1" }
  ]
}
`
	if got := read("gabe.json"); got != want {
		t.Errorf("gabe.json after two adds:\n%s", got)
	}
	if got := say(func() error { return list(c, false, &out) }); got != "alex/tire@1\nalex/rim@1\n" {
		t.Errorf("list: %q", got)
	}
	if got := say(func() error { return publish(c, nil, false, &out) }); !strings.HasPrefix(got, "Built part.step from 2 placements of 2 packages\nPublished alex/wheel@1\n") {
		t.Fatalf("publishing an assembly should build it first: %q", got)
	}
	os.Chdir("..")

	write("car/gabe.json", `{"name": "alex/car", "description": "A car.", "parts": [
		{"part": "alex/wheel@1", "at": [110, 80, 42]},
		{"part": "alex/wheel@1", "at": [110, -80, 42], "rotate": [0, 0, 180]}]}`)
	os.Chdir("car")
	if got := say(func() error { return build(".", &out) }); !strings.Contains(got, "is not on disk. Run gabe pull") {
		t.Errorf("building before pulling: %q", got)
	}
	if got := say(func() error { return pull(c, nil, false, &out) }); got != "Pulled 1 packages into parts\n" {
		t.Fatalf("pull: %q", got)
	}
	if _, err := os.Stat("parts/alex/wheel/parts"); err == nil {
		t.Error("pull should stop one level down: the wheel's own parts are not fetched")
	}
	if got := say(func() error { return pull(c, []string{"parts/alex/wheel"}, false, &out) }); got != "Pulled 2 packages into parts/alex/wheel/parts\n" {
		t.Errorf("pulling one level further: %q", got)
	}
	if got := say(func() error { return pull(c, nil, false, &out) }); got != "All 1 packages are already in parts\n" {
		t.Errorf("pulling twice: %q", got)
	}
	if got := say(func() error { return build(".", &out) }); got != "Built part.step from 2 placements of 1 packages\n" {
		t.Errorf("build: %q", got)
	}
	if got := say(func() error { return list(c, false, &out) }); got != "alex/wheel@1  placed 2 times\n" {
		t.Errorf("list: %q", got)
	}

	write("../tire/gabe.json", `{"name": "alex/tire", "description": "A tire.", "version": 1, "changed": "Wider tread."}`)
	if got := say(func() error { return publish(c, []string{"../tire"}, false, &out) }); !strings.Contains(got, "Published alex/tire@2") || !strings.Contains(got, "Cleared changed") {
		t.Fatalf("a second version: %q", got)
	}
	if got := read("../tire/gabe.json"); strings.Contains(got, "changed") || !strings.Contains(got, `"version": 2`) {
		t.Errorf("after publishing, changed is cleared and the version recorded: %s", got)
	}
	os.Chdir("parts/alex/wheel")
	if got := say(func() error { return list(c, false, &out) }); got != "alex/tire@1  newer: @2\nalex/rim@1\n" {
		t.Errorf("list inside the wheel: %q", got)
	}
	write("parts/alex/rim/part.step", tinyStep+"\n")
	if got := say(func() error { return add(c, []string{"alex/rim"}, false, &out) }); !strings.Contains(got, "has been edited") {
		t.Errorf("adding over an edited folder: %q", got)
	}
	if got := say(func() error { return remove(c, []string{"alex/rim"}, false, &out) }); !strings.Contains(got, "--force") {
		t.Errorf("removing an edited folder: %q", got)
	}
	if got := say(func() error { return list(c, false, &out) }); got != "alex/tire@1  newer: @2\nalex/rim@1   edited\n" {
		t.Errorf("list with an edit: %q", got)
	}
	say(func() error { return add(c, []string{"alex/rim"}, true, &out) })
	if got := say(func() error { return add(c, []string{"alex/tire"}, false, &out) }); got != "Added alex/tire@2 to parts/alex/tire\n" {
		t.Errorf("moving to the newest version: %q", got)
	}
	if got := pulledFrom("."); got != "alex/wheel@1" {
		t.Errorf("the wheel was added as %q", got)
	}
	os.MkdirAll("parts/unlisted", 0o755)
	if got := pulledFrom("parts/unlisted"); got != "" {
		t.Errorf("a folder that was never added came from %q", got)
	}
	os.Chdir("../../..")

	say(func() error { return publish(c, nil, false, &out) })
	if got := say(func() error { return add(c, []string{"alex/car"}, false, &out) }); !strings.Contains(got, "cannot hold itself") {
		t.Errorf("adding a package to itself: %q", got)
	}
	os.Mkdir("../shop", 0o755)
	os.Chdir("../shop")
	if got := say(func() error { return add(c, []string{"alex/car"}, false, &out) }); got != "Added alex/car@1 to parts/alex/car, with the 1 packages it is made of\n" {
		t.Errorf("adding an assembly: %q", got)
	}
	if _, err := os.Stat("parts/alex/car/parts/alex/wheel/part.step"); err != nil {
		t.Error("an added assembly should come with its parts, one level down")
	}
	if _, err := os.Stat("parts/alex/car/parts/alex/wheel/parts"); err == nil {
		t.Error("and no deeper")
	}
	if got := read("gabe.json"); got != "{\n  \"parts\": [\n    { \"part\": \"alex/car@1\" }\n  ]\n}\n" {
		t.Errorf("gabe.json in a folder with no package of its own: %q", got)
	}

	if got := say(func() error { return flag(c, []string{"alex/car", "needs", "a", "motor"}, false, &out) }); got != "alex/car is flagged: needs a motor\n" {
		t.Errorf("flag: %q", got)
	}
	if got := say(func() error { return flag(c, []string{"alex/car"}, false, &out) }); !strings.HasPrefix(got, "error: say it in a sentence") {
		t.Errorf("flag with no sentence: %q", got)
	}
	if got := say(func() error { return list(c, false, &out) }); got != "alex/car@1  flag: needs a motor\n" {
		t.Errorf("list with a flag: %q", got)
	}
	say(func() error { return flag(c, []string{"alex/car"}, true, &out) })
	if got := say(func() error { return remove(c, []string{"alex/car"}, false, &out) }); got != "Removed alex/car\n" {
		t.Errorf("remove: %q", got)
	}
	if _, err := os.Stat("parts/alex"); err == nil {
		t.Error("remove should delete the folder")
	}
	if got := say(func() error { return list(c, false, &out) }); !strings.HasPrefix(got, "No packages have been added here") {
		t.Errorf("list after remove: %q", got)
	}

	os.Mkdir("My Bracket 2", 0o755)
	os.Chdir("My Bracket 2")
	t.Setenv("GABE_TOKEN", "")
	if got := say(func() error { return initProject(newClient(), nil, &out) }); !strings.HasPrefix(got, "Wrote gabe.json for your-name/my-bracket-2. The name comes from this folder") {
		t.Errorf("init: %q", got)
	}
	if got := read("gabe.json"); got != "{\n  \"name\": \"your-name/my-bracket-2\",\n  \"description\": \"\"\n}\n" {
		t.Errorf("starter gabe.json: %q", got)
	}
	if err := initProject(newClient(), nil, &out); err == nil {
		t.Error("init twice should fail")
	}
	os.Remove("gabe.json")
	if got := say(func() error { return initProject(newClient(), []string{"Wheel Hub"}, &out) }); !strings.HasPrefix(got, "Wrote gabe.json for your-name/wheel-hub.\n") {
		t.Errorf("init with a name: %q", got)
	}
	write("gabe.json", `{"folder": "../outside"}`)
	if err := add(c, []string{"alex/tire"}, false, &out); err == nil {
		t.Error("a folder outside the project should be refused")
	}
	write("gabe.json", `{"folder": "vendor/cad"}`)
	if got := say(func() error { return add(c, []string{"alex/tire"}, false, &out) }); got != "Added alex/tire@2 to vendor/cad/alex/tire\n" {
		t.Errorf("a custom folder: %q", got)
	}
}
