package goflow

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"

	"github.com/phoban01/generative-architecture/pkg/expr"
)

// Status conditions (ADR-0015). A condition is the bool field
// status.conditions.<Type> the abstraction selects: true when the
// condition's status is True. The condition helpers of Cluster API, in
// sigs.k8s.io/cluster-api/util/conditions and its deprecated v1beta1
// variant, are matched by the last element of their package path and their
// names, so a provider's copy of the package reads the same way. MarkTrue
// sets the field; MarkFalse, MarkUnknown, their negative-polarity variants
// and Delete clear it. IsTrue reads it, IsFalse reads its negation, and
// Get(obj, type) compared with nil reads whether the condition is True:
// the model does not tell an absent condition from a false one. Reason,
// severity and message arguments are not read.

// conditionWrites maps the condition setters to the value they give the
// field.
var conditionWrites = map[string]string{
	"MarkTrue":                      "true",
	"MarkTrueWithNegativePolarity":  "true",
	"MarkFalse":                     "false",
	"MarkFalseWithNegativePolarity": "false",
	"MarkUnknown":                   "false",
	"Delete":                        "false",
}

// conditionCallee reports whether c is a function of a conditions package.
func conditionCallee(c Callee) bool {
	return c.Receiver == "" && (c.Package == "conditions" || strings.HasSuffix(c.Package, "/conditions"))
}

// conditionField resolves the object and condition type of a condition
// helper call to the selected field. The object is the first argument, a
// local or its address, and the type the second, a constant string.
func (e *extractor) conditionField(call *ast.CallExpr, c Callee) (expr.Expression, error) {
	if len(call.Args) < 2 || e.opts.Field == nil {
		return "", e.diagnose(call, "condition", c.Method+" takes an object and a condition type")
	}
	key, ok := e.constantKey(call.Args[1])
	if !ok {
		return "", e.diagnose(call.Args[1], "condition", "the condition type must be a constant string")
	}
	obj := ast.Unparen(call.Args[0])
	if u, ok := obj.(*ast.UnaryExpr); ok && u.Op == token.AND {
		obj = ast.Unparen(u.X)
	}
	root, ok := obj.(*ast.Ident)
	if !ok {
		return "", e.diagnose(call.Args[0], "condition", "the object must be a local")
	}
	field, ok := e.opts.Field(root.Name, []string{"status", "conditions", key})
	if !ok {
		return "", e.diagnose(call, "field", fmt.Sprintf("unmapped field %s.status.conditions.%s", root.Name, key))
	}
	return field, nil
}

// conditionStatement lowers a condition setter as a statement to an
// assignment of the field. It reports false for any other statement.
func (e *extractor) conditionStatement(s ast.Stmt, next int) (int, bool, error) {
	x, ok := s.(*ast.ExprStmt)
	if !ok {
		return 0, false, nil
	}
	call, ok := ast.Unparen(x.X).(*ast.CallExpr)
	if !ok {
		return 0, false, nil
	}
	c, ok := e.callee(call)
	if !ok || !conditionCallee(c) {
		return 0, false, nil
	}
	value, ok := conditionWrites[c.Method]
	if !ok {
		return 0, true, e.diagnose(s, "condition", "unsupported condition call "+c.Method+"; MarkTrue, MarkFalse, MarkUnknown and Delete are modelled")
	}
	field, err := e.conditionField(call, c)
	if err != nil {
		return 0, true, err
	}
	return e.add(Node{Kind: "assign", Updates: map[string]expr.Expression{string(field): expr.Expression(value)}}, s, next, 0), true, nil
}

// conditionRead lowers IsTrue and IsFalse in an expression. It reports
// false for any other call.
func (e *extractor) conditionRead(call *ast.CallExpr) (expr.Expression, bool, error) {
	c, ok := e.callee(call)
	if !ok || !conditionCallee(c) {
		return "", false, nil
	}
	switch c.Method {
	case "IsTrue", "IsFalse":
		field, err := e.conditionField(call, c)
		if err != nil {
			return "", true, err
		}
		if c.Method == "IsFalse" {
			return "!(" + field + ")", true, nil
		}
		return field, true, nil
	case "Get":
		return "", true, e.diagnose(call, "condition", "Get is read only in a comparison with nil")
	}
	if _, write := conditionWrites[c.Method]; write {
		return "", true, e.diagnose(call, "condition", c.Method+" changes the object; use it as a statement")
	}
	return "", true, e.diagnose(call, "condition", "unsupported condition call "+c.Method)
}

// conditionNilTest lowers conditions.Get(obj, type) == nil and != nil to the
// field's negation and the field. It reports false for any other
// expression.
func (e *extractor) conditionNilTest(x *ast.BinaryExpr) (expr.Expression, bool, error) {
	call, ok := ast.Unparen(x.X).(*ast.CallExpr)
	if !ok || Code(x.Y) != "nil" {
		return "", false, nil
	}
	c, ok := e.callee(call)
	if !ok || !conditionCallee(c) || c.Method != "Get" {
		return "", false, nil
	}
	field, err := e.conditionField(call, c)
	if err != nil {
		return "", true, err
	}
	if x.Op == token.EQL {
		return "!(" + field + ")", true, nil
	}
	return field, true, nil
}
