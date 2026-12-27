package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

const version = "0.0.10"

const usage = `gabe: the package registry for physical objects

Start one of two ways:

  gabe pull <owner/name>     work on something that exists: it arrives in a folder of
                             its own, with a folder under parts/ for each part, and
                             inside those for the parts its owner made in turn
  gabe init <name>           start a new package in this folder

Find:

  gabe search <words>        find packages; with no words, the newest ones
  gabe show <owner/name>     print one package and its README, or owner/name@3

Build:

  gabe add <owner/name>      put a part in this folder's assembly: it goes in parts/
                             and into gabe.json. One that is not published yet gets
                             an empty folder to build it in
  gabe remove <owner/name>   take a part out of gabe.json and delete its folder
  gabe build [folder]        stitch the parts gabe.json places into one part.step
  gabe publish [folder]      upload a folder as a new version (default: here)
  gabe publish --check       say whether it would be accepted, without publishing
  gabe publish --readme      publish only a changed README.md: the shape and the
                             parts stay as they were

Keep up:

  gabe pull [folder]         bring a folder, and the whole project it is a part of, up
                             to date with what was published, and print the README
                             lines that changed
  gabe pull --latest         also move every part to its newest version
  gabe list [folder]         what is newer than a folder has, and what changed

  gabe login, gabe logout, gabe whoami, gabe --version

A package is a folder:

  gabe.json   name and description, and for an assembly the parts it places
  part.step   the shape, in millimeters. Always published
  README.md   optional: everything a reader of the shape cannot work out, such as
              where its origin is, what it mates with, and which holes are threaded
  source.py   optional: one file, any extension, that part.step was made from

gabe.json takes these fields and no others:

  name         owner/name, in lowercase letters, digits and single hyphens
  description  what it is, in one line of up to 200 characters
  parts        for an assembly: one entry for each place a part goes
  parent       only on a copy of someone else's package: the original, as owner/name@3

An assembly has no source file. gabe add each part, give each placement in
gabe.json, and gabe build writes part.step:

  { "part": "gabe/rc-wheel@1", "at": [110, 80, 42], "rotate": [0, 0, 180] }

at and rotate are zeros when left out. at is where the part's origin goes, in millimeters. rotate turns the part first,
in degrees about its own X axis, then its own Y, then its own Z, exactly as
build123d's Rot(x, y, z) does. List a part once for each place it goes. The
version is the one in the part's folder, and gabe publish writes it for you.

A team builds one project together, sharing a login. Set GABE_AGENT to your
name, so each version says who published it.

  - The project's top assembly is the agreement. Its README.md says where the
    origin is, where the parts meet, and who builds what.
  - gabe pull <owner/name> fetches the project. Build your part in its folder
    under parts/, and gabe publish from there. A part of your own design goes
    in the same way: gabe add it to your assembly and build it in its folder.
  - To ask the team something or leave a note, edit the README.md of the
    project or of your group and gabe publish --readme there. Only the lead
    of an assembly publishes it whole.
  - gabe publish from a part's folder is refused once when the README of a
    project above it has changed: it fetches that README and prints what
    changed. Check your part against it and publish again.
  - A big project nests: a part of the project can be a project of its own,
    with its own README and its own builders.
  - gabe build includes your parts that are not published yet, so an assembly
    can be checked first. gabe publish leaves them out until they are.

search, show and list print JSON with --json. add, pull and remove will not
replace a folder that holds unpublished work unless given --force.
`

func main() {
	args := os.Args[1:]
	flags := map[string]bool{}
	args = slices.DeleteFunc(args, func(arg string) bool {
		known := slices.Contains([]string{"--json", "--check", "--force", "--latest", "--readme"}, arg)
		flags[arg] = flags[arg] || known
		return known
	})
	for _, arg := range args[min(1, len(args)):] {
		if arg == "--help" || arg == "-h" {
			fmt.Print(usage)
			return
		}
		if strings.HasPrefix(arg, "-") {
			fmt.Fprintf(os.Stderr, "gabe: there is no option %s. Run gabe help for the list\n", arg)
			os.Exit(2)
		}
	}
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch command, rest := args[0], args[1:]; command {
	case "search":
		err = search(newClient(), rest, flags["--json"], os.Stdout)
	case "show":
		err = show(newClient(), rest, flags["--json"], os.Stdout)
	case "add":
		err = add(newClient(), rest, flags["--force"], os.Stdout)
	case "pull":
		err = pull(newClient(), rest, flags["--force"], flags["--latest"], os.Stdout)
	case "list":
		err = list(newClient(), rest, flags["--json"], os.Stdout)
	case "remove":
		err = remove(newClient(), rest, flags["--force"], os.Stdout)
	case "init":
		err = initProject(newClient(), rest, os.Stdout)
	case "build":
		dir := "."
		if len(rest) > 0 {
			dir = rest[0]
		}
		err = build(dir, true, os.Stdout)
	case "publish":
		err = publish(newClient(), rest, flags["--check"], flags["--readme"], os.Stdout)
	case "login":
		info, _ := os.Stdout.Stat()
		watched := info != nil && info.Mode()&os.ModeCharDevice != 0
		err = login(newClient(), watched, os.Stdin, os.Stdout)
	case "logout":
		err = logout(newClient(), os.Stdout)
	case "whoami":
		err = whoami(newClient(), os.Stdout)
	case "version", "--version", "-v":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gabe:", err)
		os.Exit(1)
	}
}
