// Package watchgen extracts a deliberately restricted controller-runtime builder
// setup. Unknown predicates, options, handlers and setup control flow fail closed.
package watchgen

import (
	"fmt"
	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/goflow"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

type Rule struct {
	Resource      effect.Resource `yaml:"resource"`
	GoType        string          `yaml:"goType"`
	Unstructured  bool            `yaml:"unstructured,omitempty"`
	Mapping       string          `yaml:"mapping"` // self, owner, or a selected Go mapping function
	Line          int             `yaml:"line"`
	NamePath      []string        `yaml:"namePath,omitempty"`
	Predicates    []string        `yaml:"predicates,omitempty"`
	MappingSHA256 string          `yaml:"mappingSha256,omitempty"`
	// Owner mappings enqueue the owner reference of the given kind. The
	// owner resource is kept so IR records carry its full GVK.
	OwnerKind      string           `yaml:"ownerKind,omitempty"`
	Owner          *effect.Resource `yaml:"owner,omitempty"`
	OnlyController bool             `yaml:"onlyController,omitempty"`
	// List mappings list the Dependent kind in the watched object's
	// namespace. A label mapping selects on the Label key; a reference
	// mapping compares DependentPath with the watched object's name.
	Dependent     *effect.Resource `yaml:"dependent,omitempty"`
	Label         string           `yaml:"label,omitempty"`
	DependentPath []string         `yaml:"dependentPath,omitempty"`
}
type Result struct {
	Name  string `yaml:"name,omitempty"` // controller name given by Named, if any
	Rules []Rule `yaml:"rules"`
	// Options holds literal controller.Options fields given by WithOptions,
	// keyed by lower-camel field name; rateLimiter only records presence.
	Options      map[string]string `yaml:"options,omitempty"`
	SourceSHA256 string            `yaml:"sourceSha256"`
	MethodSHA256 string            `yaml:"methodSha256"`
	// Setup lists the preamble statements the frontend summarized: receiver
	// defaults and field index registrations, which have no watch effect.
	Setup []Summary `yaml:"setup,omitempty"`
}

// Extract reads a single fluent builder return and supported local field-reference
// mappers. Resources supplies resolved Go import-path.Type names and checked GVKs.
// Callers typecheck the input package; this frontend checks the supported syntax.
func Extract(source []byte, receiver, method string, resources map[string]effect.Resource) (Result, error) {
	return ExtractWithGVKs(source, receiver, method, resources, nil)
}

// ExtractWithGVKs also resolves unstructured watch objects. The optional bindings
// map gives exact GVKs for runtime expressions such as r.InfraGVK; unresolved
// discovery values fail rather than silently dropping a watch from the model.
func ExtractWithGVKs(source []byte, receiver, method string, resources, bindings map[string]effect.Resource) (Result, error) {
	out := Result{SourceSHA256: goflow.Hash(source)}
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "wiring.go", source, parser.ParseComments)
	if err != nil {
		return out, err
	}
	imports := map[string]string{}
	for _, i := range f.Imports {
		path, err := strconv.Unquote(i.Path.Value)
		if err != nil {
			return out, err
		}
		if i.Name == nil {
			defaults := map[string]string{"context": "context", "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured": "unstructured", "k8s.io/apimachinery/pkg/runtime/schema": "schema", "sigs.k8s.io/controller-runtime": "controllerruntime", "sigs.k8s.io/controller-runtime/pkg/client": "client", "sigs.k8s.io/controller-runtime/pkg/handler": "handler", "sigs.k8s.io/controller-runtime/pkg/reconcile": "reconcile", "sigs.k8s.io/controller-runtime/pkg/builder": "builder", "sigs.k8s.io/controller-runtime/pkg/predicate": "predicate", "sigs.k8s.io/controller-runtime/pkg/controller": "controller", "sigs.k8s.io/controller-runtime/pkg/source": "source"}
			name, ok := defaults[path]
			if !ok {
				return out, diag(fs, i, "import", "supply an explicit import alias for package "+path)
			}
			imports[name] = path
		} else {
			imports[i.Name.Name] = path
		}
	}
	resolve := func(id *ast.Ident) (string, bool) {
		path, ok := imports[id.Name]
		return path, ok
	}
	return extract(fs, f, goflow.FindMethod(f, receiver, method), source, receiver, method, imports, resolve, fileConstant(f), resources, bindings)
}

// fileConstant resolves a string literal, or the name of a string constant
// declared at the top level of f, to its value.
func fileConstant(f *ast.File) func(ast.Expr) (string, bool) {
	return func(e ast.Expr) (string, bool) {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, err := strconv.Unquote(lit.Value)
			return s, err == nil
		}
		id, ok := e.(*ast.Ident)
		if !ok {
			return "", false
		}
		for _, d := range f.Decls {
			gen, ok := d.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				v := spec.(*ast.ValueSpec)
				for i, name := range v.Names {
					if name.Name != id.Name || i >= len(v.Values) {
						continue
					}
					lit, ok := v.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return "", false
					}
					s, err := strconv.Unquote(lit.Value)
					return s, err == nil
				}
			}
		}
		return "", false
	}
}

// extract reads the builder setup in fn. imports maps the file's package
// names to import paths and resolve maps a package identifier to its import
// path: by name in text mode, by symbol in the loaded path. constant
// resolves a string constant expression to its value.
func extract(fs *token.FileSet, f *ast.File, fn *ast.FuncDecl, source []byte, receiver, method string, imports map[string]string, resolve func(*ast.Ident) (string, bool), constant func(ast.Expr) (string, bool), resources, bindings map[string]effect.Resource) (Result, error) {
	out := Result{SourceSHA256: goflow.Hash(source)}
	if fn == nil || fn.Body == nil || len(fn.Body.List) == 0 {
		return out, diag(fs, f.Name, "method", fmt.Sprintf("expected a builder return in %s.%s", receiver, method))
	}
	ret, ok := fn.Body.List[len(fn.Body.List)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return out, diag(fs, fn.Body.List[len(fn.Body.List)-1], "return", "expected a single builder return")
	}
	out.MethodSHA256 = goflow.Hash([]byte(goflow.Code(fn)))
	qualified := func(e ast.Expr) string {
		s, ok := e.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		id, ok := s.X.(*ast.Ident)
		if !ok {
			return ""
		}
		path, ok := resolve(id)
		if !ok {
			return ""
		}
		return path + "." + s.Sel.Name
	}
	if fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 {
		return out, diag(fs, fn.Type, "signature", "expected a named receiver")
	}
	receiverName := fn.Recv.List[0].Names[0].Name
	// The manager is the one parameter of its type. Cluster API providers pass
	// a context before it and controller options after it; the options
	// parameter may be handed to WithOptions, where its values are unknown.
	managerName, optionsName := "", ""
	for _, param := range fn.Type.Params.List {
		switch qualified(param.Type) {
		case "sigs.k8s.io/controller-runtime.Manager", "sigs.k8s.io/controller-runtime/pkg/manager.Manager":
			if managerName != "" || len(param.Names) != 1 {
				return out, diag(fs, param, "signature", "expected one named controller-runtime Manager parameter")
			}
			managerName = param.Names[0].Name
		case "sigs.k8s.io/controller-runtime/pkg/controller.Options":
			if len(param.Names) == 1 {
				optionsName = param.Names[0].Name
			}
		case "context.Context":
		default:
			return out, diag(fs, param, "signature", "unsupported setup parameter")
		}
	}
	if managerName == "" {
		return out, diag(fs, fn.Type, "signature", "expected one controller-runtime Manager parameter")
	}
	isName := func(e ast.Expr, name string) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name && name != "_"
	}
	objects, summaries, err := unstructuredObjects(fs, fn.Body.List[:len(fn.Body.List)-1], qualified, bindings, receiverName, managerName)
	if err != nil {
		return out, err
	}
	out.Setup = summaries
	usedObjects := map[string]bool{}
	resource := func(e ast.Expr) (string, effect.Resource, error) {
		if id, ok := e.(*ast.Ident); ok {
			if r, ok := objects[id.Name]; ok {
				usedObjects[id.Name] = true
				return "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured.Unstructured", r, nil
			}
			return "", effect.Resource{}, diag(fs, id, "watch-object", "unresolved watch object "+id.Name)
		}
		ptr, ok := e.(*ast.UnaryExpr)
		if !ok || ptr.Op != token.AND {
			return "", effect.Resource{}, diag(fs, e, "watch-object", "expected a pointer to an empty resource literal")
		}
		lit, ok := ptr.X.(*ast.CompositeLit)
		if !ok || len(lit.Elts) != 0 {
			return "", effect.Resource{}, diag(fs, e, "watch-object", "expected an empty resource literal")
		}
		name := qualified(lit.Type)
		r, ok := resources[name]
		if !ok {
			return "", r, diag(fs, e, "resource", "unknown watched resource "+name)
		}
		return name, r, nil
	}
	var visit func(ast.Expr) error
	primary := false
	var primaryResource effect.Resource
	globalPredicates := []string{}
	// parsePredicate summarizes a standard predicate, or an And/Or/Not
	// composition of them, as a small expression such as or(a, not(b)).
	// Filter functions (Funcs, NewPredicateFuncs) carry Go code and fail.
	var parsePredicate func(ast.Expr) (string, error)
	parsePredicate = func(e ast.Expr) (string, error) {
		if call, ok := e.(*ast.CallExpr); ok {
			name := qualified(call.Fun)
			if call.Ellipsis.IsValid() || !strings.HasPrefix(name, "sigs.k8s.io/controller-runtime/pkg/predicate.") {
				return "", diag(fs, e, "predicate", "unsupported predicate expression")
			}
			op := strings.TrimPrefix(name, "sigs.k8s.io/controller-runtime/pkg/predicate.")
			switch op {
			case "And", "Or":
				if len(call.Args) == 0 {
					return "", diag(fs, e, "predicate", op+" requires at least one predicate")
				}
			case "Not":
				if len(call.Args) != 1 {
					return "", diag(fs, e, "predicate", "Not requires exactly one predicate")
				}
			case "NewPredicateFuncs":
				return "", diag(fs, e, "predicate", "unsupported predicate NewPredicateFuncs: filter functions are not summarized")
			default:
				return "", diag(fs, e, "predicate", "unsupported predicate "+op)
			}
			parts := make([]string, 0, len(call.Args))
			for _, arg := range call.Args {
				p, err := parsePredicate(arg)
				if err != nil {
					return "", err
				}
				parts = append(parts, p)
			}
			return strings.ToLower(op) + "(" + strings.Join(parts, ", ") + ")", nil
		}
		lit, ok := e.(*ast.CompositeLit)
		if !ok || len(lit.Elts) != 0 {
			return "", diag(fs, e, "predicate", "unsupported predicate expression")
		}
		typ := lit.Type
		if index, ok := typ.(*ast.IndexExpr); ok { // Typed<Name>Predicate[*T]{}
			typ = index.X
		}
		name := strings.TrimPrefix(qualified(typ), "sigs.k8s.io/controller-runtime/pkg/predicate.")
		switch strings.TrimPrefix(name, "Typed") {
		case "GenerationChangedPredicate":
			return "generationChanged", nil
		case "ResourceVersionChangedPredicate":
			return "resourceVersionChanged", nil
		case "LabelChangedPredicate":
			return "labelChanged", nil
		case "AnnotationChangedPredicate":
			return "annotationChanged", nil
		}
		return "", diag(fs, e, "predicate", "unsupported predicate "+qualified(typ))
	}
	// parseOptions reads per-watch builder options; only WithPredicates is supported.
	parseOptions := func(args []ast.Expr) ([]string, error) {
		predicates := []string{}
		for _, arg := range args {
			opt, ok := arg.(*ast.CallExpr)
			if !ok || qualified(opt.Fun) != "sigs.k8s.io/controller-runtime/pkg/builder.WithPredicates" || len(opt.Args) == 0 || opt.Ellipsis.IsValid() {
				return nil, diag(fs, arg, "option", "unsupported watch option")
			}
			for _, arg := range opt.Args {
				p, err := parsePredicate(arg)
				if err != nil {
					return nil, err
				}
				predicates = append(predicates, p)
			}
		}
		return predicates, nil
	}
	// newRule starts a self-mapped rule for the watched object e at the builder call sel.
	newRule := func(sel *ast.Ident, e ast.Expr, predicates []string) (Rule, error) {
		name, r, err := resource(e)
		if err != nil {
			return Rule{}, err
		}
		return Rule{Resource: r, GoType: name, Unstructured: name == "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured.Unstructured", Mapping: "self", Line: fs.Position(sel.Pos()).Line, NamePath: []string{"Name"}, Predicates: predicates}, nil
	}
	// managerCall matches mgr.<method>() with no arguments.
	managerCall := func(e ast.Expr, method string) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		return ok && isName(sel.X, managerName) && sel.Sel.Name == method
	}
	// parseHandler sets the key mapping of rule from a standard event handler:
	// a local map function, the object itself, or an owner reference.
	parseHandler := func(e ast.Expr, rule *Rule) error {
		if lit, ok := e.(*ast.CompositeLit); ok {
			if qualified(lit.Type) != "sigs.k8s.io/controller-runtime/pkg/handler.EnqueueRequestForObject" || len(lit.Elts) != 0 {
				return diag(fs, e, "handler", "unsupported watch handler")
			}
			return nil // the rule already maps to the object itself
		}
		h, ok := e.(*ast.CallExpr)
		if !ok || h.Ellipsis.IsValid() {
			return diag(fs, e, "handler", "unsupported watch handler")
		}
		switch qualified(h.Fun) {
		case "sigs.k8s.io/controller-runtime/pkg/handler.EnqueueRequestsFromMapFunc":
			if len(h.Args) != 1 {
				return diag(fs, e, "handler", "unsupported watch handler")
			}
			m := mapper{fs: fs, f: f, imports: imports, qualified: qualified, constant: constant, resources: resources}
			switch arg := h.Args[0].(type) {
			case *ast.Ident:
				m.fn = goflow.FindMethod(f, "", arg.Name)
				rule.Mapping = arg.Name
			case *ast.SelectorExpr:
				if !isName(arg.X, receiverName) {
					return diag(fs, arg, "handler", "mapping must name a local function or a method of the receiver")
				}
				m.fn = findMethod(f, fn.Recv.List[0].Type, arg.Sel.Name)
				rule.Mapping = arg.Sel.Name
			default:
				return diag(fs, h.Args[0], "handler", "mapping must name a local function or a method of the receiver")
			}
			return m.extract(rule)
		case "sigs.k8s.io/controller-runtime/pkg/handler.EnqueueRequestForOwner":
			if len(h.Args) < 3 || len(h.Args) > 4 || !managerCall(h.Args[0], "GetScheme") || !managerCall(h.Args[1], "GetRESTMapper") {
				return diag(fs, e, "handler", "expected EnqueueRequestForOwner(mgr.GetScheme(), mgr.GetRESTMapper(), owner, ...)")
			}
			_, owner, err := resource(h.Args[2])
			if err != nil {
				return err
			}
			rule.Mapping, rule.NamePath, rule.OwnerKind, rule.Owner = "owner", nil, owner.Kind, &owner
			if len(h.Args) == 4 {
				opt, ok := h.Args[3].(*ast.CallExpr)
				if !ok || qualified(opt.Fun) != "sigs.k8s.io/controller-runtime/pkg/handler.OnlyControllerOwner" || len(opt.Args) != 0 {
					return diag(fs, h.Args[3], "handler", "unsupported owner handler option")
				}
				rule.OnlyController = true
			}
			return nil
		}
		return diag(fs, e, "handler", "unsupported watch handler")
	}
	visit = func(e ast.Expr) error {
		call, ok := e.(*ast.CallExpr)
		if !ok || call.Ellipsis.IsValid() {
			return diag(fs, e, "builder", "unsupported watch builder expression")
		}
		if qualified(call.Fun) == "sigs.k8s.io/controller-runtime.NewControllerManagedBy" {
			if len(call.Args) != 1 || !isName(call.Args[0], managerName) {
				return diag(fs, call, "NewControllerManagedBy", "unsupported manager arguments")
			}
			return nil
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return diag(fs, call, "builder", "unsupported builder call")
		}
		if err := visit(sel.X); err != nil {
			return err
		}
		switch sel.Sel.Name {
		case "Complete":
			if len(call.Args) != 1 || e != ret.Results[0] || !isName(call.Args[0], receiverName) {
				return diag(fs, sel.Sel, "Complete", "Complete must terminate setup with its receiver")
			}
		case "Named":
			if len(call.Args) != 1 {
				return diag(fs, sel.Sel, "Named", "Named takes exactly one controller name")
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return diag(fs, call.Args[0], "Named", "controller name must be a string literal")
			}
			name, err := strconv.Unquote(lit.Value)
			if err != nil {
				return err
			}
			if name == "" {
				return diag(fs, call.Args[0], "Named", "controller name must not be empty")
			}
			if out.Name != "" {
				return diag(fs, sel.Sel, "Named", "duplicate controller name")
			}
			out.Name = name
		case "For":
			if len(call.Args) < 1 {
				return diag(fs, sel.Sel, "For", "incomplete watch")
			}
			if primary {
				return diag(fs, sel.Sel, "For", "duplicate primary watch")
			}
			if len(out.Rules) > 0 {
				return diag(fs, sel.Sel, "For", "the primary For watch must precede other watches")
			}
			predicates, err := parseOptions(call.Args[1:])
			if err != nil {
				return err
			}
			rule, err := newRule(sel.Sel, call.Args[0], predicates)
			if err != nil {
				return err
			}
			primary, primaryResource = true, rule.Resource
			out.Rules = append(out.Rules, rule)
		case "Owns":
			if len(call.Args) < 1 {
				return diag(fs, sel.Sel, "Owns", "incomplete watch")
			}
			if !primary {
				return diag(fs, sel.Sel, "Owns", "Owns must follow the primary For watch")
			}
			predicates, err := parseOptions(call.Args[1:])
			if err != nil {
				return err
			}
			rule, err := newRule(sel.Sel, call.Args[0], predicates)
			if err != nil {
				return err
			}
			// Owns enqueues the controlling owner reference of the primary kind.
			owner := primaryResource
			rule.Mapping, rule.NamePath, rule.OwnerKind, rule.Owner, rule.OnlyController = "owner", nil, owner.Kind, &owner, true
			out.Rules = append(out.Rules, rule)
		case "Watches":
			if len(call.Args) < 2 {
				return diag(fs, sel.Sel, "Watches", "incomplete watch")
			}
			predicates, err := parseOptions(call.Args[2:])
			if err != nil {
				return err
			}
			rule, err := newRule(sel.Sel, call.Args[0], predicates)
			if err != nil {
				return err
			}
			if err := parseHandler(call.Args[1], &rule); err != nil {
				return err
			}
			out.Rules = append(out.Rules, rule)
		case "WatchesRawSource":
			if len(call.Args) != 1 {
				return diag(fs, sel.Sel, "WatchesRawSource", "WatchesRawSource takes exactly one source")
			}
			src, ok := call.Args[0].(*ast.CallExpr)
			if !ok || src.Ellipsis.IsValid() || qualified(src.Fun) != "sigs.k8s.io/controller-runtime/pkg/source.Kind" || len(src.Args) < 3 {
				return diag(fs, call.Args[0], "WatchesRawSource", "expected source.Kind(mgr.GetCache(), object, handler, predicates...)")
			}
			if !managerCall(src.Args[0], "GetCache") {
				return diag(fs, src.Args[0], "WatchesRawSource", "raw source must read the manager cache")
			}
			predicates := []string{}
			for _, arg := range src.Args[3:] {
				p, err := parsePredicate(arg)
				if err != nil {
					return err
				}
				predicates = append(predicates, p)
			}
			rule, err := newRule(sel.Sel, src.Args[1], predicates)
			if err != nil {
				return err
			}
			// A typed object handler must be instantiated with the watched type.
			if lit, ok := src.Args[2].(*ast.CompositeLit); ok {
				if index, ok := lit.Type.(*ast.IndexExpr); ok {
					ptr, isPtr := index.Index.(*ast.StarExpr)
					if qualified(index.X) != "sigs.k8s.io/controller-runtime/pkg/handler.TypedEnqueueRequestForObject" || len(lit.Elts) != 0 || !isPtr || qualified(ptr.X) != rule.GoType {
						return diag(fs, src.Args[2], "handler", "unsupported typed watch handler")
					}
					out.Rules = append(out.Rules, rule)
					return nil
				}
			}
			if err := parseHandler(src.Args[2], &rule); err != nil {
				return err
			}
			out.Rules = append(out.Rules, rule)
		case "WithOptions":
			if len(call.Args) != 1 {
				return diag(fs, sel.Sel, "WithOptions", "WithOptions takes exactly one controller.Options literal")
			}
			if out.Options != nil {
				return diag(fs, sel.Sel, "WithOptions", "duplicate controller options")
			}
			if isName(call.Args[0], optionsName) {
				// The caller chooses the options; the project declaration
				// supplies the worker count. Record that they were passed.
				out.Options = map[string]string{}
				return nil
			}
			options, err := parseOptionsLiteral(fs, call.Args[0], qualified)
			if err != nil {
				return err
			}
			out.Options = options
		case "WithEventFilter":
			if len(call.Args) != 1 {
				return diag(fs, sel.Sel, "WithEventFilter", "invalid global predicate")
			}
			p, err := parsePredicate(call.Args[0])
			if err != nil {
				return err
			}
			globalPredicates = append(globalPredicates, p)
		default:
			return diag(fs, sel.Sel, sel.Sel.Name, "unsupported builder operation")
		}
		return nil
	}
	outer, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		return out, diag(fs, ret, "Complete", "missing Complete")
	}
	sel, ok := outer.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Complete" {
		return out, diag(fs, outer, "Complete", "missing Complete")
	}
	if err = visit(ret.Results[0]); err != nil {
		return out, err
	}
	if len(usedObjects) != len(objects) {
		return out, diag(fs, fn.Body, "watch-object", "unused unstructured watch object")
	}
	if !primary {
		return out, diag(fs, ret, "For", "primary For watch required")
	}
	for i := range out.Rules {
		out.Rules[i].Predicates = append(out.Rules[i].Predicates, globalPredicates...)
	}
	return out, nil
}

// parseOptionsLiteral reads a keyed controller.Options composite literal.
// MaxConcurrentReconciles must be an int literal and RateLimiter records only
// its presence; other fields are kept when literal and diagnosed by name
// otherwise, since their runtime values cannot be summarized.
func parseOptionsLiteral(fs *token.FileSet, e ast.Expr, qualified func(ast.Expr) string) (map[string]string, error) {
	lit, ok := e.(*ast.CompositeLit)
	if !ok || qualified(lit.Type) != "sigs.k8s.io/controller-runtime/pkg/controller.Options" {
		return nil, diag(fs, e, "WithOptions", "expected a controller.Options literal")
	}
	options := map[string]string{}
	for _, element := range lit.Elts {
		kv, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return nil, diag(fs, element, "WithOptions", "controller options require keyed fields")
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			return nil, diag(fs, kv.Key, "WithOptions", "invalid controller option field")
		}
		name := strings.ToLower(key.Name[:1]) + key.Name[1:]
		if _, seen := options[name]; seen {
			return nil, diag(fs, key, "WithOptions", "duplicate controller option field "+key.Name)
		}
		if key.Name == "RateLimiter" {
			options[name] = "true"
			continue
		}
		value, ok := literalValue(kv.Value)
		if !ok || (key.Name == "MaxConcurrentReconciles" && !isIntLiteral(kv.Value)) {
			return nil, diag(fs, kv.Value, "WithOptions", "controller option "+key.Name+" must be a literal")
		}
		options[name] = value
	}
	return options, nil
}

// literalValue returns the value of a basic literal or boolean identifier.
func literalValue(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
		return v.Value, true
	case *ast.Ident:
		return v.Name, v.Name == "true" || v.Name == "false"
	}
	return "", false
}

func isIntLiteral(e ast.Expr) bool {
	v, ok := e.(*ast.BasicLit)
	return ok && v.Kind == token.INT
}

// diag reports an unsupported construct at the position of n.
func diag(fs *token.FileSet, n ast.Node, construct, reason string) error {
	return goflow.NewDiagnostic(fs, n, construct, reason)
}
