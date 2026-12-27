package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

func search(c *client, words []string, asJSON bool, out io.Writer) error {
	if len(words) == 0 {
		return errors.New("say what to search for, as in: gabe search turbofan")
	}
	return c.read("/search", "?q="+url.QueryEscape(strings.Join(words, " ")), asJSON, out)
}

func show(c *client, names []string, asJSON bool, out io.Writer) error {
	if len(names) != 1 {
		return errors.New("name one package, as in: gabe show gabe/turbofan")
	}
	path, err := packagePath(names[0])
	if err != nil {
		return err
	}
	if err := c.read(path, "", asJSON, out); err != nil || asJSON {
		return err
	}
	if _, readme, err := c.do("GET", c.url+path+"/README.md", nil, nil, 1<<20); err == nil {
		fmt.Fprintf(out, "\nREADME.md, as its author wrote it:\n\n%s\n", strings.TrimSpace(string(readme)))
	}
	return nil
}

func packagePath(name string) (string, error) {
	owner, part, found := strings.Cut(name, "/")
	if !found || owner == "" || part == "" || strings.Contains(part, "/") {
		return "", errors.New("a package is named owner/name, as in gabe/turbofan")
	}
	if _, version, pinned := strings.Cut(part, "@"); pinned && (version == "" || strings.Trim(version, "0123456789") != "") {
		return "", errors.New("a version is a whole number, as in gabe/turbofan@1")
	}
	return "/" + url.PathEscape(owner) + "/" + url.PathEscape(part), nil
}
