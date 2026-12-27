package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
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
	projectFields = "It holds name, description, parts, parent, changed and folder; anything else belongs in README.md"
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
	Changed     string      `json:"changed,omitempty"`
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

// pins lists each package the project places, once, with its version.
func (p project) pins() (names []string, versions map[string]int, err error) {
	versions = map[string]int{}
	for _, placed := range p.Parts {
		name, pin, found := strings.Cut(placed.Part, "@")
		version, _ := strconv.Atoi(pin)
		if _, err := packagePath(placed.Part); err != nil || !found || version < 1 {
			return nil, nil, fmt.Errorf("%q in %s must look like owner/name@3", placed.Part, projectFile)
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
	if p.Changed != "" {
		add("changed", text(p.Changed))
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
		return fmt.Errorf("%s here already names %s", projectFile, p.Name)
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
	fmt.Fprint(out, `

A package is this folder:

  gabe.json   name and description, and for an assembly the parts it places
  part.step   the shape, in millimeters. Always published
  README.md   optional: everything a reader of the shape cannot work out, such as
              where its origin is, what it mates with, and which holes are threaded
  source.py   optional: one file, any extension, that part.step was made from

gabe.json takes these fields and no others:

  name         owner/name, in lowercase letters, digits and single hyphens
  description  what it is, in one line of up to 200 characters
  parts        for an assembly: one entry for each place a part goes
  changed      optional: what changed from the version before, up to 200 characters
  parent       only on a copy of someone else's package: the original, as owner/name@3

For an assembly, skip the source file. Add each part with gabe add, give its
placement in gabe.json, and gabe build writes part.step:

  { "part": "gabe/rc-wheel@1", "at": [110, 80, 42], "rotate": [0, 0, 180] }

at is where the part's origin goes, in millimeters. rotate turns the part first,
in degrees about its own X axis, then its own Y, then its own Z, exactly as
build123d's Rot(x, y, z) does. Parts must be published before they can be placed.

gabe publish --check lists everything that would stop it, without publishing.
`)
	return nil
}

// record is what the registry says about one version of a package.
type record struct {
	Manifest project
	Latest   int
	Flag     string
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

type listed struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	Placed  int    `json:"placed"`
	OnDisk  int    `json:"on_disk,omitempty"`
	Latest  int    `json:"latest,omitempty"`
	Edited  bool   `json:"edited"`
	Missing bool   `json:"missing"`
	Flag    string `json:"flag,omitempty"`
	Problem string `json:"problem,omitempty"`
}

func list(c *client, asJSON bool, out io.Writer) error {
	p, _, err := readProject(".")
	if err != nil {
		return err
	}
	names, versions, err := p.pins()
	if err != nil {
		return err
	}
	rows := []listed{}
	for _, name := range names {
		row := listed{Name: name, Version: versions[name]}
		for _, placed := range p.Parts {
			if strings.HasPrefix(placed.Part, name+"@") {
				row.Placed++
			}
		}
		local, exists, err := readProject(p.dir(".", name))
		row.Missing = !exists && err == nil
		row.OnDisk = local.Version
		if found, err := c.record(fmt.Sprintf("%s@%d", name, max(local.Version, 1))); err != nil {
			row.Problem = err.Error()
		} else {
			row.Latest, row.Flag = found.Latest, found.Flag
			row.Edited = exists && edited(p.dir(".", name), found)
		}
		rows = append(rows, row)
	}
	if asJSON {
		return json.NewEncoder(out).Encode(map[string]any{"folder": p.folder(), "parts": rows})
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "No packages have been added here. Add one with: gabe add gabe/turbofan")
		return nil
	}
	width := 0
	for _, row := range rows {
		width = max(width, len(fmt.Sprintf("%s@%d", row.Name, row.Version)))
	}
	for _, row := range rows {
		var notes []string
		if row.Placed > 1 {
			notes = append(notes, fmt.Sprintf("placed %d times", row.Placed))
		}
		if row.Latest > row.Version {
			notes = append(notes, fmt.Sprintf("newer: @%d", row.Latest))
		}
		switch {
		case row.Missing:
			notes = append(notes, "not on disk: run gabe pull")
		case row.OnDisk != row.Version:
			notes = append(notes, fmt.Sprintf("on disk: @%d, run gabe pull", row.OnDisk))
		case row.Edited:
			notes = append(notes, "edited")
		}
		if row.Flag != "" {
			notes = append(notes, "flag: "+row.Flag)
		}
		if row.Problem != "" {
			notes = append(notes, "could not check: "+row.Problem)
		}
		line := fmt.Sprintf("%-*s  %s", width, fmt.Sprintf("%s@%d", row.Name, row.Version), strings.Join(notes, ", "))
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
	return nil
}

// replaceable refuses to overwrite a package folder that holds someone's work.
func replaceable(c *client, dir string, force bool) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) || force {
		return nil
	}
	local, exists, err := readProject(dir)
	if err != nil || !exists || local.Name == "" || local.Version == 0 {
		return fmt.Errorf("%s was not put there by gabe. Move it, or use --force to replace it", dir)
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
		return strings.HasPrefix(placed.Part, name+"@")
	})
	if len(kept) == len(p.Parts) {
		return fmt.Errorf("%s is not in %s. gabe list shows what is", name, projectFile)
	}
	dir := p.dir(".", name)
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

func flag(c *client, words []string, clear bool, out io.Writer) error {
	const example = "gabe flag gianna/coffee-table needs a wider base"
	if len(words) == 0 {
		return errors.New("name a package and say what others should know, as in: " + example)
	}
	path, err := packagePath(words[0])
	if err != nil {
		return err
	}
	note := strings.Join(words[1:], " ")
	switch {
	case strings.Contains(words[0], "@"):
		return errors.New("a flag is for the whole package, so leave the version off")
	case clear && note != "":
		return errors.New("--clear takes no sentence")
	case !clear && note == "":
		return errors.New("say it in a sentence, as in: " + example + ". To take the flag off: --clear")
	case c.token == "":
		return errors.New("not logged in. Run gabe login")
	}
	if _, err := c.call("POST", path+"/flag.json", url.Values{"note": {note}}, nil); err != nil {
		return err
	}
	if clear {
		fmt.Fprintf(out, "%s has no flag now.\n", words[0])
	} else {
		fmt.Fprintf(out, "%s is flagged: %s\n", words[0], note)
	}
	return nil
}
