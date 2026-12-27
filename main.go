package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

const version = "0.0.9"

const usage = `gabe: the package registry for physical objects

  gabe search <words>        find packages
  gabe search                the newest packages, with when each was published
  gabe show <owner/name>     print one package, or owner/name@3 for a version

  gabe add <owner/name>      put a package in this project: it goes in parts/ with the
                             packages it is made of, and into gabe.json. Or owner/name@3
  gabe pull [folder]         fetch the parts a gabe.json lists (default: the one here)
  gabe remove <owner/name>   take a package out of gabe.json and delete its folder
  gabe list                  the parts here, and what is newer, edited or flagged

  gabe init [name]           write a starter gabe.json here, and explain every field in it
  gabe build [folder]        stitch the parts gabe.json places into one part.step
  gabe publish [folder]      upload a folder as a new version (default: here)
  gabe publish --check       say whether it would be accepted, without publishing
  gabe flag <owner/name> <sentence>   tell everyone something about your package,
                             such as "needs a new motor mount" (--clear takes it off)

  gabe login                 sign in, to publish
  gabe logout                end this machine's login
  gabe whoami                print the owner this machine is logged in as
  gabe --version             print this version

search, show and list print JSON with --json. add, pull and remove will not
replace a folder that was edited unless given --force.
`

func main() {
	args := os.Args[1:]
	flags := map[string]bool{}
	args = slices.DeleteFunc(args, func(arg string) bool {
		known := slices.Contains([]string{"--json", "--check", "--force", "--clear"}, arg)
		flags[arg] = flags[arg] || known
		return known
	})
	for _, arg := range args[min(1, len(args)):] {
		if arg == "--help" || arg == "-h" {
			fmt.Print(usage)
			return
		}
		if strings.HasPrefix(arg, "-") && args[0] != "flag" {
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
		err = pull(newClient(), rest, flags["--force"], os.Stdout)
	case "list":
		err = list(newClient(), flags["--json"], os.Stdout)
	case "remove":
		err = remove(newClient(), rest, flags["--force"], os.Stdout)
	case "init":
		err = initProject(newClient(), rest, os.Stdout)
	case "build":
		dir := "."
		if len(rest) > 0 {
			dir = rest[0]
		}
		err = build(dir, os.Stdout)
	case "publish":
		err = publish(newClient(), rest, flags["--check"], os.Stdout)
	case "flag":
		err = flag(newClient(), rest, flags["--clear"], os.Stdout)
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
