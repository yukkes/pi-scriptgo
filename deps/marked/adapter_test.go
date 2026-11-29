package marked

import (
	"testing"

	"scriptgo/rt"
)

func TestMarkedLexer(t *testing.T) {
	m := NewMarked()
	toks := m.Lexer("# Hello\n\n日本語の**強調**と`code`。\n\n- a\n- b\n")
	if toks == nil || toks.Length() < 3 {
		t.Fatalf("expected >= 3 block tokens, got %v", toks)
	}
	if typ := rt.ToString(rt.GetProp(toks.At(0), "type")); typ != "heading" {
		t.Errorf("first token type = %q, want heading", typ)
	}
}
