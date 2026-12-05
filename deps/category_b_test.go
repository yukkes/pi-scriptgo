package deps_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pi-scriptgo/deps/chalk"
	"pi-scriptgo/deps/diff"
	"pi-scriptgo/deps/hljs"
	hostedgitinfo "pi-scriptgo/deps/hosted-git-info"
	"pi-scriptgo/deps/ignore"
	lovelymermaid "pi-scriptgo/deps/lovely-mermaid"
	"pi-scriptgo/deps/minimatch"
	partialjson "pi-scriptgo/deps/partial-json"
	"pi-scriptgo/deps/semver"
	"pi-scriptgo/deps/typebox"
	tbcompile "pi-scriptgo/deps/typebox/compile"
	"pi-scriptgo/deps/yaml"
	"scriptgo/rt"
)

func nodeBin(t *testing.T) string {
	t.Helper()
	candidates := []string{
		"/home/yuker/.local/node/node-v24.22.3-linux-x64/bin/node",
		"node",
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	t.Skip("node not found")
	return ""
}

func runNodePi(t *testing.T, script string) string {
	t.Helper()
	node := nodeBin(t)
	ver := os.Getenv("PI_VERSION")
	if ver == "" {
		ver = "1.8.0"
	}
	piRoot, err := filepath.Abs(filepath.Join("..", ".work", "pi-"+ver))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "--input-type=module", "-e", script)
	cmd.Dir = piRoot
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node failed: %v\nstderr: %s", err, stderr.String())
	}
	return strings.TrimSpace(out.String())
}

func TestCategoryBParityWithNode(t *testing.T) {
	t.Run("yaml", func(t *testing.T) {
		cases := []string{
			"name: test\ndescription: hello world\ntags:\n  - a\n  - b\ncount: 42\nenabled: true\n",
			"nested:\n  x: 1.5\n  y: null\n  quoted: \"123\"\n",
		}
		for _, src := range cases {
			got := rt.JSONStringify(yaml.Parse(src))
			want := runNodePi(t, `import { parse } from "yaml"; console.log(JSON.stringify(parse(`+mustJSON(src)+`)));`)
			if got != want {
				t.Fatalf("yaml mismatch:\ngot:  %s\nwant: %s", got, want)
			}
		}
	})

	t.Run("partial-json", func(t *testing.T) {
		cases := []string{
			`{"a": 1, "b": "hel`,
			`{"items": [1, 2, {"x": tru`,
			`{"path": "foo/bar.ts", "content": "line1\nline2`,
		}
		for _, src := range cases {
			got := rt.JSONStringify(partialjson.Parse(src))
			want := runNodePi(t, `import { parse } from "partial-json"; console.log(JSON.stringify(parse(`+mustJSON(src)+`)));`)
			if got != want {
				t.Fatalf("partial-json(%q) mismatch:\ngot:  %s\nwant: %s", src, got, want)
			}
		}
	})

	t.Run("ignore", func(t *testing.T) {
		rules := "*.log\n!important.log\nbuild/\nnode_modules\n"
		paths := []string{"app.log", "important.log", "build/out.js", "src/main.ts", "node_modules/a.js"}
		ig := ignore.Default()
		ig.Add(rules)
		var got []bool
		for _, p := range paths {
			got = append(got, ig.Ignores(p))
		}
		gotJSON := mustJSON(got)
		want := runNodePi(t, `
			import ignore from "ignore";
			const ig = ignore().add(`+mustJSON(rules)+`);
			console.log(JSON.stringify(`+mustJSON(paths)+`.map(p => ig.ignores(p))));
		`)
		if gotJSON != want {
			t.Fatalf("ignore mismatch:\ngot:  %s\nwant: %s", gotJSON, want)
		}
	})

	t.Run("hosted-git-info", func(t *testing.T) {
		urls := []string{
			"https://github.com/user/repo",
			"https://github.com/user/repo.git#v1.2.3",
			"git@gitlab.com:group/sub/proj.git",
			"https://example.com/not-hosted/repo",
		}
		var got []any
		for _, u := range urls {
			v := hostedgitinfo.FromUrl(u)
			if v == rt.Undefined {
				got = append(got, nil)
			} else {
				got = append(got, map[string]any{
					"domain":     rt.GetProp(v, "domain"),
					"user":       rt.GetProp(v, "user"),
					"project":    rt.GetProp(v, "project"),
					"committish": emptyIfUndef(rt.GetProp(v, "committish")),
				})
			}
		}
		gotJSON := mustJSON(got)
		want := runNodePi(t, `
			import hostedGitInfo from "hosted-git-info";
			const urls = `+mustJSON(urls)+`;
			console.log(JSON.stringify(urls.map(u => {
				const i = hostedGitInfo.fromUrl(u);
				if (!i) return null;
				return { committish: i.committish ?? "", domain: i.domain, project: i.project, user: i.user };
			})));
		`)
		if gotJSON != want {
			t.Fatalf("hosted-git-info mismatch:\ngot:  %s\nwant: %s", gotJSON, want)
		}
	})

	t.Run("minimatch", func(t *testing.T) {
		pairs := [][2]string{
			{"src/a/b.ts", "src/**/*.ts"},
			{"src/.hidden.ts", "src/*.ts"},
			{"README.md", "*.{md,txt}"},
			{"foo/bar.js", "!foo/*.ts"},
		}
		var got []bool
		for _, p := range pairs {
			got = append(got, minimatch.Minimatch(p[0], p[1]))
		}
		mm := minimatch.NewMinimatch("src/**/*.{ts,tsx}", rt.NewObject("dot", true))
		got = append(got, mm.Match("src/.secret/x.tsx"))

		gotJSON := mustJSON(got)
		want := runNodePi(t, `
			import { minimatch, Minimatch } from "minimatch";
			const pairs = `+mustJSON(pairs)+`;
			const res = pairs.map(([p, pat]) => minimatch(p, pat));
			res.push(new Minimatch("src/**/*.{ts,tsx}", { dot: true }).match("src/.secret/x.tsx"));
			console.log(JSON.stringify(res));
		`)
		if gotJSON != want {
			t.Fatalf("minimatch mismatch:\ngot:  %s\nwant: %s", gotJSON, want)
		}
	})

	t.Run("semver", func(t *testing.T) {
		got := map[string]any{
			"valid1":        semver.Valid("v1.2.3"),
			"valid2":        semver.Valid("not-a-ver") == rt.Null,
			"validRange":    semver.ValidRange("^1.2.0"),
			"compare":       semver.Compare("1.2.0", "1.10.0"),
			"gt":            semver.Gt("2.0.0", "1.9.9"),
			"satisfies":     semver.Satisfies("1.5.0", "^1.2.0"),
			"maxSatisfying": semver.MaxSatisfying(rt.FromSlice([]string{"1.1.0", "1.5.2", "2.0.0", "1.4.9"}), "^1.2.0"),
		}
		gotJSON := mustJSON(got)
		want := runNodePi(t, `
			import * as semver from "semver";
			console.log(JSON.stringify({
				compare: semver.compare("1.2.0", "1.10.0"),
				gt: semver.gt("2.0.0", "1.9.9"),
				maxSatisfying: semver.maxSatisfying(["1.1.0", "1.5.2", "2.0.0", "1.4.9"], "^1.2.0"),
				satisfies: semver.satisfies("1.5.0", "^1.2.0"),
				valid1: semver.valid("v1.2.3"),
				valid2: semver.valid("not-a-ver") === null,
				validRange: semver.validRange("^1.2.0"),
			}));
		`)
		if gotJSON != want {
			t.Fatalf("semver mismatch:\ngot:  %s\nwant: %s", gotJSON, want)
		}
	})

	t.Run("diff", func(t *testing.T) {
		oldStr := "line1\nline2\nline3\nline4\nline5\n"
		newStr := "line1\nline2-mod\nline3\nline4\nline5\nline6\n"
		patchOpts := rt.NewObject("context", float64(2), "headerOptions", diff.FILE_HEADERS_ONLY)
		gotPatch := diff.CreateTwoFilesPatch("a.txt", "a.txt", oldStr, newStr, rt.Undefined, rt.Undefined, patchOpts)
		wantPatch := runNodePi(t, `
			import * as Diff from "diff";
			console.log(JSON.stringify(Diff.createTwoFilesPatch("a.txt", "a.txt", `+mustJSON(oldStr)+`, `+mustJSON(newStr)+`, undefined, undefined, { context: 2, headerOptions: Diff.FILE_HEADERS_ONLY })));
		`)
		if mustJSON(gotPatch) != wantPatch {
			t.Fatalf("diff patch mismatch:\ngot:  %s\nwant: %s", mustJSON(gotPatch), wantPatch)
		}

		gotWords := rt.JSONStringify(diff.DiffWords("hello brave world", "hello kind world"))
		wantWords := runNodePi(t, `
			import * as Diff from "diff";
			console.log(JSON.stringify(Diff.diffWords("hello brave world", "hello kind world").map(c => ({ value: c.value, count: c.count, added: !!c.added, removed: !!c.removed }))));
		`)
		if gotWords != wantWords {
			t.Fatalf("diffWords mismatch:\ngot:  %s\nwant: %s", gotWords, wantWords)
		}
	})

	t.Run("lovely-mermaid", func(t *testing.T) {
		src := "flowchart LR\n  A[Start] --> B[Done]\n"
		art := lovelymermaid.Render(src)
		if art == rt.Null {
			t.Fatal("expected rendered mermaid art")
		}
		gotPlain := rt.JSONStringify(rt.GetProp(art, "plain"))
		wantPlain := runNodePi(t, `
			import { render } from "lovely-mermaid";
			console.log(JSON.stringify(render(`+mustJSON(src)+`).plain));
		`)
		if gotPlain != wantPlain {
			t.Fatalf("mermaid plain mismatch:\ngot:  %s\nwant: %s", gotPlain, wantPlain)
		}
		ansi := lovelymermaid.ToAnsi(art)
		if len(ansi.Items) == 0 {
			t.Fatal("expected non-empty ansi lines")
		}
	})

	t.Run("typebox", func(t *testing.T) {
		schema := typebox.Type.Object(rt.NewObject(
			"name", typebox.Type.String(rt.NewObject("minLength", float64(1))),
			"count", typebox.Type.Integer(rt.NewObject("minimum", float64(0))),
			"tag", typebox.Type.Optional(typebox.Type.Union(rt.FromSlice([]rt.Value{
				typebox.Type.Literal("a"),
				typebox.Type.Literal("b"),
			}))),
		), rt.NewObject("additionalProperties", false))

		v := tbcompile.Compile(schema)
		if !v.Check(rt.NewObject("name", "pi", "count", float64(3))) {
			t.Fatal("expected valid object to pass")
		}
		if !v.Check(rt.NewObject("name", "pi", "count", float64(3), "tag", "a")) {
			t.Fatal("expected valid object with optional field to pass")
		}
		if v.Check(rt.NewObject("name", "", "count", float64(-1), "extra", true)) {
			t.Fatal("expected invalid object to fail")
		}
		errs := v.Errors(rt.NewObject("count", float64(1)))
		if len(errs.Items) == 0 {
			t.Fatal("expected validation errors for missing required property")
		}
		if rt.ToString(rt.GetProp(errs.Items[0], "keyword")) != "required" {
			t.Fatalf("expected required keyword error, got %v", rt.JSONStringify(errs))
		}
	})

	t.Run("hljs_and_chalk", func(t *testing.T) {
		hljs.RegisterLanguage("go", hljs.Default)
		if hljs.GetLanguage("go") == rt.Undefined {
			t.Fatal("expected go language to be supported")
		}
		res := hljs.Highlight("func main() { return 42 }", rt.NewObject("language", "go"))
		val := rt.ToString(rt.GetProp(res, "value"))
		if !strings.Contains(val, `<span class="hljs-keyword">func</span>`) {
			t.Fatalf("unexpected hljs output: %s", val)
		}
		if chalk.Bold("hello") == "" {
			t.Fatal("expected non-empty chalk output")
		}
	})
}

func mustJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimRight(buf.String(), "\n")
}

func emptyIfUndef(v rt.Value) string {
	if v == nil || v == rt.Undefined || v == rt.Null {
		return ""
	}
	return rt.ToString(v)
}
