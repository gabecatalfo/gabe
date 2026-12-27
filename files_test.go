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
	by := map[string]string{}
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
			Base     *int
		}
		json.NewDecoder(r.Body).Decode(&asked)
		manifest, err := parseProject(asked.Manifest)
		if err != nil || manifest.Folder != "" || manifest.Version != 0 {
			http.Error(w, `{"error":"gabe.json is not valid"}`, http.StatusBadRequest)
			return
		}
		if asked.Base != nil && *asked.Base != latest[manifest.Name] {
			http.Error(w, `{"error":"the package has moved on"}`, http.StatusBadRequest)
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
		by[pending.manifest.ref()] = r.Header.Get("Gabe-Agent")
		json.NewEncoder(w).Encode(map[string]any{"manifest": pending.manifest})
	})
	mux.HandleFunc("GET /{owner}/{ref}", func(w http.ResponseWriter, r *http.Request) {
		found, ok := find(r.PathValue("owner"), r.PathValue("ref"))
		if !ok {
			http.Error(w, `{"error":"No package."}`, http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"manifest": found.manifest, "files": found.listed,
			"latest": latest[found.manifest.Name], "by": by[found.manifest.ref()]})
	})
	mux.HandleFunc("GET /{owner}/{ref}/{file}", func(w http.ResponseWriter, r *http.Request) {
		found, _ := find(r.PathValue("owner"), r.PathValue("ref"))
		data, ok := found.files[r.PathValue("file")]
		if !ok {
			http.Error(w, "no such file", http.StatusNotFound)
			return
		}
		w.Write(data)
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
	if got := say(func() error { return publish(c, []string{"tire"}, false, false, &out) }); !strings.Contains(got, `no field "uses"`) || !strings.Contains(got, "README.md") {
		t.Errorf("an unknown field: %q", got)
	}
	write("tire/gabe.json", `{"name": "alex/tire", "description": "A tire."}`)
	if got := say(func() error { return publish(c, []string{"tire"}, false, false, &out) }); !strings.Contains(got, "no part.step") {
		t.Errorf("a folder with no part.step: %q", got)
	}
	write("tire/part.step", tinyStep)
	write("tire/README.md", "Presses onto alex/rim.")
	write("tire/source.py", "print('tire')")
	if got := say(func() error { return publish(c, []string{"tire"}, true, false, &out) }); got != "Ready to publish as alex/tire@1. Nothing was uploaded.\n" {
		t.Errorf("publish --check: %q", got)
	}
	if got := say(func() error { return publish(c, []string{"tire"}, false, false, &out) }); !strings.HasPrefix(got, "Published alex/tire@1\n") {
		t.Fatalf("publish: %q", got)
	}
	if got := read("tire/gabe.json"); !strings.Contains(got, `"version": 1`) {
		t.Errorf("publishing should record the version: %s", got)
	}
	write("rim/gabe.json", `{"name": "alex/rim", "description": "A rim."}`)
	write("rim/part.step", tinyStep)
	if got := say(func() error { return publish(c, []string{"rim"}, false, false, &out) }); !strings.HasPrefix(got, "Published alex/rim@1\n") {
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
	if got := say(func() error { return list(c, nil, false, &out) }); got != "alex/tire@1\nalex/rim@1\n" {
		t.Errorf("list: %q", got)
	}
	if got := say(func() error { return publish(c, nil, false, false, &out) }); !strings.HasPrefix(got, "Built part.step from 2 placements of 2 packages\nPublished alex/wheel@1\n") {
		t.Fatalf("publishing an assembly should build it first: %q", got)
	}
	os.Chdir("..")

	write("car/gabe.json", `{"name": "alex/car", "description": "A car.", "parts": [
		{"part": "alex/wheel@1", "at": [110, 80, 42]},
		{"part": "alex/wheel@1", "at": [110, -80, 42], "rotate": [0, 0, 180]}]}`)
	os.Chdir("car")
	if got := say(func() error { return build(".", true, &out) }); !strings.Contains(got, "is not on disk. Run gabe pull") {
		t.Errorf("building before pulling: %q", got)
	}
	if got := say(func() error { return pull(c, nil, false, false, &out) }); got != "Pulled 3 packages into parts\n" {
		t.Fatalf("pull: %q", got)
	}
	if read("parts/alex/wheel/parts/alex/tire/part.step") == "" {
		t.Error("pull should fetch the parts of a part by the same owner")
	}
	if got := say(func() error { return pull(c, []string{"parts/alex/wheel"}, false, false, &out) }); got != "All 3 packages are already in parts\n" {
		t.Errorf("pulling one level further: %q", got)
	}
	if got := say(func() error { return pull(c, nil, false, false, &out) }); got != "All 3 packages are already in parts\n" {
		t.Errorf("pulling twice: %q", got)
	}
	if got := say(func() error { return build(".", true, &out) }); got != "Built part.step from 2 placements of 1 packages\n" {
		t.Errorf("build: %q", got)
	}
	if got := say(func() error { return list(c, nil, false, &out) }); got != "alex/wheel@1  placed 2 times\n" {
		t.Errorf("list: %q", got)
	}

	write("../tire/gabe.json", `{"name": "alex/tire", "description": "A tire.", "version": 1}`)
	if got := say(func() error { return publish(c, []string{"../tire"}, false, false, &out) }); !strings.Contains(got, "Published alex/tire@2") {
		t.Fatalf("a second version: %q", got)
	}
	if got := read("../tire/gabe.json"); !strings.Contains(got, `"version": 2`) {
		t.Errorf("after publishing, the version is recorded: %s", got)
	}
	os.Chdir("parts/alex/wheel")
	if got := say(func() error { return list(c, nil, false, &out) }); got != "alex/tire@1  newer: @2, gabe pull --latest takes it\nalex/rim@1\n" {
		t.Errorf("list inside the wheel: %q", got)
	}
	write("parts/alex/rim/part.step", tinyStep+"\n")
	if got := say(func() error { return add(c, []string{"alex/rim"}, false, &out) }); !strings.Contains(got, "has been edited") {
		t.Errorf("adding over an edited folder: %q", got)
	}
	if got := say(func() error { return remove(c, []string{"alex/rim"}, false, &out) }); !strings.Contains(got, "--force") {
		t.Errorf("removing an edited folder: %q", got)
	}
	if got := say(func() error { return list(c, nil, false, &out) }); got != "alex/tire@1  newer: @2, gabe pull --latest takes it\nalex/rim@1   edited\n" {
		t.Errorf("list with an edit: %q", got)
	}
	say(func() error { return add(c, []string{"alex/rim"}, true, &out) })
	if got := say(func() error { return add(c, []string{"alex/tire"}, false, &out) }); got != "Added alex/tire@2 to parts/alex/tire\n" {
		t.Errorf("moving to the newest version: %q", got)
	}
	if _, _, got := projectAbove("."); got != "alex/wheel@1" {
		t.Errorf("the wheel was added as %q", got)
	}
	os.MkdirAll("parts/unlisted", 0o755)
	if _, _, got := projectAbove("parts/unlisted"); got != "" {
		t.Errorf("a folder that was never added came from %q", got)
	}
	os.Chdir("../../..")

	say(func() error { return publish(c, nil, false, false, &out) })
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

	if got := say(func() error { return remove(c, []string{"alex/car"}, false, &out) }); got != "Removed alex/car\n" {
		t.Errorf("remove: %q", got)
	}
	if _, err := os.Stat("parts/alex"); err == nil {
		t.Error("remove should delete the folder")
	}
	if got := say(func() error { return list(c, nil, false, &out) }); !strings.HasPrefix(got, "No packages have been added here") {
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
	if got := say(func() error { return initProject(newClient(), nil, &out) }); !strings.Contains(got, "left as it is") || read("gabe.json") == "" {
		t.Errorf("init twice should explain and change nothing: %q", got)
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

func TestTeam(t *testing.T) {
	t.Setenv("GABE_URL", fakeRegistry(t).URL)
	t.Setenv("GABE_TOKEN", "gabe_alex")
	start, _ := os.Getwd()
	base := t.TempDir()
	t.Cleanup(func() { os.Chdir(start) })
	c := newClient()
	var out bytes.Buffer
	as := func(agent, dir string, action func() error) string {
		t.Helper()
		t.Setenv("GABE_AGENT", agent)
		os.MkdirAll(filepath.Join(base, dir), 0o755)
		os.Chdir(filepath.Join(base, dir))
		out.Reset()
		if err := action(); err != nil {
			return "error: " + err.Error()
		}
		return out.String()
	}
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(base, path)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		data, _ := os.ReadFile(filepath.Join(base, path))
		return string(data)
	}

	write("fay/gabe.json", `{"name": "alex/rover", "description": "A rover.", "parts": [{"part": "alex/arm", "at": [0, 0, 10]}]}`)
	write("fay/README.md", "Origin at the center.\nThe arm bolts on at z=10.\n")
	if got := as("fay", "fay", func() error { return publish(c, nil, false, false, &out) }); !strings.Contains(got, "Left out alex/arm") || !strings.Contains(got, "Published alex/rover@1") {
		t.Fatalf("a project whose parts are not built yet: %q", got)
	}

	if got := as("ada", "ada", func() error { return pull(c, []string{"alex/rover"}, false, false, &out) }); got != "Pulled alex/rover@1 into rover\nNot published yet: 1. Each has an empty folder under rover/parts to be built in.\n" {
		t.Fatalf("pulling a project: %q", got)
	}
	if got := read("ada/rover/parts/alex/arm/gabe.json"); !strings.Contains(got, `"name": "alex/arm"`) {
		t.Fatalf("a part to be built should have its folder: %q", got)
	}

	write("fay/README.md", "Origin at the center.\nThe arm bolts on at z=12.\n")
	as("fay", "fay", func() error { return publish(c, nil, false, false, &out) })

	write("ada/rover/parts/alex/arm/gabe.json", `{"name": "alex/arm", "description": "An arm."}`)
	write("ada/rover/parts/alex/arm/part.step", tinyStep)
	write("ada/rover/parts/alex/arm/make.py", "a script")
	arm := "ada/rover/parts/alex/arm"
	got := as("ada", arm, func() error { return publish(c, nil, false, false, &out) })
	for _, want := range []string{"the agreement this part belongs to has changed", "Updated alex/rover from version 1 to 2 by fay", "- The arm bolts on at z=10.", "+ The arm bolts on at z=12.", "publish again"} {
		if !strings.Contains(got, want) {
			t.Errorf("publishing against an old agreement should say %q: %q", want, got)
		}
	}
	if got := read("ada/rover/gabe.json"); !strings.Contains(got, `"version": 2`) {
		t.Errorf("the refused publish should have fetched the new agreement: %s", got)
	}
	if read(arm+"/make.py") == "" || read(arm+"/part.step") == "" {
		t.Error("pulling a project must leave the work inside it alone")
	}
	if got := as("ada", arm, func() error { return publish(c, nil, false, false, &out) }); !strings.Contains(got, "Published alex/arm@1") {
		t.Fatalf("publishing once up to date: %q", got)
	}

	if got := as("fay", "fay", func() error { return list(c, nil, false, &out) }); got != "alex/arm  published: @1 by ada, run gabe pull\n" {
		t.Errorf("the lead's list: %q", got)
	}
	as("fay", "fay", func() error { return pull(c, nil, false, false, &out) })
	if got := as("fay", "fay", func() error { return publish(c, nil, false, false, &out) }); !strings.Contains(got, "gabe.json now places 1 parts") || !strings.Contains(got, "Published alex/rover@3") {
		t.Errorf("the lead publishing with the part built: %q", got)
	}
	if got := read("fay/gabe.json"); !strings.Contains(got, `"alex/arm@1"`) {
		t.Errorf("the published project should say which version it places: %s", got)
	}

	as("ben", "ben", func() error { return pull(c, []string{"alex/arm"}, false, false, &out) })
	write(arm+"/README.md", "Two M3 holes, 20 apart.\n")
	as("ada", arm, func() error { return pull(c, []string{"../../.."}, false, false, &out) })
	if got := as("ada", arm, func() error { return publish(c, nil, false, false, &out) }); !strings.Contains(got, "Published alex/arm@2") {
		t.Fatalf("a second version: %q", got)
	}
	got = as("ben", "ben/arm", func() error { return publish(c, nil, false, false, &out) })
	for _, want := range []string{"alex/arm is at version 2 by ada, and this folder started from version 1", "+ Two M3 holes, 20 apart."} {
		if !strings.Contains(got, want) {
			t.Errorf("publishing over a teammate's version should say %q: %q", want, got)
		}
	}

	if got := as("fay", "fay", func() error { return pull(c, nil, false, false, &out) }); !strings.Contains(got, "With a newer version: 1.") || !strings.Contains(read("fay/parts/alex/arm/gabe.json"), `"version": 1`) {
		t.Errorf("a plain pull keeps the versions gabe.json lists and says what is newer: %q", got)
	}
	if got := as("fay", "fay", func() error { return pull(c, nil, false, true, &out) }); !strings.HasPrefix(got, "Pulled 1 packages into parts\n") || !strings.Contains(read("fay/parts/alex/arm/gabe.json"), `"version": 2`) {
		t.Errorf("pull --latest: %q", got)
	}
	if got := as("fay", "fay", func() error { return add(c, []string{"alex/mast"}, false, &out) }); !strings.HasPrefix(got, "alex/mast is not published yet, so parts/alex/mast is an empty folder to build it in") {
		t.Errorf("adding a part that is not built yet: %q", got)
	}
	if got := as("fay", "fay", func() error { return publish(c, nil, false, false, &out) }); !strings.Contains(read("fay/gabe.json"), `"alex/arm@2"`) || !strings.Contains(got, "Left out alex/mast") || !strings.Contains(got, "Published alex/rover@4") {
		t.Errorf("publishing records the versions on disk: %q", got)
	}

	old := "# Rover\nOrigin at the center.\nArm at z=10.\nPaper is A4.\n"
	new := "# Rover\nOrigin at the center.\nArm at z=12.\nPaper is A4.\nBoards up to 12 mm.\n"
	if got := strings.Join(readmeChanges([]byte(old), []byte(new)), "|"); got != "- Arm at z=10.|+ Arm at z=12.|+ Boards up to 12 mm." {
		t.Errorf("README changes should pair up in the order of the document: %q", got)
	}

	as("ada", "ada/rover", func() error { return pull(c, nil, false, false, &out) })
	write("ada/rover/README.md", read("ada/rover/README.md")+"ada asks: may the arm be 2 mm wider?\n")
	if got := as("ada", "ada/rover", func() error { return publish(c, nil, false, true, &out) }); !strings.Contains(got, "Published alex/rover@5") || !strings.Contains(got, "Only README.md changed") || strings.Contains(got, "Built") {
		t.Errorf("a note should publish without building: %q", got)
	}
	if got := as("fay", "fay", func() error { return pull(c, nil, false, false, &out) }); !strings.Contains(got, "+ ada asks: may the arm be 2 mm wider?") || !strings.Contains(read("fay/gabe.json"), `"alex/arm@2"`) {
		t.Errorf("the lead should see the note, with the parts as they were: %q", got)
	}
	write("fay/parts/alex/mast/gabe.json", `{"name": "alex/mast", "description": "A mast."}`)
	write("fay/parts/alex/mast/part.step", tinyStep)
	if got := as("fay", "fay", func() error { return build(".", true, &out) }); !strings.Contains(got, "Built in alex/mast from its folder") {
		t.Errorf("gabe build should include a part that is not published yet: %q", got)
	}
}
