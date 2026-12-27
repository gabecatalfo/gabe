package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var notNameCharacters = regexp.MustCompile(`[^a-z0-9]+`)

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

func initManifest(c *client, out io.Writer) error {
	if _, err := os.Stat("manifest.json"); err == nil {
		return errors.New("manifest.json already exists here")
	}
	owner := c.owner()
	if owner == "" {
		owner = "your-name"
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	part := strings.Trim(notNameCharacters.ReplaceAllString(strings.ToLower(filepath.Base(here)), "-"), "-")
	if part == "" || part[0] < 'a' {
		part = "part"
	}
	name := owner + "/" + part
	manifest := fmt.Sprintf(`{
  "name": %q,
  "description": "",
  "kind": "made",
  "units": "mm",
  "source": "",
  "interfaces": []
}
`, name)
	if err := os.WriteFile("manifest.json", []byte(manifest), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, `Wrote manifest.json for %s. Fill in:

  description  what the part is, in one line of up to 200 characters
  kind         "made" for your own design, "bought" for a model of something sold
  units        mm, cm, m or in
  source       what the source file is written in, such as build123d
  interfaces   optional: how it joins other parts, as {"name": "motor", "type": "nema17-face"}

Put part.step and one source file, such as source.py, beside it.
Then gabe publish --check says whether it is ready, without publishing.
`, name)
	return nil
}

type listed struct {
	Name     string `json:"name"`
	Version  int    `json:"version"`
	Latest   int    `json:"latest,omitempty"`
	Edited   bool   `json:"edited"`
	Missing  bool   `json:"missing"`
	Outdated string `json:"outdated,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

func list(c *client, asJSON bool, out io.Writer) error {
	log, err := readPulled(".")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(log.Parts))
	for name := range log.Parts {
		names = append(names, name)
	}
	sort.Strings(names)

	rows := []listed{}
	for _, name := range names {
		row := listed{Name: name, Version: log.Parts[name].Version}
		hash, err := folderHash(filepath.Join(log.Folder, filepath.FromSlash(name)))
		row.Missing = err != nil
		row.Edited = err == nil && hash != log.Parts[name].SHA256
		var found struct {
			Latest   int
			Outdated string
		}
		if path, err := packagePath(name); err != nil {
			row.Problem = err.Error()
		} else if _, err := c.call("GET", path+".json", nil, &found); err != nil {
			row.Problem = err.Error()
		}
		row.Latest, row.Outdated = found.Latest, found.Outdated
		rows = append(rows, row)
	}
	if asJSON {
		return json.NewEncoder(out).Encode(map[string]any{"folder": log.Folder, "parts": rows})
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
		if row.Latest > row.Version {
			notes = append(notes, fmt.Sprintf("newer: @%d", row.Latest))
		}
		if row.Edited {
			notes = append(notes, "edited")
		}
		if row.Missing {
			notes = append(notes, "folder missing")
		}
		if row.Outdated != "" {
			notes = append(notes, "outdated: "+row.Outdated)
		}
		if row.Problem != "" {
			notes = append(notes, "could not check: "+row.Problem)
		}
		line := fmt.Sprintf("%-*s  %s", width, fmt.Sprintf("%s@%d", row.Name, row.Version), strings.Join(notes, ", "))
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
	return nil
}

func remove(names []string, force bool, out io.Writer) error {
	if len(names) != 1 {
		return errors.New("name one package, as in: gabe remove gabe/turbofan")
	}
	name, _, _ := strings.Cut(names[0], "@")
	log, err := readPulled(".")
	if err != nil {
		return err
	}
	part, added := log.Parts[name]
	if !added {
		return fmt.Errorf("%s was not added here. gabe list shows what was", name)
	}
	dir := filepath.Join(log.Folder, filepath.FromSlash(name))
	if hash, err := folderHash(dir); err == nil && hash != part.SHA256 && !force {
		return fmt.Errorf("%s has been edited since it was added. To delete it anyway: gabe remove %s --force", dir, name)
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	os.Remove(filepath.Dir(dir))
	delete(log.Parts, name)
	if err := writePulled(log); err != nil {
		return err
	}
	fmt.Fprintf(out, "Removed %s\n", name)
	return nil
}

func outdated(c *client, words []string, undo bool, out io.Writer) error {
	if len(words) == 0 {
		return errors.New("name a package and say why, as in: gabe outdated gianna/coffee-table Use gianna/side-table instead")
	}
	path, err := packagePath(words[0])
	if err != nil {
		return err
	}
	note := strings.Join(words[1:], " ")
	switch {
	case strings.Contains(words[0], "@"):
		return errors.New("the label is for the whole package, so leave the version off")
	case undo && note != "":
		return errors.New("--undo takes no note")
	case !undo && note == "":
		return errors.New("say why in a few words, as in: gabe outdated gianna/coffee-table Use gianna/side-table instead. To take the label off: --undo")
	case c.token == "":
		return errors.New("not logged in. Run gabe login")
	}
	if _, err := c.call("POST", path+"/outdated.json", url.Values{"note": {note}}, nil); err != nil {
		return err
	}
	if undo {
		fmt.Fprintf(out, "%s is no longer labeled outdated.\n", words[0])
	} else {
		fmt.Fprintf(out, "%s is now labeled outdated.\n", words[0])
	}
	return nil
}
