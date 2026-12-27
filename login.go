package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	pollEvery   = 2 * time.Second
	openBrowser = func(link string) {
		switch runtime.GOOS {
		case "darwin":
			exec.Command("open", link).Start()
		case "windows":
			exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
		default:
			exec.Command("xdg-open", link).Start()
		}
	}
)

func (c *client) owner() string {
	var who struct{ Owner string }
	if c.token == "" {
		return ""
	}
	if _, err := c.call("GET", "/whoami.json", nil, &who); err != nil {
		return ""
	}
	return who.Owner
}

// pendingPath holds a login that is waiting for a person, so that a second
// gabe login can finish what the first one started.
func pendingPath() string {
	path, err := tokenPath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(path), "pending")
}

// collect asks once whether the login has been approved.
func collect(c *client, device string, out io.Writer) (done bool, status int, err error) {
	var granted struct{ Token, Owner string }
	status, err = c.call("POST", "/login/token.json", url.Values{"device": {device}}, &granted)
	if err != nil || status != http.StatusOK {
		return false, status, err
	}
	os.Remove(pendingPath())
	if err := saveToken(granted.Token); err != nil {
		return false, status, err
	}
	fmt.Fprintf(out, "Logged in as %s.\n", granted.Owner)
	return true, status, nil
}

// login waits for the approval when a person is watching the terminal.
// Otherwise it prints the link and returns, since an agent often cannot
// show output until the command ends, and a second gabe login finishes.
func login(c *client, wait bool, in io.Reader, out io.Writer) error {
	if owner := c.owner(); owner != "" {
		fmt.Fprintf(out, "Already logged in as %s.\n", owner)
		return nil
	}
	c.token = ""

	var link, device string
	if saved, _ := os.ReadFile(pendingPath()); len(saved) > 0 {
		device, link, _ = strings.Cut(strings.TrimSpace(string(saved)), "\n")
		done, status, err := collect(c, device, out)
		if done || (err != nil && status != http.StatusGone) {
			return err
		}
		if status == http.StatusGone {
			device = ""
		}
	}
	deadline := time.Now().Add(10 * time.Minute)
	if device == "" {
		var asked struct {
			URL, Device string
			Expires     int `json:"expires_in"`
		}
		if _, err := c.call("POST", "/login.json", url.Values{}, &asked); err != nil {
			return err
		}
		link, device = asked.URL, asked.Device
		deadline = time.Now().Add(time.Duration(asked.Expires) * time.Second)
		if path := pendingPath(); path != "" && os.MkdirAll(filepath.Dir(path), 0o700) == nil {
			os.WriteFile(path, []byte(device+"\n"+link+"\n"), 0o600)
		}
	}
	fmt.Fprintf(out, "Approve this login in your browser:\n\n  %s\n\n", link)
	if !wait {
		fmt.Fprintln(out, "Once a person has approved it, run gabe login again.")
		return nil
	}
	openBrowser(link)

	quit := make(chan struct{})
	if in != nil {
		fmt.Fprintln(out, "Waiting for the approval. To quit, type q and press Enter.")
		go func() {
			typed := bufio.NewReader(in)
			for {
				line, err := typed.ReadString('\n')
				if strings.EqualFold(strings.TrimSpace(line), "q") {
					close(quit)
					return
				}
				if err != nil {
					return
				}
			}
		}()
	}
	for time.Now().Before(deadline) {
		select {
		case <-quit:
			os.Remove(pendingPath())
			fmt.Fprintln(out, "Stopped. Nothing was logged in.")
			return nil
		case <-time.After(pollEvery):
		}
		done, status, err := collect(c, device, out)
		if done || status == http.StatusGone {
			return err
		}
	}
	return errors.New("the login was not approved in time. Run gabe login again")
}

// logout ends the saved login only, never a token set in GABE_TOKEN.
func logout(c *client, out io.Writer) error {
	path, err := tokenPath()
	if err != nil {
		return err
	}
	os.Remove(pendingPath())
	c.token = fileToken()
	if c.token == "" {
		fmt.Fprintln(out, "Not logged in.")
		return nil
	}
	_, unreached := c.call("POST", "/logout.json", url.Values{}, nil)
	if err := os.Remove(path); err != nil {
		return err
	}
	if unreached != nil {
		return fmt.Errorf("logged out on this machine, but the token is still live on the server: %w", unreached)
	}
	fmt.Fprintln(out, "Logged out.")
	return nil
}
