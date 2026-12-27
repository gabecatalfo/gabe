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

const maxFile = 64 << 20

type fileInfo struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// fetch replaces dir with one published package: its gabe.json and files.
func fetch(c *client, found record, dir string) error {
	base := fmt.Sprintf("%s/%s/", c.url, found.Manifest.ref())
	files := map[string][]byte{projectFile: found.Manifest.encode()}
	for _, f := range found.Files {
		if f.Name != filepath.Base(f.Name) || strings.HasPrefix(f.Name, ".") || f.Name == projectFile {
			return fmt.Errorf("the registry listed a file with an unsafe name: %q", f.Name)
		}
		_, data, err := c.do("GET", base+f.Name, nil, nil, maxFile+1)
		if err != nil {
			return fmt.Errorf("%s of %s: %w", f.Name, found.Manifest.ref(), err)
		}
		if sum(data) != f.SHA256 {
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
	return nil
}

// pullParts fetches the packages a project's gabe.json lists, one level deep,
// and leaves alone the ones already on disk at the listed version.
func pullParts(c *client, root string, force bool) (fetched, kept int, err error) {
	p, _, err := readProject(root)
	if err != nil {
		return 0, 0, err
	}
	names, versions, err := p.pins()
	if err != nil {
		return 0, 0, err
	}
	for _, name := range names {
		dir := p.dir(root, name)
		if local, exists, _ := readProject(dir); exists && local.Name == name && local.Version == versions[name] {
			kept++
			continue
		}
		if err := replaceable(c, dir, force); err != nil {
			return fetched, kept, err
		}
		found, err := c.record(fmt.Sprintf("%s@%d", name, versions[name]))
		if err != nil {
			return fetched, kept, fmt.Errorf("%s@%d: %w", name, versions[name], err)
		}
		if err := fetch(c, found, dir); err != nil {
			return fetched, kept, err
		}
		fetched++
	}
	return fetched, kept, nil
}

func pull(c *client, dirs []string, force bool, out io.Writer) error {
	root := "."
	if len(dirs) == 1 {
		root = dirs[0]
	} else if len(dirs) > 1 {
		return errors.New("name one folder, as in: gabe pull parts/gabe/rc-wheel. To add a package to this project: gabe add")
	}
	p, exists, err := readProject(root)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("no %s in %s. gabe pull fetches the parts a %s lists; to add a package: gabe add owner/name", projectFile, root, projectFile)
	}
	fetched, kept, err := pullParts(c, root, force)
	if err != nil {
		if fetched > 0 {
			err = fmt.Errorf("%s. %d packages arrived first; run gabe pull again for the rest", strings.TrimSuffix(err.Error(), "."), fetched)
		}
		return err
	}
	switch {
	case fetched+kept == 0:
		fmt.Fprintf(out, "%s lists no parts, so there was nothing to pull.\n", projectFile)
	case fetched == 0:
		fmt.Fprintf(out, "All %d packages are already in %s\n", kept, filepath.ToSlash(filepath.Join(root, p.folder())))
	default:
		fmt.Fprintf(out, "Pulled %d packages into %s\n", fetched, filepath.ToSlash(filepath.Join(root, p.folder())))
	}
	return nil
}

func add(c *client, names []string, force bool, out io.Writer) error {
	if len(names) != 1 {
		return errors.New("name one package, as in: gabe add gabe/turbofan. To fetch what gabe.json already lists: gabe pull")
	}
	found, err := c.record(names[0])
	if err != nil {
		return err
	}
	name, ref := found.Manifest.Name, found.Manifest.ref()
	p, _, err := readProject(".")
	if err != nil {
		return err
	}
	if _, _, err := p.pins(); err != nil {
		return err
	}
	if name == p.Name {
		return fmt.Errorf("this folder is %s, and a package cannot hold itself", name)
	}
	dir := p.dir(".", name)
	if err := replaceable(c, dir, force); err != nil {
		return err
	}
	if err := fetch(c, found, dir); err != nil {
		return err
	}
	placed := 0
	for i := range p.Parts {
		if strings.HasPrefix(p.Parts[i].Part, name+"@") {
			p.Parts[i].Part = ref
			placed++
		}
	}
	if placed == 0 {
		p.Parts = append(p.Parts, placement{Part: ref})
	}
	if err := p.write("."); err != nil {
		return err
	}
	inside, _, err := pullParts(c, dir, true)
	if err != nil {
		return fmt.Errorf("%s was added, but not all of the packages it is made of: %s. For the rest: gabe pull %s",
			ref, strings.TrimSuffix(err.Error(), "."), filepath.ToSlash(dir))
	}

	fmt.Fprintf(out, "Added %s to %s", ref, filepath.ToSlash(dir))
	if inside > 0 {
		fmt.Fprintf(out, ", with the %d packages it is made of", inside)
	}
	fmt.Fprintln(out)
	if placed > 1 {
		fmt.Fprintf(out, "All %d placements in %s now use version %d.\n", placed, projectFile, found.Manifest.Version)
	}
	if found.Flag != "" {
		fmt.Fprintf(out, "Its author flagged it: %s\n", found.Flag)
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
	p, exists, err := readProject(dir)
	if err != nil {
		return err
	}
	if !exists || p.Name == "" {
		return fmt.Errorf("no %s with a name in %s. gabe init writes one", projectFile, dir)
	}
	if len(p.Parts) > 0 {
		if err := build(dir, out); err != nil {
			return err
		}
	}
	sent := p
	sent.Version, sent.Folder = 0, ""
	if strings.HasPrefix(sent.Parent, p.Name+"@") {
		sent.Parent = ""
	}
	if from := pulledFrom(dir); from != "" && !strings.HasPrefix(from, p.Name+"@") {
		sent.Parent = from
	}

	paths := []string{filepath.Join(dir, "part.step")}
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err == nil {
		paths = append(paths, filepath.Join(dir, "README.md"))
	}
	sources, _ := filepath.Glob(filepath.Join(dir, "source.*"))
	if len(sources) > 1 {
		return fmt.Errorf("%s has %d source files. A package holds one at most, such as source.py", dir, len(sources))
	}
	paths = append(paths, sources...)
	contents := map[string][]byte{}
	var files []fileInfo
	for _, path := range paths {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no part.step in %s. Every package has one: export it from your source file, or for an assembly run gabe build", dir)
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

	asked, err := json.Marshal(map[string]any{"manifest": json.RawMessage(sent.encode()), "files": files, "check": check})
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
		Manifest project
	}
	if err := json.Unmarshal(answer, &started); err != nil {
		return err
	}
	if check {
		fmt.Fprintf(out, "Ready to publish as %s. Nothing was uploaded.\n", started.Manifest.ref())
		return nil
	}
	for _, f := range started.Files {
		if _, _, err := c.do("PUT", f.URL, f.Headers, contents[f.Name], 1<<20); err != nil {
			return fmt.Errorf("uploading %s: %w", f.Name, err)
		}
	}
	var done struct{ Manifest project }
	if _, err := c.call("POST", "/publish/"+started.Upload+".json", nil, &done); err != nil {
		return err
	}
	fmt.Fprintf(out, "Published %s\n%s/%s\n", done.Manifest.ref(), c.url, done.Manifest.Name)

	p.Version, p.Parent = done.Manifest.Version, done.Manifest.Parent
	if p.Changed != "" {
		p.Changed = ""
		fmt.Fprintf(out, "Cleared changed in %s, ready for the next version.\n", projectFile)
	}
	return p.write(dir)
}

// pulledFrom reports which package a folder was added as, as owner/name@3,
// when the nearest gabe.json above it lists that folder as one of its parts.
func pulledFrom(dir string) string {
	full, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for root := filepath.Dir(full); root != filepath.Dir(root); root = filepath.Dir(root) {
		above, exists, err := readProject(root)
		if !exists && err == nil {
			continue
		}
		inside, err := filepath.Rel(filepath.Join(root, above.folder()), full)
		if err != nil {
			return ""
		}
		for _, placed := range above.Parts {
			if strings.HasPrefix(placed.Part, filepath.ToSlash(inside)+"@") {
				return placed.Part
			}
		}
		return ""
	}
	return ""
}
