package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// TestDefaultVerbs_MatchRunCommand guards against the completion list
// drifting from the runCommand switch (#554): every case label must be
// completable, and every completable verb must be a real command.
func TestDefaultVerbs_MatchRunCommand(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "prompt.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runCommand" {
			continue
		}
		for _, stmt := range fn.Body.List {
			sw, ok := stmt.(*ast.SwitchStmt)
			if !ok {
				continue
			}
			if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "cmd" {
				continue
			}
			for _, c := range sw.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					lit, ok := e.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, _ := strconv.Unquote(lit.Value)
					cases[v] = true
				}
			}
		}
	}
	if len(cases) == 0 {
		t.Fatal("found no case labels in runCommand's cmd switch")
	}
	verbs := map[string]bool{}
	for _, v := range defaultVerbs {
		verbs[v] = true
	}
	for c := range cases {
		if !verbs[c] {
			t.Errorf("runCommand handles %q but defaultVerbs lacks it", c)
		}
	}
	for v := range verbs {
		if !cases[v] {
			t.Errorf("defaultVerbs offers %q but runCommand has no case for it", v)
		}
	}
}

func TestComplete_DisasmTakesSymbol(t *testing.T) {
	tbl := buildSyms(t, "main", 0x8000)
	for _, verb := range []string{"da", "disasm"} {
		got, ok := completePrompt(verb+" m", tbl)
		if !ok || got != verb+" main" {
			t.Errorf("%s: want %q, got %q (ok=%v)", verb, verb+" main", got, ok)
		}
	}
}
