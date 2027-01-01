package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/types"
	"strconv"
)

// A state can start as an empty list, such as []Row{}. The package of the island
// gets an alias for each such type, so that the type checker resolves it as it
// resolves the types of props.

// emptyLists returns the types of the composite literals that states start with.
func emptyLists(program *program) []fragment {
	var found []fragment
	for _, c := range program.components {
		if c.island == nil {
			continue
		}
		var states Component
		states.addStates(c.island)
		states.addRows(c.body)
		for _, s := range states.States {
			if s.Computed || s.Server {
				continue
			}
			init := fragment{s.Init.Text, s.Init.At}
			if lit := compositeLiteral(init); lit != nil {
				found = append(found, subexpr(init, lit.Type))
			}
		}
	}
	return found
}

func emptyListName(prefix string, typ fragment) string {
	return prefix + "List" + strconv.Itoa(typ.at)
}

func compositeLiteral(f fragment) *ast.CompositeLit {
	expr, err := goparser.ParseExpr(f.text)
	if err != nil {
		return nil
	}
	lit, _ := expr.(*ast.CompositeLit)
	return lit
}

// emptyList compiles the initializer []T{} of a state. It reports false if the
// initializer is no composite literal, and returns nil after an error.
func (ctx *islandPlanner) emptyList(decl stateDecl) (*islandExpr, bool) {
	lit := compositeLiteral(decl.init)
	if lit == nil || decl.computed {
		return nil, false
	}
	refuse := func() (*islandExpr, bool) {
		ctx.parser.span(decl.init, exprError, "a state can only start with an empty list, such as []Row{}; pass other values as props")
		return nil, true
	}
	if array, ok := lit.Type.(*ast.ArrayType); len(lit.Elts) > 0 || ok && array.Len != nil {
		return refuse()
	}
	typ := subexpr(decl.init, lit.Type)
	for name, ref := range ctx.scope {
		if ref.goCode == name && nameIn(typ, map[string]bool{name: true}) {
			ctx.parser.span(typ, exprError, "rename the island props parameter so it does not shadow the type of this list")
			return nil, true
		}
	}
	t := types.Type(types.Typ[types.Invalid])
	if obj := ctx.pkg.Scope().Lookup(emptyListName(ctx.prefix, typ)); obj != nil {
		t = types.Unalias(obj.Type())
	}
	if _, ok := t.Underlying().(*types.Slice); !ok && t != types.Typ[types.Invalid] {
		return refuse()
	}
	wire := ctx.parser.checkWire(t, ctx.parser.refs.imp.fs, typ, make(map[types.Type]*wireType))
	if wire == nil {
		return nil, true
	}
	return &islandExpr{goCode: typ.text + "{}", jsCode: "[]", typ: wire, at: typ.at}, true
}
