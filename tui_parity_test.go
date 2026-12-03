package piscriptgo_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"pi-scriptgo/gen/tui"
	"scriptgo/rt"
)

func optToAny(o rt.Opt[string]) any {
	if !o.Ok {
		return nil
	}
	return o.V
}

func runGoTUI() map[string]any {
	tui.Init()
	results := map[string]any{}

	// 1. visibleWidth
	results["visibleWidth"] = []float64{
		tui.VisibleWidth("hello"),
		tui.VisibleWidth("日本語テスト"),
		tui.VisibleWidth("\x1b[31mred\x1b[0m text"),
		tui.VisibleWidth("a\x1b[1;32m世界\x1b[0m!"),
		tui.VisibleWidth("👍🏽 ok"),
	}

	// 2. wrapTextWithAnsi
	results["wrap"] = map[string]any{
		"plain": tui.WrapTextWithAnsi("the quick brown fox jumps over the lazy dog", 15).Items,
		"cjk":   tui.WrapTextWithAnsi("こんにちは世界、日本語の折り返しテストです。", 12).Items,
		"ansi":  tui.WrapTextWithAnsi("\x1b[36mhello world from ansi colored text\x1b[0m", 12).Items,
	}

	// 3. truncateToWidth
	results["truncate"] = []string{
		tui.TruncateToWidth("hello world", 8, rt.Some("..."), rt.Some(false)),
		tui.TruncateToWidth("hello world", 8, rt.Some("..."), rt.Some(true)),
		tui.TruncateToWidth("日本語の文字列を切り詰める", 10, rt.Some("…"), rt.Some(false)),
		tui.TruncateToWidth("\x1b[33mcolored long text\x1b[0m", 10, rt.Some("..."), rt.Some(false)),
	}

	// 4. fuzzyFilter
	items := rt.NewArray("src/tui/markdown.ts", "src/tui/editor.ts", "src/agent/loop.ts", "README.md")
	results["fuzzy"] = map[string]any{
		"md":    tui.FuzzyFilter(items, "md", func(s string) string { return s }).Items,
		"tuiEd": tui.FuzzyFilter(items, "tuied", func(s string) string { return s }).Items,
	}

	// 5. keys
	results["keys"] = map[string]any{
		"enter":    []any{optToAny(tui.ParseKey("\r")), tui.MatchesKey("\r", "enter")},
		"ctrlC":    []any{optToAny(tui.ParseKey("\x03")), tui.MatchesKey("\x03", "ctrl+c")},
		"up":       []any{optToAny(tui.ParseKey("\x1b[A")), tui.MatchesKey("\x1b[A", "up")},
		"shiftTab": []any{optToAny(tui.ParseKey("\x1b[Z")), tui.MatchesKey("\x1b[Z", "shift+tab")},
	}

	// 6. Text + Box rendering
	textComp := tui.NewText(rt.Some("Hello **world** from Pi TUI\nSecond line 日本語"), rt.Some(1.0), rt.Some(0.0), nil)
	results["textRender"] = textComp.Render(20).Items

	box := tui.NewBox(rt.Some(1.0), rt.Some(1.0), nil)
	box.AddChild(tui.NewText(rt.Some("Inside box content"), rt.Some(0.0), rt.Some(0.0), nil))
	results["boxRender"] = box.Render(24).Items

	// 7. Input editing & rendering
	input := tui.NewInput(&tui.InputOptions{})
	input.HandleInput("h")
	input.HandleInput("i")
	input.HandleInput("!")
	results["inputValue"] = input.GetValue()
	results["inputRender"] = input.Render(20).Items

	// 8. SelectList rendering & navigation
	listTheme := &tui.SelectListTheme{
		SelectedPrefix: func(s string) string { return "> " + s },
		SelectedText:   func(s string) string { return "[" + s + "]" },
		Description:    func(s string) string { return "(" + s + ")" },
		ScrollInfo:     func(s string) string { return "<" + s + ">" },
		NoMatch:        func(s string) string { return "!" + s + "!" },
	}
	selectList := tui.NewSelectList(
		rt.NewArray(
			&tui.SelectItem{Value: "a", Label: "Alpha", Description: rt.Some("first option")},
			&tui.SelectItem{Value: "b", Label: "Beta", Description: rt.Some("second option")},
			&tui.SelectItem{Value: "c", Label: "Gamma"},
		),
		5,
		listTheme,
		&tui.SelectListLayoutOptions{},
	)
	selectInitial := selectList.Render(40).Items
	selectList.HandleInput("\x1b[B")
	selectAfterDown := selectList.Render(40).Items
	results["selectList"] = map[string]any{
		"initial":   selectInitial,
		"afterDown": selectAfterDown,
	}

	// 9. Markdown rendering
	mdTheme := &tui.MarkdownTheme{
		Heading:         func(s string) string { return "H(" + s + ")" },
		Link:            func(s string) string { return "L(" + s + ")" },
		LinkUrl:         func(s string) string { return "U(" + s + ")" },
		Code:            func(s string) string { return "C(" + s + ")" },
		CodeBlock:       func(s string) string { return "CB(" + s + ")" },
		CodeBlockBorder: func(s string) string { return "B(" + s + ")" },
		Quote:           func(s string) string { return "Q(" + s + ")" },
		QuoteBorder:     func(s string) string { return "QB(" + s + ")" },
		Hr:              func(s string) string { return "HR(" + s + ")" },
		ListBullet:      func(s string) string { return "LB(" + s + ")" },
		Bold:            func(s string) string { return "**" + s + "**" },
		Italic:          func(s string) string { return "*" + s + "*" },
		Strikethrough:   func(s string) string { return "~~" + s + "~~" },
		Underline:       func(s string) string { return "_" + s + "_" },
	}
	mdDoc := strings.Join([]string{
		"# Title Heading",
		"",
		"Paragraph with **bold**, *italic*, and `inline code`.",
		"",
		"日本語の**強調**テストと[リンク](https://example.com)。",
		"",
		"- item one",
		"- item two",
		"",
		"> A quoted line",
		"",
		"```ts",
		"const x = 1;",
		"```",
	}, "\n")
	md := tui.NewMarkdown(mdDoc, 1, 0, mdTheme, &tui.DefaultTextStyle{}, &tui.MarkdownOptions{})
	results["markdown"] = md.Render(50).Items

	return results
}

func canonicalJSON(t *testing.T, v any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestTUIParityWithNode(t *testing.T) {
	nodeBin := os.Getenv("NODE")
	if nodeBin == "" {
		nodeBin = "/home/yuker/.local/node/node-v24.22.3-linux-x64/bin/node"
		if _, err := os.Stat(nodeBin); err != nil {
			nodeBin = "node"
		}
	}
	out, err := exec.Command(nodeBin, "test/tui_parity.ts").CombinedOutput()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, string(out))
	}
	var want map[string]any
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("unmarshal node output: %v\n%s", err, string(out))
	}

	gotRaw := runGoTUI()
	// Round-trip through JSON so numeric types match map[string]any from Node.
	var got map[string]any
	b, err := json.Marshal(gotRaw)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}

	for key, wantVal := range want {
		gotVal, ok := got[key]
		if !ok {
			t.Errorf("missing key %q in Go output", key)
			continue
		}
		wantJSON := canonicalJSON(t, wantVal)
		gotJSON := canonicalJSON(t, gotVal)
		if wantJSON != gotJSON {
			t.Errorf("section %q mismatch:\n--- node ---\n%s--- go ---\n%s", key, wantJSON, gotJSON)
		}
	}
}
