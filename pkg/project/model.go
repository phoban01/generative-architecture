package project

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/module"
)

// identifier is the form of controller, effect and local names: they become
// model and LikeC4 identifiers.
var identifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// Controller declares, for one discovered reconciler, the facts its model
// needs that neither the source nor the Abstraction document carries
// (ADOPT-1). arch generate fails when a discovered controller has no
// declaration.
type Controller struct {
	// Receiver is the Go type name of the reconciler, as arch extract
	// records it.
	Receiver string `yaml:"receiver"`
	// Name is the controller's name in the runtime model.
	Name string `yaml:"name"`
	// Workers is the number of concurrent reconciles; RetryTicks is the
	// delay, in model ticks, before a failed key is retried.
	Workers int `yaml:"workers"`
	// Queue is the native work queue: priority (the default, controller-
	// runtime's priority queue) or fifo (client-go's rate-limited queue).
	Queue      string `yaml:"queue,omitempty"`
	RetryTicks int    `yaml:"retryTicks"`
	// AfterTicks is the delay, in model ticks, of a requeue the reconciler
	// asks for with RequeueAfter; one tick is one second of the delay. It
	// defaults to RetryTicks.
	AfterTicks int `yaml:"afterTicks,omitempty"`
	// Key is the abstraction object the reconcile request addresses.
	Key string `yaml:"key"`
	// Effects names the effect of each client method the reconciler calls.
	Effects []ClientEffect `yaml:"effects"`
	// ObjectKeys maps the symbol of a key field (package.Type.Field) to the
	// abstraction object it addresses. The reconcile request's key maps to
	// Key without a declaration. A client.ObjectKey literal needs no
	// declaration: its Name and Namespace resolve to constants through the
	// abstraction (a constant, an object's name or namespace, or a field
	// with one value) and address the object with that name.
	ObjectKeys map[string]string `yaml:"objectKeys,omitempty"`
	// Locals keeps a selected field of a Go object local in a declared
	// abstraction local: "<go local>.<json path>" maps to the local's name.
	Locals map[string]string `yaml:"locals,omitempty"`
	// Choices binds the text of a Go expression, as gofmt prints it, to
	// an abstraction local the environment chooses: a decision the
	// controller takes on time or on other values the model does not
	// compute (ADR-0012).
	Choices map[string]string `yaml:"choices,omitempty"`
	// Pure lists callees, <package path>.<Receiver>.<Method> or <package
	// path>.<Func>, that have no model effect, such as a clock the
	// controller reads. A pure call may appear inside a log statement.
	Pure []string `yaml:"pure,omitempty"`
	// Logging lists the import paths of packages whose calls only log, such
	// as a project's logger wrapper. Every call into them is dropped as a
	// logging call, and a local of a type they declare is a logger local.
	Logging []string `yaml:"logging,omitempty"`
	// Aliases maps a selection on a Go local, as gofmt prints it, to the
	// object local it holds: a scope's clusterScope.AWSCluster is the
	// awsCluster local (ADR-0015). Field reads, writes and calls through
	// the selection lower as if they named the local.
	Aliases map[string]string `yaml:"aliases,omitempty"`
	// Predicates summarizes the predicates of SetupWithManager the watch
	// extractor cannot read, by call: the qualified symbol of a package
	// function or the function expression of a receiver method as gofmt
	// prints it, mapped to pass, a standard predicate or a composition
	// (ADR-0014).
	Predicates map[string]string `yaml:"predicates,omitempty"`
	// Mappings summarizes map functions the same way, mapped to self, owner
	// or field:<Go path>.
	Mappings map[string]string `yaml:"mappings,omitempty"`
	// Outside lists the statements the model does not read, by their text
	// as gofmt prints it, with the model expressions their result locals
	// lower to (ADR-0013).
	Outside []OutsideStatement `yaml:"outside,omitempty"`
	// Replay configures the replay adapter (ADR-0016).
	Replay *Replay `yaml:"replay,omitempty"`
}

// Replay configures the replay adapter of a controller (ADR-0016). Clock
// names an exported field of the reconciler whose type is a clock
// interface, one with a Now() time.Time method; the adapter fills it with
// a clock that always reads Instant, an RFC 3339 time, so time-dependent
// decisions are the same on every run. Without a clock the controller
// reads the real time. Passthrough lists the kinds the controller reads
// that the model does not abstract, such as a credential its libraries
// resolve: the adapter's client serves them from declared manifests
// without observing the reads, and refuses a write to them.
type Replay struct {
	Clock       string        `yaml:"clock,omitempty"`
	Instant     string        `yaml:"instant,omitempty"`
	Passthrough []Passthrough `yaml:"passthrough,omitempty"`
	// Objects lists YAML base manifests of abstracted objects, relative to
	// the project document; a fixture starts from its manifest and applies
	// the initial values on top (ADR-0017).
	Objects []string `yaml:"objects,omitempty"`
}

// Passthrough is one kind the replay serves outside the model. Type is
// the Go type of the kind, <import path>.<Name>, which the reconciler's
// package imports; Objects are YAML manifests of that kind, relative to
// the project document, that exist before the replay.
type Passthrough struct {
	Type    string   `yaml:"type"`
	Objects []string `yaml:"objects,omitempty"`
}

// ClientEffect names the effect of one client method. Call is the method's
// symbol, <package path>.<Receiver>.<Method>. Consistency overrides the
// consistency the runtime profile derives from the receiver.
type ClientEffect struct {
	// Kind restricts the declaration to calls made with an object of that
	// kind; a declaration without a kind applies to every other kind the
	// call is made with. A call that reads several kinds declares one
	// effect per kind.
	Kind        string `yaml:"kind,omitempty"`
	Call        string `yaml:"call"`
	Effect      string `yaml:"effect"`
	Consistency string `yaml:"consistency,omitempty"`
	// Shape names a library summary for a helper that is not a client
	// method (ADR-0015): ownerRead for a function that reads the object the
	// argument's owner reference names, such as cluster-api's
	// util.GetOwnerCluster, whose result is that object or nil.
	Shape string `yaml:"shape,omitempty"`
	// Object names the Go local a write addresses when no argument does,
	// such as the object a scope's Close patches. Such a call names no
	// client method, so Operation says what it does: update, create,
	// delete or mergePatch, a whole-object merge patch with no version
	// precondition. Operation alone declares a helper method with an object
	// argument, such as the Cluster API patch helper's Patch(ctx, obj).
	Object    string `yaml:"object,omitempty"`
	Operation string `yaml:"operation,omitempty"`
}

// Shapes are the helper shapes an effect may declare.
var Shapes = map[string]bool{"ownerRead": true, "pausedCondition": true}

// Symbol splits Call into its package path, receiver type and method.
func (e ClientEffect) Symbol() (pkg, receiver, method string, err error) {
	if e.Shape != "" {
		// A shaped helper is a function, <package path>.<Func>, or a method.
		return PureSymbol(e.Call)
	}
	slash := strings.LastIndex(e.Call, "/")
	parts := strings.Split(e.Call[slash+1:], ".")
	if len(parts) != 3 || parts[0] == "" || !identifier.MatchString(parts[1]) || !identifier.MatchString(parts[2]) {
		return "", "", "", fmt.Errorf("call %q must be <package path>.<Receiver>.<Method>", e.Call)
	}
	return e.Call[:slash+1] + parts[0], parts[1], parts[2], nil
}

// validateModel checks the declarations arch generate consumes.
func (s Spec) validateModel() error {
	if s.Abstraction != "" {
		if err := relativePath("abstraction", s.Abstraction); err != nil {
			return err
		}
	}
	if s.Runtime.MaxTicks < 0 {
		return fmt.Errorf("runtime.maxTicks must be positive, got %d", s.Runtime.MaxTicks)
	}
	if len(s.Controllers) > 0 {
		if s.Abstraction == "" {
			return fmt.Errorf("controllers are declared but no abstraction document is named")
		}
		if s.Runtime.MaxTicks == 0 {
			return fmt.Errorf("controllers are declared but runtime.maxTicks is not set")
		}
	}
	receivers, names := map[string]bool{}, map[string]bool{}
	for i, c := range s.Controllers {
		at := fmt.Sprintf("controllers[%d]", i)
		if !identifier.MatchString(c.Receiver) || !identifier.MatchString(c.Name) {
			return fmt.Errorf("%s: receiver %q and name %q must be identifiers", at, c.Receiver, c.Name)
		}
		if receivers[c.Receiver] || names[c.Name] {
			return fmt.Errorf("%s: receiver %s or name %s declared twice", at, c.Receiver, c.Name)
		}
		receivers[c.Receiver], names[c.Name] = true, true
		if c.Queue != "" && c.Queue != "fifo" && c.Queue != "priority" {
			return fmt.Errorf("%s: queue %q must be fifo or priority", at, c.Queue)
		}
		if c.Workers <= 0 || c.RetryTicks <= 0 {
			return fmt.Errorf("%s: workers and retryTicks must be positive, got %d and %d", at, c.Workers, c.RetryTicks)
		}
		if c.AfterTicks < 0 {
			return fmt.Errorf("%s: afterTicks must not be negative, got %d", at, c.AfterTicks)
		}
		if c.Key == "" {
			return fmt.Errorf("%s: key must name the abstraction object the reconcile request addresses", at)
		}
		if len(c.Effects) == 0 {
			return fmt.Errorf("%s: at least one client effect is required", at)
		}
		calls := map[string]bool{}
		for _, e := range c.Effects {
			if _, _, _, err := e.Symbol(); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			if calls[e.Call+" "+e.Kind] {
				return fmt.Errorf("%s: call %s declared twice for kind %q", at, e.Call, e.Kind)
			}
			calls[e.Call+" "+e.Kind] = true
			if !identifier.MatchString(e.Effect) {
				return fmt.Errorf("%s: effect %q of %s must be an identifier", at, e.Effect, e.Call)
			}
			switch e.Consistency {
			case "", "cached", "direct":
			default:
				return fmt.Errorf("%s: consistency %q of %s must be cached or direct", at, e.Consistency, e.Call)
			}
		}
		for symbol, object := range c.ObjectKeys {
			if strings.Count(symbol[strings.LastIndex(symbol, "/")+1:], ".") != 2 || object == "" {
				return fmt.Errorf("%s: object key %q must be <package path>.<Type>.<Field> and name an object", at, symbol)
			}
		}
		for local, name := range c.Locals {
			if !strings.Contains(local, ".") || !identifier.MatchString(name) {
				return fmt.Errorf("%s: local %q must be <go local>.<json path> and map to an identifier, got %q", at, local, name)
			}
		}
		for call, summary := range c.Predicates {
			if strings.TrimSpace(call) == "" || strings.TrimSpace(summary) == "" {
				return fmt.Errorf("%s: predicate %q must map a call to a summary, got %q", at, call, summary)
			}
		}
		for call, summary := range c.Mappings {
			if strings.TrimSpace(call) == "" || summary != "self" && summary != "owner" && !strings.HasPrefix(summary, "field:") {
				return fmt.Errorf("%s: mapping %q must map a call to self, owner or field:<Go path>, got %q", at, call, summary)
			}
		}
		for selection, local := range c.Aliases {
			if !strings.Contains(selection, ".") || !identifier.MatchString(local) {
				return fmt.Errorf("%s: alias %q must be <go local>.<Field> and map to an identifier, got %q", at, selection, local)
			}
		}
		for expression, local := range c.Choices {
			if strings.TrimSpace(expression) == "" || !identifier.MatchString(local) {
				return fmt.Errorf("%s: choice %q must be a Go expression and map to an identifier, got %q", at, expression, local)
			}
		}
		statements := map[string]bool{}
		for _, o := range c.Outside {
			if strings.TrimSpace(o.Statement) == "" {
				return fmt.Errorf("%s: an outside statement needs its Go text", at)
			}
			if statements[o.Statement] {
				return fmt.Errorf("%s: outside statement %q listed twice", at, o.Statement)
			}
			statements[o.Statement] = true
			for local, value := range o.Results {
				if !identifier.MatchString(local) || strings.TrimSpace(value) == "" {
					return fmt.Errorf("%s: outside statement %q: result %q must be an identifier bound to an expression, got %q", at, o.Statement, local, value)
				}
			}
		}
		if r := c.Replay; r != nil {
			if r.Clock == "" && r.Instant == "" && len(r.Passthrough) == 0 && len(r.Objects) == 0 {
				return fmt.Errorf("%s: replay declares nothing; name a clock field and its instant, a passthrough kind or a base manifest", at)
			}
			if r.Clock != "" && !identifier.MatchString(r.Clock) {
				return fmt.Errorf("%s: replay clock %q must be a field name", at, r.Clock)
			}
			if r.Clock == "" && r.Instant != "" {
				return fmt.Errorf("%s: replay instant needs a clock field to read it", at)
			}
			if _, err := time.Parse(time.RFC3339Nano, r.Instant); r.Clock != "" && err != nil {
				return fmt.Errorf("%s: replay instant %q must be an RFC 3339 time: %v", at, r.Instant, err)
			}
			for _, file := range r.Objects {
				if file == "" || filepath.IsAbs(file) {
					return fmt.Errorf("%s: replay object %q must be a path relative to the project document", at, file)
				}
			}
			for _, p := range r.Passthrough {
				dot := strings.LastIndex(p.Type, ".")
				if dot <= 0 || dot == len(p.Type)-1 || strings.Contains(p.Type[dot+1:], "/") || !identifier.MatchString(p.Type[dot+1:]) {
					return fmt.Errorf("%s: replay passthrough type %q must be <import path>.<Name>", at, p.Type)
				}
				if err := module.CheckImportPath(p.Type[:dot]); err != nil {
					return fmt.Errorf("%s: replay passthrough type %q: %w", at, p.Type, err)
				}
			}
		}
		for _, symbol := range c.Pure {
			if _, _, _, err := PureSymbol(symbol); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
		}
		for _, pkg := range c.Logging {
			if err := module.CheckImportPath(pkg); err != nil {
				return fmt.Errorf("%s: logging package: %w", at, err)
			}
		}
	}
	for _, object := range sortedNames(s.Initial) {
		if strings.TrimSpace(s.Initial[object]) == "" {
			return fmt.Errorf("initial value of object %s is empty", object)
		}
	}
	return nil
}

func relativePath(field, rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(strings.ReplaceAll(rel, `\`, "/"), "../") {
		return fmt.Errorf("%s: path %q must be relative to the document and inside its directory", field, rel)
	}
	return nil
}

// Controller returns the declaration for a receiver type name.
func (s Spec) Controller(receiver string) (Controller, bool) {
	for _, c := range s.Controllers {
		if c.Receiver == receiver {
			return c, true
		}
	}
	return Controller{}, false
}

// Selects reports whether a file, given relative to the module root with
// slashes, lies in one of the selected packages: in the directory of a
// plain pattern, or under the directory of a pattern ending in /... .
func (s Spec) Selects(file string) bool {
	dir := "."
	if i := strings.LastIndex(file, "/"); i >= 0 {
		dir = file[:i]
	}
	for _, pattern := range s.Packages {
		tree := strings.HasSuffix(pattern, "/...")
		pd := strings.TrimPrefix(strings.TrimSuffix(pattern, "/..."), "./")
		if pd == "." && tree {
			return true
		}
		if dir == pd || tree && strings.HasPrefix(dir, pd+"/") {
			return true
		}
	}
	return false
}

func sortedNames(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PureSymbol parses a pure callee: <package path>.<Receiver>.<Method> for a
// method, <package path>.<Func> for a function (receiver empty).
func PureSymbol(symbol string) (pkg, receiver, method string, err error) {
	slash := strings.LastIndex(symbol, "/")
	parts := strings.Split(symbol[slash+1:], ".")
	switch {
	case len(parts) == 3 && parts[0] != "" && identifier.MatchString(parts[1]) && identifier.MatchString(parts[2]):
		return symbol[:slash+1] + parts[0], parts[1], parts[2], nil
	case len(parts) == 2 && parts[0] != "" && identifier.MatchString(parts[1]):
		return symbol[:slash+1] + parts[0], "", parts[1], nil
	}
	return "", "", "", fmt.Errorf("pure callee %q must be <package path>.<Receiver>.<Method> or <package path>.<Func>", symbol)
}

// OutsideStatement declares a statement outside the model. Statement is
// its Go text as gofmt prints it. Results maps a local the statement
// defines to the model expression every use of it lowers to: an
// abstraction local the environment chooses, another model symbol or a
// literal. A local the map leaves out is opaque.
type OutsideStatement struct {
	Statement string            `yaml:"statement"`
	Results   map[string]string `yaml:"results,omitempty"`
}
