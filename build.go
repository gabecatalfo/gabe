package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A stepFile is the data section of one STEP file: its statements in order,
// and the products that nothing else in the file uses as a part.
type stepFile struct {
	schema string
	ids    []int
	body   map[int]string
	last   int
	roots  []stepRoot
}

type stepRoot struct{ definition, shape int }

// build writes part.step for the assembly in dir. It moves no geometry: each
// part's file is copied in whole, and the assembly says where each one sits.
// With draft set, a part that is not published yet is built in from its
// folder, to check an assembly before publishing its parts.
func build(dir string, draft bool, out io.Writer) error {
	p, exists, err := readProject(dir)
	if err != nil {
		return err
	}
	names, versions, err := p.pins()
	if err != nil {
		return err
	}
	if !exists || len(names) == 0 {
		return fmt.Errorf("%s in %s lists no parts, so there is nothing to build. Add one with gabe add", projectFile, dir)
	}
	if p.Name == "" {
		p.Name = "assembly"
	}

	files := map[string]*stepFile{}
	offsets := map[string]int{}
	refs := map[string]string{}
	for _, name := range names {
		local, exists, err := readProject(p.dir(dir, name))
		path := filepath.Join(p.dir(dir, name), "part.step")
		text, readErr := os.ReadFile(path)
		switch {
		case err != nil:
			return err
		case versions[name] == 0 && local.Version == 0 && draft && readErr == nil:
			fmt.Fprintf(out, "Built in %s from its folder. It is not published yet, so gabe publish leaves it out until it is\n", name)
		case versions[name] == 0 && local.Version == 0:
			fmt.Fprintf(out, "Left out %s, which is not published yet\n", name)
			continue
		case !exists || errors.Is(readErr, os.ErrNotExist):
			return fmt.Errorf("%s is not on disk. Run gabe pull", filepath.ToSlash(path))
		case readErr != nil:
			return readErr
		case local.Version < versions[name]:
			return fmt.Errorf("%s lists %s@%d, but version %d is on disk. Run gabe pull", projectFile, name, versions[name], local.Version)
		}
		parsed, err := parseStep(string(text))
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.ToSlash(path), err)
		}
		files[name], refs[name] = parsed, local.ref()
	}
	w := &stepWriter{}
	context := w.add("APPLICATION_CONTEXT('core data for automotive mechanical design processes')")
	w.add("APPLICATION_PROTOCOL_DEFINITION('international standard','automotive_design',2000,#%d)", context)
	product := w.add("PRODUCT(%s,%s,'',(#%d))", stepString(p.Name), stepString(p.Name),
		w.add("PRODUCT_CONTEXT('',#%d,'mechanical')", context))
	definition := w.add("PRODUCT_DEFINITION('design','',#%d,#%d)",
		w.add("PRODUCT_DEFINITION_FORMATION('','',#%d)", product),
		w.add("PRODUCT_DEFINITION_CONTEXT('part definition',#%d,'design')", context))
	w.add("PRODUCT_RELATED_PRODUCT_CATEGORY('part',$,(#%d))", product)
	millimeter := w.add("( LENGTH_UNIT() NAMED_UNIT(*) SI_UNIT(.MILLI.,.METRE.) )")
	units := w.add("( GEOMETRIC_REPRESENTATION_CONTEXT(3) GLOBAL_UNCERTAINTY_ASSIGNED_CONTEXT((#%d)) "+
		"GLOBAL_UNIT_ASSIGNED_CONTEXT((#%d,#%d,#%d)) REPRESENTATION_CONTEXT('Context #1','3D Context with UNIT and UNCERTAINTY') )",
		w.add("UNCERTAINTY_MEASURE_WITH_UNIT(LENGTH_MEASURE(1.E-07),#%d,'distance_accuracy_value','confusion accuracy')", millimeter),
		millimeter,
		w.add("( NAMED_UNIT(*) PLANE_ANGLE_UNIT() SI_UNIT($,.RADIAN.) )"),
		w.add("( NAMED_UNIT(*) SI_UNIT($,.STERADIAN.) SOLID_ANGLE_UNIT() )"))
	origin := w.axis(nil, nil)
	seats := make([]int, len(p.Parts))
	items := []string{fmt.Sprintf("#%d", origin)}
	for i, placed := range p.Parts {
		seats[i] = w.axis(placed.At, placed.Rotate)
		items = append(items, fmt.Sprintf("#%d", seats[i]))
	}
	shape := w.add("SHAPE_REPRESENTATION('',(%s),#%d)", strings.Join(items, ","), units)
	w.add("SHAPE_DEFINITION_REPRESENTATION(#%d,#%d)", w.add("PRODUCT_DEFINITION_SHAPE('','',#%d)", definition), shape)

	names = slices.DeleteFunc(names, func(name string) bool { return files[name] == nil })
	schema := "'AUTOMOTIVE_DESIGN { 1 0 10303 214 1 1 1 1 }'"
	for _, name := range names {
		offsets[name], schema = w.next, files[name].schema
		w.next += files[name].last
	}
	count := 0
	for i, placed := range p.Parts {
		name, _ := placed.pin()
		if files[name] == nil {
			continue
		}
		for _, root := range files[name].roots {
			count++
			moved := w.add("ITEM_DEFINED_TRANSFORMATION('','',#%d,#%d)", origin, seats[i])
			link := w.add("( REPRESENTATION_RELATIONSHIP('','',#%d,#%d) REPRESENTATION_RELATIONSHIP_WITH_TRANSFORMATION(#%d) "+
				"SHAPE_REPRESENTATION_RELATIONSHIP() )", root.shape+offsets[name], shape, moved)
			use := w.add("NEXT_ASSEMBLY_USAGE_OCCURRENCE('%d',%s,'',#%d,#%d,$)", count, stepString(refs[name]),
				definition, root.definition+offsets[name])
			w.add("CONTEXT_DEPENDENT_SHAPE_REPRESENTATION(#%d,#%d)", link,
				w.add("PRODUCT_DEFINITION_SHAPE('Placement','Placement of an item',#%d)", use))
		}
	}

	var text strings.Builder
	fmt.Fprintf(&text, "ISO-10303-21;\nHEADER;\nFILE_DESCRIPTION(('gabe build'),'2;1');\n"+
		"FILE_NAME(%s,'',(''),(''),'gabe %s','gabe','');\nFILE_SCHEMA((%s));\nENDSEC;\nDATA;\n",
		stepString(p.Name), version, schema)
	text.WriteString(w.text.String())
	for _, name := range names {
		for _, id := range files[name].ids {
			fmt.Fprintf(&text, "#%d = %s;\n", id+offsets[name], renumber(files[name].body[id], offsets[name]))
		}
	}
	text.WriteString("ENDSEC;\nEND-ISO-10303-21;\n")
	target := filepath.Join(dir, "part.step")
	if err := os.WriteFile(target, []byte(text.String()), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "Built %s from %d placements of %d packages\n", filepath.ToSlash(target), len(p.Parts), len(names))
	return nil
}

type stepWriter struct {
	text strings.Builder
	next int
}

func (w *stepWriter) add(format string, args ...any) int {
	w.next++
	fmt.Fprintf(&w.text, "#%d = %s;\n", w.next, fmt.Sprintf(format, args...))
	return w.next
}

// axis writes a placement: the part's origin moved to at, after turning it
// rotate degrees about X, then Y, then Z, each about the part's own axes.
func (w *stepWriter) axis(at, rotate []float64) int {
	sin, cos := [3]float64{}, [3]float64{1, 1, 1}
	for i, degrees := range rotate {
		sin[i], cos[i] = math.Sincos(degrees * math.Pi / 180)
	}
	x := []float64{cos[1] * cos[2], cos[0]*sin[2] + sin[0]*sin[1]*cos[2], sin[0]*sin[2] - cos[0]*sin[1]*cos[2]}
	z := []float64{sin[1], -sin[0] * cos[1], cos[0] * cos[1]}
	return w.add("AXIS2_PLACEMENT_3D('',#%d,#%d,#%d)",
		w.add("CARTESIAN_POINT('',(%s))", stepReals(append(at, 0, 0, 0)[:3])),
		w.add("DIRECTION('',(%s))", stepReals(z)),
		w.add("DIRECTION('',(%s))", stepReals(x)))
}

func stepReals(values []float64) string {
	parts := make([]string, len(values))
	for i, value := range values {
		if math.Abs(value) < 1e-12 {
			value = 0
		}
		text := strconv.FormatFloat(value, 'G', 15, 64)
		if mantissa, exponent, found := strings.Cut(text, "E"); found && !strings.Contains(mantissa, ".") {
			text = mantissa + ".E" + exponent
		} else if !found && !strings.Contains(text, ".") {
			text += "."
		}
		parts[i] = text
	}
	return strings.Join(parts, ",")
}

func stepString(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}

// statements splits STEP text at each semicolon that is outside a string.
func statements(text string) []string {
	var found []string
	start, quoted := 0, false
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\'':
			quoted = !quoted
		case text[i] == ';' && !quoted:
			found = append(found, strings.TrimSpace(text[start:i]))
			start = i + 1
		}
	}
	return found
}

// arguments splits an entity's top-level arguments, as in NAME(a,(b,c),'d').
func arguments(body string) []string {
	open := strings.Index(body, "(")
	if open < 0 || !strings.HasSuffix(body, ")") {
		return nil
	}
	body = body[open+1 : len(body)-1]
	var found []string
	start, depth, quoted := 0, 0, false
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] == '\'':
			quoted = !quoted
		case quoted:
		case body[i] == '(':
			depth++
		case body[i] == ')':
			depth--
		case body[i] == ',' && depth == 0:
			found = append(found, strings.TrimSpace(body[start:i]))
			start = i + 1
		}
	}
	return append(found, strings.TrimSpace(body[start:]))
}

func reference(text string) int {
	id, _ := strconv.Atoi(strings.TrimPrefix(text, "#"))
	return id
}

// renumber adds offset to every #id outside a string.
func renumber(body string, offset int) string {
	var moved strings.Builder
	quoted := false
	for i := 0; i < len(body); i++ {
		if body[i] == '\'' {
			quoted = !quoted
		}
		if body[i] != '#' || quoted {
			moved.WriteByte(body[i])
			continue
		}
		end := i + 1
		for end < len(body) && body[end] >= '0' && body[end] <= '9' {
			end++
		}
		id, _ := strconv.Atoi(body[i+1 : end])
		fmt.Fprintf(&moved, "#%d", id+offset)
		i = end - 1
	}
	return moved.String()
}

func parseStep(text string) (*stepFile, error) {
	head, data, found := strings.Cut(text, "DATA;")
	if !found {
		return nil, errors.New("not a STEP file: it has no DATA section")
	}
	file := &stepFile{body: map[int]string{}, schema: "'AUTOMOTIVE_DESIGN { 1 0 10303 214 1 1 1 1 }'"}
	for _, statement := range statements(head) {
		if strings.HasPrefix(statement, "FILE_SCHEMA") {
			file.schema = strings.Trim(strings.TrimPrefix(statement, "FILE_SCHEMA"), "() \n")
		}
	}
	definitions, used := []int{}, map[int]bool{}
	shapeOf, representation := map[int]int{}, map[int]int{}
	for _, statement := range statements(data) {
		name, body, found := strings.Cut(statement, "=")
		if !found || !strings.HasPrefix(name, "#") {
			continue
		}
		id := reference(strings.TrimSpace(name))
		body = strings.Join(strings.Fields(strings.ReplaceAll(body, "\n", " ")), " ")
		file.ids = append(file.ids, id)
		file.body[id] = body
		file.last = max(file.last, id)
		kind, _, _ := strings.Cut(body, "(")
		args := arguments(body)
		switch strings.TrimSpace(kind) {
		case "PRODUCT_DEFINITION":
			definitions = append(definitions, id)
		case "NEXT_ASSEMBLY_USAGE_OCCURRENCE":
			if len(args) > 4 {
				used[reference(args[4])] = true
			}
		case "PRODUCT_DEFINITION_SHAPE":
			if len(args) > 2 {
				shapeOf[reference(args[2])] = id
			}
		case "SHAPE_DEFINITION_REPRESENTATION":
			if len(args) > 1 {
				representation[reference(args[0])] = reference(args[1])
			}
		}
	}
	for _, definition := range definitions {
		if shape := representation[shapeOf[definition]]; !used[definition] && shape != 0 {
			file.roots = append(file.roots, stepRoot{definition, shape})
		}
	}
	if len(file.roots) == 0 {
		return nil, errors.New("no product with a shape was found in it")
	}
	return file, nil
}
