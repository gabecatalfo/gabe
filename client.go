package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type client struct {
	url   string
	http  *http.Client
	token string
}

func newClient() *client {
	server := os.Getenv("GABE_URL")
	if server == "" {
		server = "https://gabe.bot"
	}
	return &client{
		url:   strings.TrimRight(server, "/"),
		http:  &http.Client{Timeout: 30 * time.Second},
		token: savedToken(),
	}
}

// do returns the HTTP status and the body. A status of 400 or above comes
// back as an error carrying the server's words. The token is sent only to
// the registry itself, never to a file link.
func (c *client) do(method, link string, headers map[string]string, body []byte, limit int64) (int, []byte, error) {
	request, err := http.NewRequest(method, link, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	registry := strings.HasPrefix(link, c.url+"/")
	if registry && c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	if agent := os.Getenv("GABE_AGENT"); registry && agent != "" {
		request.Header.Set("Gabe-Agent", agent)
	}
	client := c.http
	if !registry || limit > 1<<20 {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("could not reach %s: %w", request.URL.Host, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit))
	if err != nil {
		return response.StatusCode, nil, err
	}
	if response.StatusCode >= 400 {
		var failed struct{ Error string }
		if json.Unmarshal(data, &failed) != nil || failed.Error == "" {
			failed.Error = strings.TrimSpace(string(data))
		}
		if failed.Error == "" || len(failed.Error) > 2000 || strings.HasPrefix(failed.Error, "<") {
			failed.Error = response.Status
		}
		return response.StatusCode, nil, errors.New(failed.Error)
	}
	return response.StatusCode, data, nil
}

func (c *client) send(method, path string, form url.Values) (int, []byte, error) {
	if form == nil {
		return c.do(method, c.url+path, nil, nil, 1<<20)
	}
	return c.do(method, c.url+path, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, []byte(form.Encode()), 1<<20)
}

func (c *client) call(method, path string, form url.Values, out any) (int, error) {
	status, data, err := c.send(method, path, form)
	if err != nil || out == nil {
		return status, err
	}
	return status, json.Unmarshal(data, out)
}

// read prints a page of the registry as the server wrote it.
func (c *client) read(path, query string, asJSON bool, out io.Writer) error {
	if asJSON {
		path += ".json"
	}
	_, data, err := c.send("GET", path+query, nil)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return err
}

func tokenPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gabe", "token"), nil
}

func savedToken() string {
	if token := os.Getenv("GABE_TOKEN"); token != "" {
		return token
	}
	return fileToken()
}

func fileToken() string {
	path, err := tokenPath()
	if err != nil {
		return ""
	}
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

func saveToken(token string) error {
	path, err := tokenPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(token+"\n"), 0o600)
}
