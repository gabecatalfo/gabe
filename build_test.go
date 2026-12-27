package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

const tinyStep = `ISO-10303-21;
HEADER;
FILE_SCHEMA(('AUTOMOTIVE_DESIGN'));
ENDSEC;
DATA;
#1 = PRODUCT('a;#9','it''s','',(#2));
#3 = PRODUCT_DEFINITION('design','',#4,#5);
#6 = PRODUCT_DEFINITION_SHAPE('','',#3);
#7 = SHAPE_DEFINITION_REPRESENTATION(#6,#8);
#8 = SHAPE_REPRESENTATION('',(#10,
  #11),#12);
ENDSEC;
END-ISO-10303-21;
`

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		os.MkdirAll(dir+"/"+path[:strings.LastIndex(path, "/")+1], 0o755)
		if err := os.WriteFile(dir+"/"+path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("parts/gabe/wheel/part.step", tinyStep)
	write("parts/gabe/wheel/gabe.json", `{"name": "gabe/wheel", "version": 2}`)
	write("parts/gabe/body/part.step", tinyStep)
	write("parts/gabe/body/gabe.json", `{"name": "gabe/body", "version": 1}`)
	write("/gabe.json", `{"name": "gabe/car", "parts": [
		{"part": "gabe/body@1"},
		{"part": "gabe/wheel@2", "at": [110, 80, 42]},
		{"part": "gabe/wheel@2", "at": [110, -80, 42], "rotate": [0, 0, 180]}]}`)

	var out bytes.Buffer
	if err := build(dir, true, &out); err != nil {
		t.Fatal(err)
	}
	built, _ := os.ReadFile(dir + "/part.step")
	text := string(built)
	for _, want := range []string{
		"PRODUCT('gabe/car','gabe/car'",
		"CARTESIAN_POINT('',(110.,-80.,42.))",
		"DIRECTION('',(-1.,0.,0.))",
		"NEXT_ASSEMBLY_USAGE_OCCURRENCE('3','gabe/wheel@2'",
		"PRODUCT('a;#9','it''s','',(#",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("part.step should contain %s", want)
		}
	}
	if got := strings.Count(text, "PRODUCT('a;#9'"); got != 2 {
		t.Errorf("each package's file belongs in the build once, however often it is placed: wheel and body appear %d times", got)
	}
	again, err := parseStep(text)
	if err != nil || len(again.roots) != 1 {
		t.Errorf("a built assembly should be usable as a part of the next one: %+v, %v", again, err)
	}

	write("/gabe.json", `{"parts": [{"part": "gabe/wheel@3"}]}`)
	if err := build(dir, true, &out); err == nil || !strings.Contains(err.Error(), "version 2 is on disk") {
		t.Errorf("a part on disk at another version: %v", err)
	}
	write("/gabe.json", `{"parts": [{"part": "gabe/missing@1"}]}`)
	if err := build(dir, true, &out); err == nil || !strings.Contains(err.Error(), "Run gabe pull") {
		t.Errorf("a missing part: %v", err)
	}
}
