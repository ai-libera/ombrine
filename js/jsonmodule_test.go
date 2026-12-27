package js

import (
	"strings"
	"testing"
)

// jsonMapHost is mapHost with JSON modules; loadedJSON records their
// fetches apart.
type jsonMapHost struct {
	*mapHost
	jsonFiles  map[string]string
	loadedJSON []string
}

func (h *jsonMapHost) LoadJSONModule(url string) (string, error) {
	h.loadedJSON = append(h.loadedJSON, url)
	src, ok := h.jsonFiles[url]
	if !ok {
		return "", errNoJSON
	}
	return src, nil
}

func (h *jsonMapHost) PrefetchJSONModule(string, func()) bool { return false }

type jsonTestError string

func (e jsonTestError) Error() string { return string(e) }

const errNoJSON = jsonTestError("404")

func newJSONRT(files, jsonFiles map[string]string) (*Runtime, *jsonMapHost, *strings.Builder) {
	rt, mh, out := newModuleRT(files)
	h := &jsonMapHost{mapHost: mh, jsonFiles: jsonFiles}
	rt.SetModuleHost(h)
	return rt, h, out
}

func TestJSONModule(t *testing.T) {
	rt, h, out := newJSONRT(map[string]string{
		"/re.js": `export * from "./a.json" with {type: "json"}; export {default as a} from "./a.json" with {"type": "json"};`,
	}, map[string]string{
		"/a.json": `{"n": [1, 2], "__proto__": {"x": 1}}`,
	})
	_, err := rt.RunModule("/main.js", `
		import a from "./a.json" with {type: "json"};
		import * as ns from "./a.json" with { type: "json" };
		import * as re from "./re.js";
		log(Object.keys(ns).join(), Object.keys(re).join(), re.a === a);
		log(Object.keys(a).join(), Object.getPrototypeOf(a) === Object.prototype, a.__proto__.x, a.x);
		a.n.push(3);
		import("./a.json", {with: {type: "json"}}).then(m => log(m.default === a, m.default.n.join()));
	`)
	if err != nil {
		t.Fatal(err)
	}
	rt.RunJobs()
	want := "default a true\nn,__proto__ true 1 undefined\ntrue 1,2,3\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
	if len(h.loadedJSON) != 1 {
		t.Errorf("JSON loads: %v", h.loadedJSON)
	}
}

// One URL imported as JSON and as JavaScript is two modules.
func TestJSONModuleKeyedByType(t *testing.T) {
	rt, h, out := newJSONRT(map[string]string{
		"/x": `export default "js";`,
	}, map[string]string{
		"/x": `"json"`,
	})
	_, err := rt.RunModule("/main.js", `
		import a from "./x" with {type: "json"};
		import b from "./x";
		log(a, b);
		Promise.all([import("./x"), import("./x", {with: {type: "json"}})]).then(m => log(m[0].default, m[1].default));
	`)
	if err != nil {
		t.Fatal(err)
	}
	rt.RunJobs()
	if want := "json js\njs json\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
	if len(h.loads) != 1 || len(h.loadedJSON) != 1 {
		t.Errorf("loads %v, JSON loads %v", h.loads, h.loadedJSON)
	}
}

// Static imports that must fail do so before any code runs.
func TestJSONModuleStaticErrors(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"parse error", `import a from "./bad.json" with {type: "json"};`, "SyntaxError"},
		{"trailing comma", `import a from "./comma.json" with {type: "json"};`, "SyntaxError"},
		{"code is not run", `import a from "./code.json" with {type: "json"};`, "SyntaxError"},
		{"named import", `import {n} from "./a.json" with {type: "json"};`, "SyntaxError"},
		{"unknown attribute", `import "./side.js"; import a from "./a.json" with {type: "json", x: "y"};`, "SyntaxError"},
		{"unknown attribute alone", `import "./side.js" with {lazy: "1"};`, "SyntaxError"},
		{"duplicate attribute", `import a from "./a.json" with {type: "json", "type": "json"};`, "SyntaxError"},
		{"unknown type", `import "./side.js"; import a from "./a.json" with {type: "yaml"};`, "TypeError"},
		{"css type", `import a from "./a.json" with {type: "css"};`, "TypeError"},
		{"empty type", `import a from "./a.json" with {type: ""};`, "TypeError"},
		{"javascript type", `import "./side.js" with {type: "javascript-or-wasm"};`, "TypeError"},
		{"nested", `import "./deep.js";`, "TypeError"},
		{"too deep", `import a from "./deep.json" with {type: "json"};`, "RangeError"},
		{"missing", `import a from "./no.json" with {type: "json"};`, "TypeError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, h, out := newJSONRT(map[string]string{
				"/side.js": `log("ran");`,
				"/deep.js": `import "./a.json" with {type: "nope"};`,
			}, map[string]string{
				"/a.json":     `{"n": 1}`,
				"/bad.json":   `{`,
				"/comma.json": `[1,]`,
				"/code.json":  `log("ran")`,
				"/deep.json":  strings.Repeat("[", 100000) + strings.Repeat("]", 100000),
			})
			_, err := rt.RunModule("/main.js", tc.src+` log("main ran");`)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a %s", err, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("code ran: %q", out.String())
			}
			if tc.name == "unknown attribute" || tc.name == "unknown type" {
				if len(h.loads)+len(h.loadedJSON) != 0 {
					t.Errorf("dependencies were loaded: %v %v", h.loads, h.loadedJSON)
				}
			}
		})
	}
}

func TestJSONModuleDynamicErrors(t *testing.T) {
	rt, h, out := newJSONRT(map[string]string{
		"/side.js": `log("ran");`,
		"/bad.js":  `import "./side.js" with {x: "y"};`,
	}, map[string]string{"/a.json": `1`, "/bad.json": `{`})
	_, err := rt.RunModule("/main.js", `
		const p = (name, o) => import(name, o).then(() => "loaded", e => e.constructor.name);
		Promise.all([
			p("./a.json", {with: {type: "yaml"}}),
			p("./a.json", {with: {type: "json", x: "y"}}),
			p("./side.js", {with: {x: "y"}}),
			p("./a.json", {with: {type: 1}}),
			p("./a.json", {with: "json"}),
			p("./a.json", 1),
			p("./a.json", {get with() { throw new RangeError() }}),
			p("./bad.json", {with: {type: "json"}}),
			p("./bad.js"),
			p("./a.json"),
		]).then(r => log(r.join()));
	`)
	if err != nil {
		t.Fatal(err)
	}
	rt.RunJobs()
	want := "TypeError,TypeError,TypeError,TypeError,TypeError,TypeError,RangeError,SyntaxError,SyntaxError,TypeError\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
	if len(h.loadedJSON) != 1 {
		t.Errorf("JSON loads: %v", h.loadedJSON)
	}
}

// A host without JSONModuleHost has no JSON modules: its JavaScript
// loader is not asked for them.
func TestJSONModuleUnsupportedHost(t *testing.T) {
	rt, h, out := newModuleRT(map[string]string{"/a.json": `log("ran")`})
	_, err := rt.RunModule("/main.js", `import a from "./a.json" with {type: "json"};`)
	if err == nil || !strings.Contains(err.Error(), "TypeError") {
		t.Fatalf("err = %v", err)
	}
	if len(h.loads) != 0 || out.Len() != 0 {
		t.Errorf("loads %v, output %q", h.loads, out.String())
	}
}

// unsupportedTypesHost knows of css and text modules without loading them.
type unsupportedTypesHost struct{ *jsonMapHost }

func (unsupportedTypesHost) UnsupportedModuleType(typ string) bool {
	return typ == "css" || typ == "text"
}

// A type the host cannot load yet fails like a failed fetch: nothing is
// loaded or run for it, and a module the URL already has under another type
// is not handed out.
func TestUnsupportedModuleType(t *testing.T) {
	for _, typ := range []string{"css", "text"} {
		t.Run(typ, func(t *testing.T) {
			rt, h, out := newJSONRT(map[string]string{
				"/x":   `log("ran"); export default "js";`,
				"/dep": `log("dep ran");`,
			}, map[string]string{"/x": `"json"`})
			rt.SetModuleHost(unsupportedTypesHost{h})
			with := `with {type: "` + typ + `"}`
			opts := `{with: {type: "` + typ + `"}}`
			_, err := rt.RunModule("/static.js", `import a from "/x" `+with+`; log("main ran");`)
			if err == nil || !strings.Contains(err.Error(), "TypeError") || !strings.Contains(err.Error(), "not supported yet") {
				t.Fatalf("static: err = %v", err)
			}
			if out.Len() != 0 || len(h.loads)+len(h.loadedJSON) != 0 {
				t.Fatalf("static: output %q, loads %v %v", out.String(), h.loads, h.loadedJSON)
			}
			_, err = rt.RunModule("/main.js", `
				import j from "/x" with {type: "json"};
				import js from "/x";
				import("/x", `+opts+`).then(() => log("loaded"), e => log(e.name, j, js));
			`)
			if err != nil {
				t.Fatal(err)
			}
			rt.RunJobs()
			if want := "ran\nTypeError json js\n"; out.String() != want {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
		})
	}
}

// Other types stay unknown to such a host.
func TestUnknownModuleType(t *testing.T) {
	rt, h, out := newJSONRT(map[string]string{"/dep": `log("dep ran");`}, nil)
	rt.SetModuleHost(unsupportedTypesHost{h})
	_, err := rt.RunModule("/main.js", `import "/dep"; import a from "/x" with {type: "yaml"};`)
	if err == nil || !strings.Contains(err.Error(), "not a supported module type") {
		t.Fatalf("static: err = %v", err)
	}
	_, err = rt.RunModule("/dyn.js", `import("/x", {with: {type: "yaml"}}).catch(e => log(e.name, e.message));`)
	if err != nil {
		t.Fatal(err)
	}
	rt.RunJobs()
	if len(h.loads) != 0 || !strings.HasPrefix(out.String(), "TypeError ") || !strings.Contains(out.String(), "not a supported module type") {
		t.Fatalf("loads %v, output %q", h.loads, out.String())
	}
}
