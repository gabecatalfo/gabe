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

// download gets one published version: its gabe.json and its files.
func download(c *client, found record) (map[string][]byte, error) {
	base := fmt.Sprintf("%s/%s/", c.url, found.Manifest.ref())
	files := map[string][]byte{projectFile: found.Manifest.encode()}
	for _, f := range found.Files {
		if f.Name != filepath.Base(f.Name) || strings.HasPrefix(f.Name, ".") || f.Name == projectFile {
			return nil, fmt.Errorf("the registry listed a file with an unsafe name: %q", f.Name)
		}
		_, data, err := c.do("GET", base+f.Name, nil, nil, maxFile+1)
		if err != nil {
			return nil, fmt.Errorf("%s of %s: %w", f.Name, found.Manifest.ref(), err)
		}
		if sum(data) != f.SHA256 {
			return nil, fmt.Errorf("%s arrived damaged: its hash does not match the registry's", f.Name)
		}
		files[f.Name] = data
	}
	return files, nil
}

// place writes a version's files into dir over the version that was there.
// Files that are not part of a package, such as a script, are left alone.
func place(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	stale, _ := filepath.Glob(filepath.Join(dir, "source.*"))
	for _, path := range append(stale, filepath.Join(dir, "README.md")) {
		os.Remove(path)
	}
	for file, data := range files {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// fetch puts one published package in dir, without the parts it places. Work
// under the folder, such as a part being built in it, is left alone.
func fetch(c *client, found record, dir string) error {
	files, err := download(c, found)
	if err != nil {
		return err
	}
	return place(dir, files)
}

// pullParts fetches the packages a project's gabe.json lists. A part by the
// project's own owner has its parts fetched in turn, so a team's project
// arrives whole; anyone else's part arrives as one finished shape.
// A part with no version follows the newest one published, and every part
// does when latest is set. A part that is not published gets a folder to be
// built in. A folder already at the wanted version, or ahead of it, is left
// alone. behind counts the parts left at a version that is not the newest.
func pullParts(c *client, root string, force, latest bool) (fetched, kept, waiting, behind int, err error) {
	return pullLevel(c, root, force, latest, 0)
}

const maxDepth = 12

func pullLevel(c *client, root string, force, latest bool, depth int) (fetched, kept, waiting, behind int, err error) {
	p, _, err := readProject(root)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	names, versions, err := p.pins()
	if err != nil {
		return 0, 0, 0, 0, err
	}
	for _, name := range names {
		dir, want := p.dir(root, name), versions[name]
		local, exists, _ := readProject(dir)
		found, published, err := c.latest(name)
		switch {
		case err != nil:
			return fetched, kept, waiting, behind, fmt.Errorf("%s: %w", name, err)
		case !published && want > 0:
			return fetched, kept, waiting, behind, fmt.Errorf("%s@%d, which %s lists, does not exist", name, want, projectFile)
		case !published:
			waiting++
			if !exists {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return fetched, kept, waiting, behind, err
				}
				if err := (project{Name: name}).write(dir); err != nil {
					return fetched, kept, waiting, behind, err
				}
			}
			continue
		}
		if want == 0 || latest {
			want = found.Manifest.Version
		}
		if exists && local.Name == name && local.Version >= want {
			kept++
			want = local.Version
		} else {
			if err := replaceable(c, dir, force); err != nil {
				return fetched, kept, waiting, behind, err
			}
			if want != found.Manifest.Version {
				if found, err = c.record(fmt.Sprintf("%s@%d", name, want)); err != nil {
					return fetched, kept, waiting, behind, fmt.Errorf("%s@%d: %w", name, want, err)
				}
			}
			if err := fetch(c, found, dir); err != nil {
				return fetched, kept, waiting, behind, err
			}
			fetched++
		}
		if found.Latest > want {
			behind++
		}
		owner, _, _ := strings.Cut(name, "/")
		if strings.HasPrefix(p.Name, owner+"/") && depth < maxDepth {
			f, k, w, b, err := pullLevel(c, dir, force, latest, depth+1)
			fetched, kept, waiting, behind = fetched+f, kept+k, waiting+w, behind+b
			if err != nil {
				return fetched, kept, waiting, behind, err
			}
		}
	}
	return fetched, kept, waiting, behind, nil
}

// projectAbove finds the nearest gabe.json above a folder that places it, and
// the part that gabe.json lists it as.
func projectAbove(dir string) (root string, above project, part string) {
	full, err := filepath.Abs(dir)
	if err != nil {
		return "", above, ""
	}
	for root := filepath.Dir(full); root != filepath.Dir(root); root = filepath.Dir(root) {
		above, exists, err := readProject(root)
		if !exists && err == nil {
			continue
		}
		inside, err := filepath.Rel(filepath.Join(root, above.folder()), full)
		if err != nil {
			return "", project{}, ""
		}
		for _, placed := range above.Parts {
			if name, _ := placed.pin(); name == filepath.ToSlash(inside) {
				return root, above, placed.Part
			}
		}
		return "", project{}, ""
	}
	return "", above, ""
}

// refresh brings a folder's own package up to the newest version, keeping the
// parts under it, and prints how its README changed. A folder with edits is
// left alone unless forced.
func refresh(c *client, root string, force bool, out io.Writer) (updated bool, err error) {
	p, _, err := readProject(root)
	if err != nil || p.Name == "" || p.Version == 0 {
		return false, err
	}
	found, changes, err := c.newer(p.Name, p.Version)
	if err != nil || found.Manifest.Version <= p.Version {
		return false, err
	}
	if at, err := c.record(p.ref()); !force && (err != nil || edited(root, at)) {
		fmt.Fprintf(out, "%s is out%s, and this folder has edits to version %d, so it was left alone. To take the new version over them: gabe pull --force\n%s",
			found.Manifest.ref(), by(found), p.Version, changesText(changes))
		return false, nil
	}
	files, err := download(c, found)
	if err != nil {
		return false, err
	}
	newest := found.Manifest
	newest.Folder = p.Folder
	files[projectFile] = newest.encode()
	if err := place(root, files); err != nil {
		return false, err
	}
	fmt.Fprintf(out, "Updated %s from version %d to %d%s\n%s", p.Name, p.Version, found.Manifest.Version, by(found), changesText(changes))
	return true, nil
}

func pull(c *client, args []string, force, latest bool, out io.Writer) error {
	root := "."
	if len(args) > 1 {
		return errors.New("name one folder or one package, as in: gabe pull parts/gabe/rc-wheel, or gabe pull gabe/rc-car")
	}
	if len(args) == 1 {
		root = args[0]
		if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
			found, err := c.record(root)
			if err != nil {
				return err
			}
			_, root, _ = strings.Cut(found.Manifest.Name, "/")
			if err := replaceable(c, root, force); err != nil {
				return err
			}
			if err := fetch(c, found, root); err != nil {
				return err
			}
			fmt.Fprintf(out, "Pulled %s into %s\n", found.Manifest.ref(), root)
			if len(found.PartOf) > 0 {
				fmt.Fprintf(out, "%s is a part of %s, whose README is the agreement above it. To work on it as part of that: gabe pull %s\n",
					found.Manifest.Name, strings.Join(found.PartOf, " and "), found.PartOf[0])
			}
		}
	}
	p, exists, err := readProject(root)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("no %s in %s. gabe pull fetches the parts a %s lists; to add a package: gabe add owner/name", projectFile, root, projectFile)
	}
	above := projectsAbove(root)
	for i := len(above) - 1; i >= 0; i-- {
		if _, err := refresh(c, above[i], force, out); err != nil {
			return err
		}
	}
	if _, err := refresh(c, root, force, out); err != nil {
		return err
	}
	top := root
	if len(above) > 0 {
		top = above[len(above)-1]
	}
	fetched, kept, waiting, behind, err := pullParts(c, top, force, latest)
	if owner, _, _ := strings.Cut(p.Name, "/"); err == nil && top != root && !strings.HasPrefix(projectName(top), owner+"/") {
		var f, k, w, b int
		f, k, w, b, err = pullParts(c, root, force, latest)
		fetched, kept, waiting, behind = fetched+f, kept+k, waiting+w, behind+b
	}
	if err != nil {
		if fetched > 0 {
			err = fmt.Errorf("%s. %d packages arrived first; run gabe pull again for the rest", strings.TrimSuffix(err.Error(), "."), fetched)
		}
		return err
	}
	if here, err := os.Getwd(); err == nil {
		if relative, err := filepath.Rel(here, top); err == nil {
			top = relative
		}
	}
	folder := filepath.ToSlash(filepath.Join(top, p.folder()))
	switch {
	case fetched+kept+waiting == 0:
		fmt.Fprintf(out, "%s lists no parts, so there was nothing to pull.\n", projectFile)
	case fetched+kept == 0:
	case fetched == 0:
		fmt.Fprintf(out, "All %d packages are already in %s\n", kept, folder)
	default:
		fmt.Fprintf(out, "Pulled %d packages into %s\n", fetched, folder)
	}
	if latest && fetched > 0 {
		fmt.Fprintf(out, "The next gabe publish here writes their versions into %s.\n", projectFile)
	}
	if waiting > 0 {
		fmt.Fprintf(out, "Not published yet: %d. Each has an empty folder under %s to be built in.\n", waiting, folder)
	}
	if behind > 0 {
		fmt.Fprintf(out, "With a newer version: %d. gabe list shows what changed, and gabe pull --latest takes them.\n", behind)
	}
	return nil
}

// add puts a package in this folder's assembly. One that is not published
// yet gets an empty folder, to be built there.
func add(c *client, names []string, force bool, out io.Writer) error {
	if len(names) != 1 {
		return errors.New("name one package, as in: gabe add gabe/turbofan. To fetch what gabe.json already lists: gabe pull")
	}
	if _, err := packagePath(names[0]); err != nil {
		return err
	}
	p, _, err := readProject(".")
	if err != nil {
		return err
	}
	if _, _, err := p.pins(); err != nil {
		return err
	}
	name, _, pinned := strings.Cut(names[0], "@")
	if name == p.Name {
		return fmt.Errorf("this folder is %s, and a package cannot hold itself", name)
	}
	dir := p.dir(".", name)
	found, exists, err := c.latest(name)
	if err != nil {
		return err
	}
	ref := name
	switch {
	case !exists && pinned:
		return fmt.Errorf("%s has never been published, so it has no version %s", name, names[0][len(name)+1:])
	case !exists:
		if _, here, _ := readProject(dir); !here {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if err := (project{Name: name}).write(dir); err != nil {
				return err
			}
		}
	default:
		if pinned {
			if found, err = c.record(names[0]); err != nil {
				return err
			}
		}
		if err := replaceable(c, dir, force); err != nil {
			return err
		}
		if err := fetch(c, found, dir); err != nil {
			return err
		}
		ref = found.Manifest.ref()
	}
	placed := 0
	for i := range p.Parts {
		if placedName, _ := p.Parts[i].pin(); placedName == name {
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
	if !exists {
		fmt.Fprintf(out, "%s is not published yet, so %s is an empty folder to build it in. It is in %s; publish it from its folder.\n", name, filepath.ToSlash(dir), projectFile)
		return nil
	}
	inside, _, _, _, err := pullLevel(c, dir, true, false, maxDepth)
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
	return nil
}

// publish uploads a folder as a new version. With readme set it changes only
// the README: the shape and the parts stay those of the newest version, so a
// note to the team never rebuilds someone's assembly.
func publish(c *client, dirs []string, check, readme bool, out io.Writer) error {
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
	if err := upToDate(c, dir, p); err != nil {
		return err
	}
	sent := p
	contents := map[string][]byte{}
	if readme {
		note, err := os.ReadFile(filepath.Join(dir, "README.md"))
		if err != nil {
			return fmt.Errorf("no README.md in %s to publish", dir)
		}
		if p.Version == 0 {
			return fmt.Errorf("%s has never been published, so there is no shape to keep. Publish it whole: gabe publish", p.Name)
		}
		found, err := c.record(p.ref())
		if err != nil {
			return err
		}
		if contents, err = download(c, found); err != nil {
			return err
		}
		if string(contents["README.md"]) == string(note) {
			return fmt.Errorf("README.md here is the same as in %s, so there is nothing to publish", p.ref())
		}
		delete(contents, projectFile)
		contents["README.md"] = note
		sent = found.Manifest
	} else {
		pinned := 0
		for i, placed := range p.Parts {
			name, _ := placed.pin()
			folder := p.dir(dir, name)
			local, _, _ := readProject(folder)
			if _, err := os.Stat(filepath.Join(folder, "part.step")); err == nil && local.Name == name && local.Version == 0 {
				return fmt.Errorf("%s is built in %s but not published, so %s would go out without it. Publish it first: gabe publish %s",
					name, filepath.ToSlash(folder), p.Name, filepath.ToSlash(folder))
			}
			if local.Name == name && local.Version > 0 && local.ref() != placed.Part {
				p.Parts[i].Part = local.ref()
				pinned++
			}
		}
		if pinned > 0 && !check {
			fmt.Fprintf(out, "%s now places %d parts at the version in their folders\n", projectFile, pinned)
		}
		if len(p.Parts) > 0 {
			if err := build(dir, false, out); err != nil {
				return err
			}
		}
		sent = p
		if strings.HasPrefix(sent.Parent, p.Name+"@") {
			sent.Parent = ""
		}
		if _, _, from := projectAbove(dir); strings.Contains(from, "@") && !strings.HasPrefix(from, p.Name+"@") {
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
		for _, path := range append(paths, sources...) {
			data, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("no part.step in %s. Every package has one: export it from your source file, or for an assembly run gabe build", dir)
			} else if err != nil {
				return err
			}
			contents[filepath.Base(path)] = data
		}
	}
	sent.Version, sent.Folder = 0, ""
	var files []fileInfo
	for name, data := range contents {
		if len(data) > maxFile {
			return fmt.Errorf("%s is larger than %d MB", name, maxFile>>20)
		}
		files = append(files, fileInfo{name, int64(len(data)), sum(data)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })

	asked, err := json.Marshal(map[string]any{"manifest": json.RawMessage(sent.encode()), "files": files, "check": check, "base": p.Version})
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

	if readme {
		fmt.Fprintln(out, "Only README.md changed: the shape and the parts are those of the version before.")
	}
	p.Version, p.Parent = done.Manifest.Version, done.Manifest.Parent
	return p.write(dir)
}

// upToDate refuses a publish made without seeing what the team has published:
// a newer version of this package, or a changed README on a project it is a
// part of. That README is fetched and its changes shown, so the same change
// refuses only once.
func upToDate(c *client, dir string, p project) error {
	found, changes, err := c.newer(p.Name, p.Version)
	if err != nil {
		return err
	}
	switch latest := found.Manifest.Version; {
	case latest > p.Version && p.Version == 0:
		return fmt.Errorf("%s already exists, at version %d%s. To carry it on, start from it: gabe pull %s", p.Name, latest, by(found), p.Name)
	case latest > p.Version:
		return fmt.Errorf("%s is at version %d%s, and this folder started from version %d.\n%sTake in what changed, set version to %d in %s, and publish again",
			p.Name, latest, by(found), p.Version, changesText(changes), latest, projectFile)
	}
	var said strings.Builder
	roots := projectsAbove(dir)
	for i := len(roots) - 1; i >= 0; i-- {
		above, _, _ := readProject(roots[i])
		if above.Name == "" || above.Version == 0 {
			continue
		}
		if _, changes, err := c.newer(above.Name, above.Version); err != nil {
			return err
		} else if len(changes) == 0 {
			continue
		}
		if _, err := refresh(c, roots[i], false, &said); err != nil {
			return err
		}
	}
	if said.Len() > 0 {
		return fmt.Errorf("not published, because the agreement this part belongs to has changed.\n%sThe copies above this folder are up to date now. Check this part against what changed, and publish again", said.String())
	}
	return nil
}

func projectName(dir string) string {
	p, _, _ := readProject(dir)
	return p.Name
}

// projectsAbove lists the folders of every project a folder is a part of,
// nearest first.
func projectsAbove(dir string) (roots []string) {
	for {
		root, _, part := projectAbove(dir)
		if part == "" {
			return roots
		}
		roots = append(roots, root)
		dir = root
	}
}
