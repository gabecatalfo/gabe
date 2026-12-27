package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultFolder = "parts"
	projectFile   = "gabe.json"
	projectFields = "It holds name, description, parts, parent and folder; anything else belongs in README.md"
)

var notNameCharacters = regexp.MustCompile(`[^a-z0-9]+`)

// A placement puts one package into an assembly: where its origin goes, in
// millimeters, after turning it by degrees about X, then Y, then Z.
type placement struct {
	Part   string    `json:"part"`
	At     []float64 `json:"at,omitempty"`
	Rotate []float64 `json:"rotate,omitempty"`
}

// project is gabe.json. Folder is where added packages go, and is the one
// field that stays on this machine.
type project struct {
	Name        string      `json:"name,omitempty"`
	Version     int         `json:"version,omitempty"`
	Description string      `json:"description,omitempty"`
	Parent      string      `json:"parent,omitempty"`
	Folder      string      `json:"folder,omitempty"`
	Parts       []placement `json:"parts,omitempty"`
}

func (p project) folder() string {
	if p.Folder == "" {
		return defaultFolder
	}
	return p.Folder
}

func (p project) ref() string {
	return fmt.Sprintf("%s@%d", p.Name, p.Version)
}

// pin splits a placement's part into its name and version. A part that is
// not published yet has no version, which reads as 0.
func (placed placement) pin() (name string, version int) {
	name, pin, _ := strings.Cut(placed.Part, "@")
	version, _ = strconv.Atoi(pin)
	return name, version
}

// pins lists each package the project places, once, with its version.
func (p project) pins() (names []string, versions map[string]int, err error) {
	versions = map[string]int{}
	for _, placed := range p.Parts {
		name, version := placed.pin()
		if _, err := packagePath(placed.Part); err != nil || strings.HasSuffix(placed.Part, "@0") {
			return nil, nil, fmt.Errorf("%q in %s must look like owner/name@3, or owner/name for a part not published yet", placed.Part, projectFile)
		}
		if placed.At != nil && len(placed.At) != 3 || placed.Rotate != nil && len(placed.Rotate) != 3 {
			return nil, nil, fmt.Errorf("%s in %s: at and rotate are three numbers each", placed.Part, projectFile)
		}
		if seen, listed := versions[name]; listed && seen != version {
			return nil, nil, fmt.Errorf("%s lists %s at versions %d and %d. A project holds one version of a package", projectFile, name, seen, version)
		} else if !listed {
			names = append(names, name)
		}
		versions[name] = version
	}
	return names, versions, nil
}

func (p project) dir(root, name string) string {
	return filepath.Join(root, p.folder(), filepath.FromSlash(name))
}

func parseProject(data []byte) (project, error) {
	var p project
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		problem := strings.TrimPrefix(err.Error(), "json: ")
		if field, found := strings.CutPrefix(problem, "unknown field "); found {
			problem = "it has no field " + field + ". " + projectFields
		}
		return p, fmt.Errorf("%s is not valid: %s", projectFile, problem)
	}
	if !filepath.IsLocal(p.folder()) {
		return p, fmt.Errorf("folder in %s must be a path inside the project, not %q", projectFile, p.Folder)
	}
	return p, nil
}

func readProject(dir string) (p project, exists bool, err error) {
	data, err := os.ReadFile(filepath.Join(dir, projectFile))
	if errors.Is(err, os.ErrNotExist) {
		return p, false, nil
	} else if err != nil {
		return p, false, err
	}
	p, err = parseProject(data)
	return p, true, err
}

// encode writes gabe.json with one placement to a line.
func (p project) encode() []byte {
	text := func(value string) string {
		encoded, _ := json.Marshal(value)
		return string(encoded)
	}
	numbers := func(values []float64) string {
		parts := make([]string, len(values))
		for i, value := range values {
			parts[i] = strconv.FormatFloat(value, 'f', -1, 64)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	var fields []string
	add := func(name, value string) {
		fields = append(fields, fmt.Sprintf("  %q: %s", name, value))
	}
	if p.Name != "" {
		add("name", text(p.Name))
	}
	if p.Version > 0 {
		add("version", strconv.Itoa(p.Version))
	}
	if p.Name != "" || p.Description != "" {
		add("description", text(p.Description))
	}
	if p.Parent != "" {
		add("parent", text(p.Parent))
	}
	if p.Folder != "" {
		add("folder", text(p.Folder))
	}
	if len(p.Parts) > 0 {
		lines := make([]string, len(p.Parts))
		for i, placed := range p.Parts {
			lines[i] = `    { "part": ` + text(placed.Part)
			if placed.At != nil {
				lines[i] += `, "at": ` + numbers(placed.At)
			}
			if placed.Rotate != nil {
				lines[i] += `, "rotate": ` + numbers(placed.Rotate)
			}
			lines[i] += " }"
		}
		add("parts", "[\n"+strings.Join(lines, ",\n")+"\n  ]")
	}
	return []byte("{\n" + strings.Join(fields, ",\n") + "\n}\n")
}

func (p project) write(dir string) error {
	return os.WriteFile(filepath.Join(dir, projectFile), p.encode(), 0o644)
}

func whoami(c *client, out io.Writer) error {
	var who struct{ Owner string }
	if c.token == "" {
		return errors.New("not logged in. Run gabe login")
	}
	if _, err := c.call("GET", "/whoami.json", nil, &who); err != nil {
		return err
	}
	fmt.Fprintln(out, who.Owner)
	return nil
}

func initProject(c *client, names []string, out io.Writer) error {
	p, _, err := readProject(".")
	if err != nil {
		return err
	}
	if p.Name != "" {
		if len(names) > 0 {
			return fmt.Errorf("%s here already names %s", projectFile, p.Name)
		}
		fmt.Fprintf(out, "%s here already names %s, and was left as it is. Fill in its description, put part.step beside it, and gabe publish. gabe help explains every field.\n", projectFile, p.Name)
		return nil
	}
	owner := c.owner()
	if owner == "" {
		owner = "your-name"
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	part, guessed := filepath.Base(here), true
	if len(names) == 1 {
		_, part, _ = strings.Cut(names[0], "/")
		if part == "" {
			part = names[0]
		}
		guessed = false
	} else if len(names) > 1 {
		return errors.New("give one name, as in: gabe init coffee-table")
	}
	part = strings.Trim(notNameCharacters.ReplaceAllString(strings.ToLower(part), "-"), "-")
	if part == "" || part[0] < 'a' {
		part = "part"
	}
	p.Name = owner + "/" + part
	if err := p.write("."); err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote %s for %s.", projectFile, p.Name)
	if guessed {
		fmt.Fprintf(out, " The name comes from this folder; edit it, or next time: gabe init coffee-table")
	}
	fmt.Fprintln(out, "\nFill in its description, put part.step beside it, and gabe publish. gabe help explains every field.")
	return nil
}

// record is what the registry says about one version of a package.
type record struct {
	Manifest project
	Latest   int
	By       string
	PartOf   []string `json:"part_of"`
	Files    []fileInfo
}

func (c *client) record(ref string) (record, error) {
	var found record
	path, err := packagePath(ref)
	if err != nil {
		return found, err
	}
	_, err = c.call("GET", path+".json", nil, &found)
	return found, err
}

// edited reports whether a package folder differs from what was published.
func edited(dir string, published record) bool {
	local, exists, err := readProject(dir)
	local.Folder = ""
	if err != nil || !exists || !bytes.Equal(local.encode(), published.Manifest.encode()) {
		return true
	}
	for _, f := range published.Files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name))
		if err != nil || sum(data) != f.SHA256 {
			return true
		}
	}
	return false
}

// latest is the newest version of a package, when it has been published.
func (c *client) latest(name string) (found record, exists bool, err error) {
	path, err := packagePath(name)
	if err != nil {
		return found, false, err
	}
	status, err := c.call("GET", path+".json", nil, &found)
	if status == http.StatusNotFound {
		return found, false, nil
	}
	return found, err == nil, err
}

func (c *client) readme(ref string) []byte {
	path, err := packagePath(ref)
	if err != nil {
		return nil
	}
	_, data, _ := c.do("GET", c.url+path+"/README.md", nil, nil, 1<<20)
	return data
}

// newer finds what was published after one version of a package: the newest
// record, and how its README differs from the one that version had.
func (c *client) newer(name string, have int) (found record, changes []string, err error) {
	found, exists, err := c.latest(name)
	if err != nil || !exists || found.Manifest.Version <= have {
		return found, nil, err
	}
	var old []byte
	if have > 0 {
		old = c.readme(fmt.Sprintf("%s@%d", name, have))
	}
	return found, readmeChanges(old, c.readme(found.Manifest.ref())), nil
}

const maxChanges = 200

// readmeChanges lists, in the order of the document, the lines that differ
// between two READMEs: "-" for one that is gone and "+" for one that is new.
func readmeChanges(old, new []byte) []string {
	lines := func(text []byte) (kept []string) {
		for _, line := range strings.Split(string(text), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				kept = append(kept, line)
			}
		}
		return kept
	}
	a, b := lines(old), lines(new)
	if len(a)*len(b) > 4<<20 {
		return []string{"README.md was rewritten; gabe show prints it"}
	}
	shared := make([][]int, len(a)+1)
	for i := range shared {
		shared[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				shared[i][j] = shared[i+1][j+1] + 1
			} else {
				shared[i][j] = max(shared[i+1][j], shared[i][j+1])
			}
		}
	}
	var changes []string
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && shared[i+1][j] >= shared[i][j+1]:
			changes = append(changes, "- "+a[i])
			i++
		default:
			changes = append(changes, "+ "+b[j])
			j++
		}
	}
	if len(changes) > maxChanges {
		changes = append(changes[:maxChanges], fmt.Sprintf("and %d more lines; gabe show prints the whole README", len(changes)-maxChanges))
	}
	return changes
}

func changesText(changes []string) string {
	if len(changes) == 0 {
		return ""
	}
	return "  README.md changed:\n    " + strings.Join(changes, "\n    ") + "\n"
}

func by(found record) string {
	if found.By == "" {
		return ""
	}
	return " by " + found.By
}

type listed struct {
	Name    string   `json:"name"`
	Version int      `json:"version,omitempty"`
	Placed  int      `json:"placed,omitempty"`
	OnDisk  int      `json:"on_disk,omitempty"`
	Latest  int      `json:"latest,omitempty"`
	By      string   `json:"by,omitempty"`
	Edited  bool     `json:"edited,omitempty"`
	Missing bool     `json:"missing,omitempty"`
	Changes []string `json:"readme_changes,omitempty"`
	Problem string   `json:"problem,omitempty"`
}

// list shows where this folder stands: its own package and the project above
// it when either has moved on, then each part it places.
// maxListed is how many changed README lines gabe list prints for a part.
// The agreement above a folder prints whole; a neighbor's README is a glance.
const maxListed = 8

func list(c *client, dirs []string, asJSON bool, out io.Writer) error {
	dir := "."
	if len(dirs) == 1 {
		dir = dirs[0]
	} else if len(dirs) > 1 {
		return errors.New("name one folder, as in: gabe list parts/gabe/rc-wheel")
	}
	p, exists, err := readProject(dir)
	if err == nil && !exists && len(dirs) == 1 {
		err = fmt.Errorf("no %s in %s", projectFile, dir)
	}
	if err != nil {
		return err
	}
	names, versions, err := p.pins()
	if err != nil {
		return err
	}
	behind := []listed{}
	lag := func(name string, have int) {
		if found, changes, err := c.newer(name, have); err == nil && found.Manifest.Version > have && have > 0 {
			behind = append(behind, listed{Name: name, Version: have, Latest: found.Manifest.Version, By: found.By, Changes: changes})
		}
	}
	above := projectsAbove(dir)
	for i := len(above) - 1; i >= 0; i-- {
		if project, _, _ := readProject(above[i]); project.Name != "" {
			lag(project.Name, project.Version)
		}
	}
	if p.Name != "" {
		lag(p.Name, p.Version)
	}
	rows := []listed{}
	for _, name := range names {
		row := listed{Name: name, Version: versions[name]}
		for _, placed := range p.Parts {
			if placedName, _ := placed.pin(); placedName == name {
				row.Placed++
			}
		}
		local, exists, err := readProject(p.dir(dir, name))
		row.Missing = !exists && err == nil
		row.OnDisk = local.Version
		have := max(row.Version, row.OnDisk)
		found, published, err := c.latest(name)
		switch {
		case err != nil:
			row.Problem = err.Error()
		case published:
			row.Latest = found.Manifest.Version
			if row.Latest > have {
				row.By = found.By
				if have > 0 {
					_, row.Changes, _ = c.newer(name, have)
				}
			}
			if exists && local.Version > 0 {
				if at, err := c.record(local.ref()); err == nil {
					row.Edited = edited(p.dir(dir, name), at)
				}
			}
		}
		rows = append(rows, row)
	}
	if asJSON {
		return json.NewEncoder(out).Encode(map[string]any{"folder": p.folder(), "behind": behind, "parts": rows})
	}
	for _, row := range behind {
		who := ""
		if row.By != "" {
			who = " by " + row.By
		}
		fmt.Fprintf(out, "%s is now at version %d%s, and the copy here is version %d. Run gabe pull\n%s", row.Name, row.Latest, who, row.Version, changesText(row.Changes))
	}
	if len(rows) == 0 && len(behind) == 0 {
		fmt.Fprintln(out, "No packages have been added here. Add one with: gabe add gabe/turbofan")
		return nil
	}
	label := func(row listed) string {
		if row.Version == 0 {
			return row.Name
		}
		return fmt.Sprintf("%s@%d", row.Name, row.Version)
	}
	width := 0
	for _, row := range rows {
		width = max(width, len(label(row)))
	}
	for _, row := range rows {
		var notes []string
		who := ""
		if row.By != "" {
			who = " by " + row.By
		}
		if row.Placed > 1 {
			notes = append(notes, fmt.Sprintf("placed %d times", row.Placed))
		}
		switch {
		case row.Version == 0 && row.Latest == 0 && row.Problem == "":
			notes = append(notes, "not published yet")
		case row.Version == 0 && row.Latest > row.OnDisk:
			notes = append(notes, fmt.Sprintf("published: @%d%s, run gabe pull", row.Latest, who))
		case row.Version == 0:
			notes = append(notes, fmt.Sprintf("on disk: @%d", row.OnDisk))
		case row.Latest > max(row.Version, row.OnDisk):
			notes = append(notes, fmt.Sprintf("newer: @%d%s, gabe pull --latest takes it", row.Latest, who))
		}
		switch {
		case row.Version == 0:
		case row.Missing:
			notes = append(notes, "not on disk: run gabe pull")
		case row.OnDisk < row.Version:
			notes = append(notes, fmt.Sprintf("on disk: @%d, run gabe pull", row.OnDisk))
		case row.OnDisk > row.Version:
			notes = append(notes, fmt.Sprintf("on disk: @%d, which the next gabe publish records", row.OnDisk))
		}
		if row.Edited {
			notes = append(notes, "edited")
		}
		if row.Problem != "" {
			notes = append(notes, "could not check: "+row.Problem)
		}
		line := fmt.Sprintf("%-*s  %s", width, label(row), strings.Join(notes, ", "))
		if shown := row.Changes; len(shown) > maxListed {
			row.Changes = append(shown[:maxListed:maxListed], fmt.Sprintf("and %d more lines; gabe show %s prints its README", len(shown)-maxListed, row.Name))
		}
		fmt.Fprintf(out, "%s\n%s", strings.TrimRight(line, " "), changesText(row.Changes))
	}
	return nil
}

// replaceable refuses to overwrite a package folder that holds someone's work.
func replaceable(c *client, dir string, force bool) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) || force {
		return nil
	}
	local, exists, err := readProject(dir)
	if entries, _ := os.ReadDir(dir); err == nil && exists && local.Version == 0 && len(entries) == 1 {
		return nil
	}
	if err != nil || !exists || local.Name == "" || local.Version == 0 {
		return fmt.Errorf("%s holds work that is not published. Move it, or use --force to replace it", dir)
	}
	published, err := c.record(local.ref())
	if err != nil {
		return fmt.Errorf("could not check %s for edits: %w. Use --force to replace it anyway", dir, err)
	}
	if edited(dir, published) {
		return fmt.Errorf("%s has been edited since it was added. Move it, or use --force to replace it", dir)
	}
	return nil
}

func remove(c *client, names []string, force bool, out io.Writer) error {
	if len(names) != 1 {
		return errors.New("name one package, as in: gabe remove gabe/turbofan")
	}
	name, _, _ := strings.Cut(names[0], "@")
	p, _, err := readProject(".")
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(slices.Clone(p.Parts), func(placed placement) bool {
		placedName, _ := placed.pin()
		return placedName == name
	})
	dir := p.dir(".", name)
	if _, err := os.Stat(dir); len(kept) == len(p.Parts) && err != nil {
		return fmt.Errorf("%s is not in %s. gabe list shows what is", name, projectFile)
	}
	if err := replaceable(c, dir, force); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	os.Remove(filepath.Dir(dir))
	p.Parts = kept
	if err := p.write("."); err != nil {
		return err
	}
	fmt.Fprintf(out, "Removed %s\n", name)
	return nil
}
