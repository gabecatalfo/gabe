package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	defaultFolder = "parts"
	pulledLog     = "gabe.json"
	maxFile       = 64 << 20
)

type fileInfo struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type pulledPart struct {
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// pulled is gabe.json. Folder is where gabe add puts packages, and can be
// edited by hand.
type pulled struct {
	Folder string                `json:"folder"`
	Parts  map[string]pulledPart `json:"parts"`
}

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// folderHash covers every file's name and contents, so any edit changes it.
func folderHash(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	all := sha256.New()
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(all, "%s %s\n", entry.Name(), sum(data))
	}
	return hex.EncodeToString(all.Sum(nil)), nil
}

func readPulled(root string) (pulled, error) {
	log := pulled{Folder: defaultFolder, Parts: map[string]pulledPart{}}
	data, err := os.ReadFile(filepath.Join(root, pulledLog))
	if errors.Is(err, os.ErrNotExist) {
		return log, nil
	} else if err != nil {
		return log, err
	}
	if err := json.Unmarshal(data, &log); err != nil {
		return log, fmt.Errorf("%s is not valid: %w", pulledLog, err)
	}
	if log.Parts == nil {
		log.Parts = map[string]pulledPart{}
	}
	if log.Folder == "" {
		log.Folder = defaultFolder
	}
	if !filepath.IsLocal(log.Folder) {
		return log, fmt.Errorf("folder in %s must be a path inside the project, not %q", pulledLog, log.Folder)
	}
	return log, nil
}

func writePulled(log pulled) error {
	encoded, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(pulledLog, append(encoded, '\n'), 0o644)
}

func add(c *client, names []string, out io.Writer) error {
	if len(names) != 1 {
		return errors.New("name one package, as in: gabe add gabe/turbofan")
	}
	path, err := packagePath(names[0])
	if err != nil {
		return err
	}
	var found struct {
		Manifest struct {
			Name    string
			Version int
		}
		Files []fileInfo
	}
	if _, err := c.call("GET", path+".json", nil, &found); err != nil {
		return err
	}
	name, version := found.Manifest.Name, found.Manifest.Version
	log, err := readPulled(".")
	if err != nil {
		return err
	}
	dir := filepath.Join(log.Folder, filepath.FromSlash(name))
	if current, err := folderHash(dir); err == nil && current != log.Parts[name].SHA256 {
		return fmt.Errorf("%s has been edited since it was added, or was not added by gabe. Move or delete it first", dir)
	}

	base := fmt.Sprintf("%s/%s@%d/", c.url, name, version)
	files := map[string][]byte{}
	for _, f := range append(found.Files, fileInfo{Name: "manifest.json"}) {
		if f.Name != filepath.Base(f.Name) || strings.HasPrefix(f.Name, ".") {
			return fmt.Errorf("the registry listed a file with an unsafe name: %q", f.Name)
		}
		_, data, err := c.do("GET", base+f.Name, nil, nil, maxFile+1)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		if f.SHA256 != "" && sum(data) != f.SHA256 {
			return fmt.Errorf("%s arrived damaged: its hash does not match the registry's", f.Name)
		}
		files[f.Name] = data
	}

	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for file, data := range files {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			return err
		}
	}
	hash, err := folderHash(dir)
	if err != nil {
		return err
	}
	log.Parts[name] = pulledPart{version, hash}
	if err := writePulled(log); err != nil {
		return err
	}

	fmt.Fprintf(out, "Added %s@%d to %s\n", name, version, filepath.ToSlash(dir))
	if len(found.Files) == 0 {
		fmt.Fprintln(out, "It has a manifest only: no part.step or source has been published for it yet.")
	}
	return nil
}

func publish(c *client, dirs []string, check bool, out io.Writer) error {
	dir := "."
	if len(dirs) == 1 {
		dir = dirs[0]
	} else if len(dirs) > 1 {
		return errors.New("name one folder, as in: gabe publish parts/gianna/coffee-table")
	}
	if c.token == "" {
		return errors.New("not logged in. Run gabe login")
	}

	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no manifest.json in %s. A package is a manifest.json, a part.step and a source file such as source.py", dir)
	} else if err != nil {
		return err
	}
	manifest := map[string]any{}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("manifest.json is not valid: %w", err)
	}
	name, _ := manifest["name"].(string)
	delete(manifest, "version")
	if parent, _ := manifest["parent"].(string); strings.HasPrefix(parent, name+"@") {
		delete(manifest, "parent")
	}
	if from, version := pulledFrom(dir); from != "" && from != name {
		manifest["parent"] = fmt.Sprintf("%s@%d", from, version)
	}

	sources, _ := filepath.Glob(filepath.Join(dir, "source.*"))
	if len(sources) != 1 {
		return fmt.Errorf("%s needs exactly one source file, such as source.py, and has %d", dir, len(sources))
	}
	contents := map[string][]byte{}
	var files []fileInfo
	for _, path := range []string{filepath.Join(dir, "part.step"), sources[0]} {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no %s in %s", filepath.Base(path), dir)
		} else if err != nil {
			return err
		}
		if info.Size() > maxFile {
			return fmt.Errorf("%s is larger than %d MB", filepath.Base(path), maxFile>>20)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		contents[filepath.Base(path)] = data
		files = append(files, fileInfo{filepath.Base(path), int64(len(data)), sum(data)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })

	asked, err := json.Marshal(map[string]any{"manifest": manifest, "files": files, "check": check})
	if err != nil {
		return err
	}
	_, answer, err := c.do("POST", c.url+"/publish.json", map[string]string{"Content-Type": "application/json"}, asked, 1<<20)
	if err != nil {
		return err
	}
	var started struct {
		Upload string
		Files  []struct {
			Name, URL string
			Headers   map[string]string
		}
	}
	if err := json.Unmarshal(answer, &started); err != nil {
		return err
	}
	if check {
		var ready struct {
			Manifest struct {
				Name    string
				Version int
			}
		}
		if err := json.Unmarshal(answer, &ready); err != nil {
			return err
		}
		fmt.Fprintf(out, "Ready to publish as %s@%d. Nothing was uploaded.\n", ready.Manifest.Name, ready.Manifest.Version)
		return nil
	}
	for _, f := range started.Files {
		if _, _, err := c.do("PUT", f.URL, f.Headers, contents[f.Name], 1<<20); err != nil {
			return fmt.Errorf("uploading %s: %w", f.Name, err)
		}
	}
	var done struct {
		Manifest struct {
			Name    string
			Version int
		}
	}
	if _, err := c.call("POST", "/publish/"+started.Upload+".json", nil, &done); err != nil {
		return err
	}
	fmt.Fprintf(out, "Published %s@%d\n%s/%s\n", done.Manifest.Name, done.Manifest.Version, c.url, done.Manifest.Name)
	return nil
}

// pulledFrom reports which package a folder was added from, when it sits
// in the parts folder of a project: the nearest gabe.json above it.
func pulledFrom(dir string) (name string, version int) {
	full, err := filepath.Abs(dir)
	if err != nil {
		return "", 0
	}
	for root := filepath.Dir(full); root != filepath.Dir(root); root = filepath.Dir(root) {
		if _, err := os.Stat(filepath.Join(root, pulledLog)); err != nil {
			continue
		}
		log, err := readPulled(root)
		if err != nil {
			return "", 0
		}
		inside, err := filepath.Rel(filepath.Join(root, log.Folder), full)
		if err != nil {
			return "", 0
		}
		name = filepath.ToSlash(inside)
		if part, added := log.Parts[name]; added {
			return name, part.Version
		}
		return "", 0
	}
	return "", 0
}
