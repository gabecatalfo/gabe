package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchAndShow(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "found %s\n", r.URL.Query().Get("q"))
	})
	mux.HandleFunc("GET /search.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"query":%q}`+"\n", r.URL.Query().Get("q"))
	})
	mux.HandleFunc("GET /gabe/{ref}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("ref") == "missing" {
			http.Error(w, "No package gabe/missing.", http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, "page %s\n", r.PathValue("ref"))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("GABE_URL", server.URL)
	t.Setenv("GABE_TOKEN", "")

	for _, test := range []struct {
		run  func(*bytes.Buffer) error
		want string
	}{
		{func(out *bytes.Buffer) error {
			return search(newClient(), []string{"stepper", "motor & more"}, false, out)
		}, "found stepper motor & more\n"},
		{func(out *bytes.Buffer) error { return search(newClient(), []string{"m3"}, true, out) }, `{"query":"m3"}` + "\n"},
		{func(out *bytes.Buffer) error { return show(newClient(), []string{"gabe/nema17"}, false, out) }, "page nema17\n"},
		{func(out *bytes.Buffer) error { return show(newClient(), []string{"gabe/nema17@2"}, true, out) }, "page nema17@2.json\n"},
	} {
		var out bytes.Buffer
		if err := test.run(&out); err != nil || out.String() != test.want {
			t.Errorf("got %q, %v; want %q", out.String(), err, test.want)
		}
	}

	var out bytes.Buffer
	if err := show(newClient(), []string{"gabe/missing"}, false, &out); err == nil || err.Error() != "No package gabe/missing." {
		t.Errorf("a missing package: %v", err)
	}
	for _, name := range [][]string{nil, {"nema17"}, {"gabe/"}, {"a/b/c"}, {"gabe/nema17@x"}, {"gabe/nema17@"}, {"gabe/nema17", "extra"}} {
		if err := show(newClient(), name, false, &out); err == nil {
			t.Errorf("show %q should fail", name)
		}
	}
	out.Reset()
	if err := search(newClient(), nil, false, &out); err != nil || out.String() != "found \n" {
		t.Errorf("a search with no words should ask for the newest packages: %q, %v", out.String(), err)
	}
}
