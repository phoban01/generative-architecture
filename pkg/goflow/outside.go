package goflow

import (
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

// An outside statement is one the author declares the model does not read
// (ADR-0013): it adds no node, and each local it defines is either bound
// to a model expression or opaque. A use of a bound local lowers to the
// expression; a use of an opaque local is a diagnostic unless a choice
// covers the expression that uses it.

// OutsideStatement binds the result locals of a statement declared outside
// the model. Results maps a local the statement defines to the model
// expression every use of it lowers to.
type OutsideStatement struct {
	Results map[string]expr.Expression
}

// outsideBinding is what one outside statement made of a local: the
// expression it binds the local to, or opacity. A local that several
// outside statements assign, such as err, has one binding per statement; a
// use takes the latest binding before it.
type outsideBinding struct {
	pos    token.Pos
	value  expr.Expression
	opaque bool
}

// collectOutside records, before lowering, the bindings of every outside
// statement in the method: the block lowers statements last to first, so a
// use of a result may lower before its statement. Each declared statement
// must occur exactly once.
func (e *extractor) collectOutside() error {
	if len(e.opts.Outside) == 0 {
		return nil
	}
	e.outside = map[*types.Var][]outsideBinding{}
	// gofmt prints a trailing comment with a newline; texts compare trimmed.
	e.outsideText = map[string]OutsideStatement{}
	for text, o := range e.opts.Outside {
		e.outsideText[strings.TrimSpace(text)] = o
	}
	// A declared statement may sit in the method or in a method of the
	// receiver that inlines into it; its text is unique within one body.
	seen := map[string]int{}
	for _, body := range e.receiverBodies() {
		inBody := map[string]int{}
		var err error
		ast.Inspect(body, func(n ast.Node) bool {
			s, ok := n.(ast.Stmt)
			if !ok || err != nil {
				return err == nil
			}
			text := strings.TrimSpace(Code(s))
			o, ok := e.outsideText[text]
			if !ok {
				return true
			}
			inBody[text]++
			if inBody[text] > 1 {
				err = e.diagnose(s, "outside", "the outside statement occurs more than once in the method")
				return false
			}
			seen[text]++
			err = e.recordOutside(s, o)
			return err == nil
		})
		if err != nil {
			return err
		}
	}
	for text := range e.outsideText {
		if seen[text] == 0 {
			return e.diagnose(e.method, "outside", "the method has no statement "+text)
		}
	}
	for _, bindings := range e.outside {
		sort.Slice(bindings, func(i, j int) bool { return bindings[i].pos < bindings[j].pos })
	}
	return nil
}

// recordOutside binds the locals an outside statement defines.
func (e *extractor) recordOutside(s ast.Stmt, o OutsideStatement) error {
	bound := map[string]bool{}
	define := func(id *ast.Ident) error {
		if id.Name == "_" {
			return nil
		}
		obj, ok := e.info.ObjectOf(id).(*types.Var)
		if !ok {
			return e.diagnose(id, "outside", "result "+id.Name+" of an outside statement is not a variable")
		}
		b := outsideBinding{pos: s.Pos(), opaque: true}
		if v, ok := o.Results[id.Name]; ok {
			b = outsideBinding{pos: s.Pos(), value: v}
			bound[id.Name] = true
		}
		e.outside[obj] = append(e.outside[obj], b)
		return nil
	}
	switch x := s.(type) {
	case *ast.AssignStmt:
		for _, lhs := range x.Lhs {
			id, ok := ast.Unparen(lhs).(*ast.Ident)
			if !ok {
				return e.diagnose(lhs, "outside", "an outside statement assigns to locals only")
			}
			if err := define(id); err != nil {
				return err
			}
		}
	case *ast.DeclStmt:
		gd, ok := x.Decl.(*ast.GenDecl)
		if !ok {
			return e.diagnose(s, "outside", "an outside declaration must declare variables")
		}
		for _, spec := range gd.Specs {
			if vs, ok := spec.(*ast.ValueSpec); ok {
				for _, id := range vs.Names {
					if err := define(id); err != nil {
						return err
					}
				}
			}
		}
	case *ast.ExprStmt:
		// A call whose results are dropped defines nothing.
	case *ast.RangeStmt, *ast.ForStmt, *ast.IfStmt, *ast.SwitchStmt, *ast.BlockStmt:
		// A block over values the model does not hold, such as a loop over
		// cloud state, defines nothing the model reads; it binds no result.
		if len(o.Results) != 0 {
			return e.diagnose(s, "outside", "an outside block binds no results; its locals are not visible after it")
		}
	default:
		return e.diagnose(s, "outside", "an outside statement must be an assignment, a declaration, a call or a block")
	}
	for name := range o.Results {
		if !bound[name] {
			return e.diagnose(s, "outside", "the statement defines no result local "+name)
		}
	}
	return nil
}

// outsideStatement reports whether s is a declared outside statement, which
// adds no node; collectOutside recorded its bindings.
func (e *extractor) outsideStatement(s ast.Stmt, next int) (int, bool, error) {
	if _, ok := e.outsideText[strings.TrimSpace(Code(s))]; !ok {
		return 0, false, nil
	}
	return next, true, nil
}

// outsideIdent reports whether x names a result of an outside statement:
// the expression the latest outside statement before the use bound it to,
// or a diagnostic when that statement left it opaque.
func (e *extractor) outsideIdent(x *ast.Ident) (expr.Expression, bool, error) {
	obj, ok := e.info.Uses[x].(*types.Var)
	if !ok {
		return "", false, nil
	}
	var latest *outsideBinding
	for i := range e.outside[obj] {
		b := &e.outside[obj][i]
		if b.pos < x.Pos() {
			latest = b
		}
	}
	if latest == nil {
		return "", false, nil
	}
	if latest.opaque {
		return "", true, e.diagnose(x, "outside", x.Name+" is a result of an outside statement; bind it under results or cover this use with a choice")
	}
	return latest.value, true, nil
}

// outsideError lowers x != nil or x == nil for an error result of an
// outside statement bound to a boolean.
func (e *extractor) outsideError(x *ast.BinaryExpr) (expr.Expression, bool, error) {
	id, ok := ast.Unparen(x.X).(*ast.Ident)
	if !ok {
		return "", false, nil
	}
	v, ok, err := e.outsideIdent(id)
	if !ok || err != nil {
		return "", ok, err
	}
	if _, err := e.opts.Compiler.Compile(v, e.opts.Scope, "bool"); err != nil {
		return "", true, e.diagnose(x, "outside", "the error "+id.Name+" is bound to "+string(v)+", which is not a boolean")
	}
	if x.Op == token.EQL {
		return expr.Expression("!(" + string(v) + ")"), true, nil
	}
	return v, true, nil
}

// zeroLiteral is the CEL literal of the zero value of a basic model type.
func zeroLiteral(typ string) string {
	switch typ {
	case "bool":
		return "false"
	case "int":
		return "0"
	case expr.ListOfString:
		return "[]"
	}
	return `""`
}
