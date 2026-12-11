package adaptergen

import (
	"fmt"
	"go/types"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phoban01/generative-architecture/pkg/ir"
)

// ReplayType registers the Go type of one resource in the replay's scheme.
type ReplayType struct {
	Import   string
	Name     string
	Resource ir.GVK
	// ClusterScoped marks a kind without a namespace; the REST mapper of
	// the fake API scopes it so (ADR-0017).
	ClusterScoped bool
}

// ReplayObject is a fixture object that exists before a replay starts, with
// the initial value of each selected field. Cached marks an object the
// controller reads through its informer cache: the replay keeps a copy in a
// separate cache that only environment deliveries update. Listed marks an
// object that is in that cache only because a cached List returns it.
type ReplayObject struct {
	Resource  ir.GVK
	Namespace string
	Name      string
	Fields    []ReplayValue
	Cached    bool
	// Listed marks an object a cached List returns: the replay keeps a copy
	// in the cache so the list sees it, but nothing projects or delivers
	// that copy, as the model reads only its existence (ADR-0011).
	Listed bool
	// Manifest is a YAML base manifest the object starts from; the fields
	// apply on top of it (ADR-0017).
	Manifest string
}

// ReplayIndex registers a field index on the replay's client: a List of
// Resource with a field selector on Field returns the objects whose
// controller owner reference names the selected name and has kind
// OwnerKind, as the list summary assumes (pkg/summaries/data/README.md).
type ReplayIndex struct {
	Resource  ir.GVK
	Field     string
	OwnerKind string
}

// ReplayValue is the initial value of one field: a Go literal of Type
// (string, bool or int), rendered as the Go expression Literal.
type ReplayValue struct {
	Path    []string
	Type    string
	Literal string
	// Keyed says how the value lives in a list of the object (ADR-0017).
	Keyed KeyedField
}

// Field kinds of a replay reconciler: how the replay fills each struct
// field of the reconciler.
const (
	// ReplayClient is a client.Client: the manager's client, reading the
	// cache and writing the API.
	ReplayClient = "client"
	// ReplayReader is a client.Reader that reads the API.
	ReplayReader = "reader"
	// ReplayKey is a client.ObjectKey that addresses an abstraction object.
	ReplayKey = "key"
	// ReplayClock is a clock interface (Now() time.Time) the replay fills
	// with a fixed instant, ReplayMain.Clock (ADR-0016).
	ReplayClock = "clock"
	// ReplayScheme is the *runtime.Scheme of the replay.
	ReplayScheme = "scheme"
	// ReplayRecorder is a record.EventRecorder the replay fills with a
	// recorder that drops every event.
	ReplayRecorder = "recorder"
)

// ReplayField is one struct field of the reconciler and how the replay
// fills it. Key is set for a ReplayKey field.
type ReplayField struct {
	Name string
	Kind string
	Key  ir.ObjectRef
}

// ReplayShape names a helper shape effect of the model (ADR-0017).
type ReplayShape struct {
	Effect, Shape string
}

// ReplayMain describes the replay program of one controller: the scheme,
// the fixtures, the reconciler and the worker that drives it. The
// generated program takes the generated model, replays each trace it is
// given through the implementation and prints one JSON result per trace.
type ReplayMain struct {
	Types   []ReplayType
	Objects []ReplayObject
	Indexes []ReplayIndex
	// Gates route the external effects of Go interfaces the reconciler
	// holds through the gate, Unobserved names the external effects no
	// gate reaches, and Passthrough lists the kinds the client serves
	// outside the model (ADR-0016).
	Gates       []ReplayGate
	Unobserved  []string
	Passthrough []ReplayPassthrough
	// Shapes names the effects that are helper shapes of the summaries
	// library: the replay groups the inner calls of one invocation into one
	// effect and classifies them together (ADR-0017).
	Shapes     []ReplayShape
	Reconciler struct {
		Import string
		Name   string
		Fields []ReplayField
	}
	// Actor is the effect actor the observer reports; empty for a model
	// of one controller.
	Actor string
	// Key is the reconcile request the worker serves.
	Key ir.ObjectRef
	// RetryTicks is the worker's retry delay; Queue is its native queue
	// kind, fifo or priority (the default when empty).
	RetryTicks int
	Queue      string
	// Contained selects a contained replay (ADR-0016): the trace schedules
	// the environment and the controller takes its own path, which the
	// model must admit. Begin is the event that starts an invocation and
	// Finish lists the finish events, one per result of the controller.
	Contained bool
	Begin     string
	Finish    []string
	// Clock is the instant a ReplayClock field reads; required when the
	// reconciler has one.
	Clock time.Time
}

// ReplayGate routes the external effects of one Go interface through the
// gate (ADR-0016): each of Fields holds the interface, or a function
// returning it, and the adapter fills it with the generated proxy over
// the generated stub, so a released call performs nothing real. The
// proxy and the stub are generated into the main package by
// GenerateInterfaceProxy and GenerateInterfaceStub; the fields are set by
// the function GenerateReplayInject emits into the reconciler's package.
type ReplayGate struct {
	Iface  *types.Named
	Fields []ReplayGateField
}

// ReplayGateField is a reconciler field a gate fills. Type is the field's
// type: the interface, or a function whose one result is the interface.
type ReplayGateField struct {
	Name string
	Type types.Type
}

// ReplayPassthrough is a kind the controller reads that the model does
// not abstract, such as a credential the controller's library resolves.
// The client serves it from Objects, YAML manifests, without observing
// the reads, and refuses a write to it. The Go type is registered in
// the scheme with its list type.
type ReplayPassthrough struct {
	Import        string
	Name          string
	Resource      ir.GVK
	Objects       []string
	ClusterScoped bool
}

// InjectFunc is the function GenerateReplayInject emits.
const InjectFunc = "ArchReplayInject"

type replayImport struct{ Alias, Path string }

type replayObject struct {
	Resource        ir.GVK
	Namespace, Name string
	Manifest        string
	Fields          []ReplayValue
	Cached          bool
	Listed          bool
	Variable        string
}

type replayField struct {
	Name, Value string
}

type replayData struct {
	Imports []replayImport
	Types   []struct{ GV, Expr, Object, GVK, Scope string }
	Objects []replayObject
	Indexes []struct{ Type, Field, OwnerKind string }
	Cache   bool
	// HasManifests is set when an object starts from a base manifest.
	HasManifests bool
	// KeyedFixtures is set when a fixture sets a keyed field.
	KeyedFixtures bool
	Reconciler    string
	Fields        []replayField
	Actor         string
	Key           ir.ObjectRef
	RetryTicks    int
	Queue         string
	Contained     bool
	Shapes        []ReplayShape
	Begin         string
	Finish        []string
	HasClock      bool
	ClockSec      int64
	ClockNsec     int64
	ClockText     string
	HasRecorder   bool
	// ReconcilerPkg and Injections call the inject function with the
	// gate values; Unobserved and Passthrough feed the schedule and the
	// client.
	ReconcilerPkg string
	Injections    []string
	Unobserved    []string
	Passthrough   []struct{ GV, Expr, GVK, Scope string }
	Fixtures      []string
}

// GenerateReplayMain emits a main package that replays traces through the
// controller r describes, with the projection, environment, gating and
// runtime files of the same package (GenerateReaderProjection,
// GenerateReaderValueEnvironment, GenerateBoundaryGating and
// GenerateRuntime with pkg "main"). The program takes -model, the
// generated TransitionModel, and the ITF traces to replay as arguments. For
// each trace it prints a JSON line: the trace name, the steps replayed, the
// event coverage and, when the replay failed, the failure's category, step,
// event and message. It builds its fixtures from the scheme and objects,
// wires the reconciler as a controller-runtime manager would, and never
// consults expected model state beyond the model it checks against.
func GenerateReplayMain(pkg string, r ReplayMain) ([]byte, error) {
	if err := validPackage(pkg); err != nil {
		return nil, err
	}
	if r.Reconciler.Import == "" || r.Reconciler.Name == "" {
		return nil, fmt.Errorf("replay: the reconciler needs an import path and a type name")
	}
	if r.Key.Name == "" {
		return nil, fmt.Errorf("replay: the reconcile key needs a name")
	}
	if len(r.Types) == 0 {
		return nil, fmt.Errorf("replay: at least one resource type is required")
	}
	aliases := map[string]string{}
	var imports []replayImport
	alias := func(path string) string {
		if a, ok := aliases[path]; ok {
			return a
		}
		a := fmt.Sprintf("p%d", len(aliases))
		aliases[path] = a
		imports = append(imports, replayImport{Alias: a, Path: path})
		return a
	}
	if r.Queue != "" && r.Queue != "fifo" && r.Queue != "priority" {
		return nil, fmt.Errorf("replay: queue %q must be fifo or priority", r.Queue)
	}
	if r.Contained && (r.Begin == "" || len(r.Finish) == 0) {
		return nil, fmt.Errorf("replay: a contained replay needs the begin event and the finish events")
	}
	if len(r.Shapes) > 0 && !r.Contained {
		return nil, fmt.Errorf("a replay with helper shapes must be contained (ADR-0017)")
	}
	d := replayData{Reconciler: alias(r.Reconciler.Import) + "." + r.Reconciler.Name, Actor: r.Actor, Key: r.Key, RetryTicks: r.RetryTicks, Queue: r.Queue, Contained: r.Contained, Begin: r.Begin, Finish: r.Finish, Shapes: r.Shapes}
	if !r.Clock.IsZero() {
		d.HasClock, d.ClockSec, d.ClockNsec, d.ClockText = true, r.Clock.Unix(), int64(r.Clock.Nanosecond()), r.Clock.UTC().Format(time.RFC3339Nano)
	}
	seen := map[ir.GVK]bool{}
	for _, t := range r.Types {
		if t.Import == "" || t.Name == "" || t.Resource.Version == "" || t.Resource.Kind == "" {
			return nil, fmt.Errorf("replay: type %+v needs an import path, a name, a version and a kind", t)
		}
		if seen[t.Resource] {
			return nil, fmt.Errorf("replay: resource %s is registered twice", t.Resource)
		}
		seen[t.Resource] = true
		d.Types = append(d.Types, struct{ GV, Expr, Object, GVK, Scope string }{
			GV:    fmt.Sprintf("schema.GroupVersion{Group: %s, Version: %s}", strconv.Quote(t.Resource.Group), strconv.Quote(t.Resource.Version)),
			GVK:   gvkLiteral(t.Resource),
			Scope: restScope(t.ClusterScoped),
			// The list type is registered with the kind, so a List of the
			// kind resolves through the scheme (ADR-0011).
			Expr:   "&" + alias(t.Import) + "." + t.Name + "{}, &" + alias(t.Import) + "." + t.Name + "List{}",
			Object: "&" + alias(t.Import) + "." + t.Name + "{}",
		})
	}
	typeOf := map[ir.GVK]string{}
	for _, t := range r.Types {
		typeOf[t.Resource] = alias(t.Import) + "." + t.Name
	}
	for _, x := range r.Indexes {
		if x.Field == "" || x.OwnerKind == "" {
			return nil, fmt.Errorf("replay: index on %s needs a field and an owner kind", x.Resource)
		}
		if !seen[x.Resource] {
			return nil, fmt.Errorf("replay: index on %s, which is not a registered type", x.Resource)
		}
		d.Indexes = append(d.Indexes, struct{ Type, Field, OwnerKind string }{typeOf[x.Resource], x.Field, x.OwnerKind})
	}
	for i, o := range r.Objects {
		if !seen[o.Resource] {
			return nil, fmt.Errorf("replay: object %s/%s is of %s, which no type registers", o.Namespace, o.Name, o.Resource)
		}
		if o.Name == "" {
			return nil, fmt.Errorf("replay: object %d of %s has no name", i, o.Resource)
		}
		fields := make([]ReplayValue, 0, len(o.Fields))
		for _, f := range o.Fields {
			if len(f.Path) == 0 || f.Literal == "" {
				return nil, fmt.Errorf("replay: object %s/%s: a field needs a path and a literal", o.Namespace, o.Name)
			}
			switch f.Type {
			case "string":
				// An empty string is the projection of an absent field too, and
				// a typed field such as a time rejects it; leave it unset.
				if f.Literal == `""` {
					continue
				}
			case "bool", "int":
			case "list(string)":
				if f.Literal != "[]" {
					return nil, fmt.Errorf("replay: object %s/%s: list field %s starts as %s; a fixture list starts empty ([])", o.Namespace, o.Name, strings.Join(f.Path, "."), f.Literal)
				}
				continue
			default:
				return nil, fmt.Errorf("replay: object %s/%s: field %s has type %q; string, bool, int or list(string) expected", o.Namespace, o.Name, strings.Join(f.Path, "."), f.Type)
			}
			if f.Keyed.Keyed != "" {
				d.KeyedFixtures = true
			}
			fields = append(fields, f)
		}
		d.Cache = d.Cache || o.Cached || o.Listed
		d.HasManifests = d.HasManifests || o.Manifest != ""
		d.Objects = append(d.Objects, replayObject{Resource: o.Resource, Namespace: o.Namespace, Name: o.Name, Manifest: o.Manifest, Fields: fields, Cached: o.Cached, Listed: o.Listed, Variable: fmt.Sprintf("object%d", i)})
	}
	d.ReconcilerPkg = alias(r.Reconciler.Import)
	qual := func(p *types.Package) string { return alias(p.Path()) }
	proxies := map[string]bool{}
	for _, g := range r.Gates {
		if g.Iface == nil || g.Iface.Obj().Pkg() == nil {
			return nil, fmt.Errorf("replay: a gate needs a named interface of a package")
		}
		if _, ok := g.Iface.Underlying().(*types.Interface); !ok {
			return nil, fmt.Errorf("replay: gate type %s is not an interface", g.Iface.Obj().Name())
		}
		name := g.Iface.Obj().Name()
		if proxies[name] {
			return nil, fmt.Errorf("replay: two gates are named %s", name)
		}
		proxies[name] = true
		if len(g.Fields) == 0 {
			return nil, fmt.Errorf("replay: gate %s fills no field", name)
		}
		// The proxy embeds the stub: a released call performs nothing real,
		// and an ungated method of the interface returns zero values.
		proxy := fmt.Sprintf("%sProxy{%s: %sStub{}, Gate: a.gate, Context: ctx}", name, name, name)
		for _, f := range g.Fields {
			switch t := types.Unalias(f.Type).(type) {
			case *types.Signature:
				if t.Results().Len() != 1 || !types.Identical(t.Results().At(0).Type(), g.Iface) {
					return nil, fmt.Errorf("replay: field %s is a function that does not return %s", f.Name, name)
				}
				params := make([]string, t.Params().Len())
				for i := range params {
					typ := t.Params().At(i).Type()
					if t.Variadic() && i == len(params)-1 {
						params[i] = "..." + types.TypeString(typ.(*types.Slice).Elem(), qual)
					} else {
						params[i] = types.TypeString(typ, qual)
					}
				}
				d.Injections = append(d.Injections, fmt.Sprintf("func(%s) %s { return %s }", strings.Join(params, ", "), types.TypeString(g.Iface, qual), proxy))
			default:
				if !types.Identical(t, g.Iface) {
					return nil, fmt.Errorf("replay: field %s holds neither %s nor a function returning it", f.Name, name)
				}
				d.Injections = append(d.Injections, proxy)
			}
		}
	}
	d.Unobserved = append([]string(nil), r.Unobserved...)
	sort.Strings(d.Unobserved)
	for _, p := range r.Passthrough {
		if p.Import == "" || p.Name == "" || p.Resource.Version == "" || p.Resource.Kind == "" {
			return nil, fmt.Errorf("replay: passthrough %+v needs an import path, a name, a version and a kind", p)
		}
		if seen[p.Resource] {
			return nil, fmt.Errorf("replay: passthrough %s is a registered resource", p.Resource)
		}
		seen[p.Resource] = true
		d.Passthrough = append(d.Passthrough, struct{ GV, Expr, GVK, Scope string }{
			GV:    fmt.Sprintf("schema.GroupVersion{Group: %s, Version: %s}", strconv.Quote(p.Resource.Group), strconv.Quote(p.Resource.Version)),
			Scope: restScope(p.ClusterScoped),
			Expr:  "&" + alias(p.Import) + "." + p.Name + "{}, &" + alias(p.Import) + "." + p.Name + "List{}",
			GVK:   fmt.Sprintf("schema.GroupVersionKind{Group: %s, Version: %s, Kind: %s}", strconv.Quote(p.Resource.Group), strconv.Quote(p.Resource.Version), strconv.Quote(p.Resource.Kind)),
		})
		d.Fixtures = append(d.Fixtures, p.Objects...)
	}
	for _, f := range r.Reconciler.Fields {
		value := ""
		switch f.Kind {
		case ReplayClient:
			if d.Cache {
				value = `observer.Client(cr.SplitClient(api, cache), "cached")`
			} else {
				value = `observer.Client(api, "direct")`
			}
		case ReplayReader:
			value = `observer.Reader(api, "direct")`
			if len(r.Passthrough) > 0 {
				value = "passthroughReader{Reader: " + value + ", direct: api}"
			}
		case ReplayKey:
			if f.Key.Name == "" {
				return nil, fmt.Errorf("replay: key field %s names no object", f.Name)
			}
			value = fmt.Sprintf("client.ObjectKey{Namespace: %s, Name: %s}", strconv.Quote(f.Key.Namespace), strconv.Quote(f.Key.Name))
		case ReplayRecorder:
			d.HasRecorder = true
			value = "&record.FakeRecorder{}"
		case ReplayScheme:
			value = "scheme"
		case ReplayClock:
			if r.Clock.IsZero() {
				return nil, fmt.Errorf("replay: clock field %s needs the instant the clock reads", f.Name)
			}
			value = fmt.Sprintf("fixedClock{t: time.Unix(%d, %d).UTC()}", r.Clock.Unix(), r.Clock.Nanosecond())
		default:
			return nil, fmt.Errorf("replay: field %s has kind %q; client, reader, key, scheme, clock or recorder expected", f.Name, f.Kind)
		}
		if f.Kind == ReplayClient && len(r.Passthrough) > 0 {
			value = "passthroughClient{Client: " + value + ", direct: api}"
		}
		d.Fields = append(d.Fields, replayField{Name: f.Name, Value: value})
	}
	sort.Slice(d.Fields, func(i, j int) bool { return d.Fields[i].Name < d.Fields[j].Name })
	d.Imports = imports
	return render("replay", replayTemplate, struct {
		Package string
		replayData
	}{pkg, d})
}

const replayTemplate = Header + `

package {{.Package}}

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/phoban01/generative-architecture/pkg/conformance"
	cr "github.com/phoban01/generative-architecture/pkg/controllerruntime"
	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/krm"
	"github.com/phoban01/generative-architecture/pkg/model"
{{- if .KeyedFixtures}}
	"github.com/phoban01/generative-architecture/pkg/keyedfield"
{{- end}}
{{- if .Cache}}
	"github.com/phoban01/generative-architecture/pkg/replaycache"
{{- end}}
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
{{- if .HasRecorder}}
	"k8s.io/client-go/tools/record"
{{- end}}
{{- if .Passthrough}}
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
{{- end}}
{{- if or .Passthrough .HasManifests}}
	"sigs.k8s.io/yaml"
{{- end}}
{{range .Imports}}	{{.Alias}} {{q .Path}}
{{end}})

// replayResult is what the program prints for one trace.
type replayResult struct {
	Trace    string         ` + "`" + `json:"trace"` + "`" + `
	Steps    int            ` + "`" + `json:"steps"` + "`" + `
	Coverage map[string]int ` + "`" + `json:"coverage,omitempty"` + "`" + `
	Category string         ` + "`" + `json:"category,omitempty"` + "`" + `
	Step     int            ` + "`" + `json:"step,omitempty"` + "`" + `
	Event    string         ` + "`" + `json:"event,omitempty"` + "`" + `
	Message  string         ` + "`" + `json:"message,omitempty"` + "`" + `
	// Property names the violated property of a safety failure; Diverged
	// lists the observed variables whose projection differs from the
	// trace at the failing step of a conformance failure.
	Property string   ` + "`" + `json:"property,omitempty"` + "`" + `
	Diverged []string ` + "`" + `json:"diverged,omitempty"` + "`" + `
	// Pinned, Divergence, Exhausted and Free describe a contained replay
	// (ADR-0016): whether the controller took the path the trace fixed,
	// the step it left it at, the step the schedule stopped applying at
	// and the choice locals the run did not pin. Clock is the instant the
	// adapter's clock read.
	Pinned     bool     ` + "`" + `json:"pinned,omitempty"` + "`" + `
	Divergence int      ` + "`" + `json:"divergence,omitempty"` + "`" + `
	Exhausted  int      ` + "`" + `json:"exhausted,omitempty"` + "`" + `
	Free       []string ` + "`" + `json:"free,omitempty"` + "`" + `
	Clock      string   ` + "`" + `json:"clock,omitempty"` + "`" + `
	// Unobserved lists the external effects the replay cannot gate; their
	// outcomes are free.
	Unobserved []string ` + "`" + `json:"unobserved,omitempty"` + "`" + `
}

func main() {
	modelPath := flag.String("model", "", "the generated TransitionModel to replay against")
	timeout := flag.Duration("timeout", 30*time.Second, "time limit per trace")
	flag.Parse()
	if *modelPath == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: replay -model model.yaml trace.itf.json...")
		os.Exit(2)
	}
	var spec model.Spec
	if _, err := krm.Read(*modelPath, "TransitionModel", &spec); err != nil {
		fail(err)
	}
	m, err := model.Compile(spec)
	if err != nil {
		fail(err)
	}
	out := json.NewEncoder(os.Stdout)
	for _, path := range flag.Args() {
		r := replayResult{Trace: filepath.Base(path)}
		trace, err := conformance.ReadITF(path)
		if err != nil {
			r.Category, r.Message = string(conformance.CategoryTool), err.Error()
		} else {
			report, diverged, property, err := replayTrace(m, trace, *timeout)
			r.Diverged, r.Property = diverged, property
			r.Steps, r.Coverage = report.Steps, report.Coverage
			r.Pinned, r.Divergence, r.Exhausted, r.Free = report.Pinned, report.Divergence, report.Exhausted, report.Free
{{- if .Unobserved}}
			r.Unobserved = []string{ {{- range $i, $e := .Unobserved}}{{if $i}}, {{end}}{{q $e}}{{end -}} }
{{- end}}
{{- if .HasClock}}
			r.Clock = {{q .ClockText}}
{{- end}}
			if f, ok := conformance.AsFailure(err); ok {
				r.Category, r.Step, r.Event, r.Message = string(f.Category), f.Step, f.Event, f.Error()
			} else if err != nil {
				r.Category, r.Message = string(conformance.CategoryTool), err.Error()
			}
		}
		if err := out.Encode(r); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// replayTrace replays one trace through a fresh implementation. On a
// conformance failure it lists the observed variables that diverged at the
// failing step; on a safety failure it names the violated property.
func replayTrace(m *model.Compiled, trace conformance.Trace, timeout time.Duration) (conformance.Contained, []string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	a, err := newAdapter(ctx, m)
	if err != nil {
		return conformance.Contained{}, nil, "", err
	}
{{- if .Contained}}
	report, err := conformance.ReplayContained(ctx, m, trace, a, a.observed, replaySchedule())
{{- else}}
	observed, err := conformance.ReplayObserved(ctx, m, trace, a, a.observed)
	report := conformance.Contained{Report: observed, Pinned: err == nil}
{{- end}}
	var diverged []string
	property := ""
	if f, ok := conformance.AsFailure(err); ok {
		if f.Category == conformance.CategoryConformance && a.returned != nil {
			// Name the controller's error beside the finding.
			f.Err = fmt.Errorf("%w; the controller returned: %v", f.Err, a.returned)
		}
		var violation *model.PropertyViolation
		if errors.As(f.Err, &violation) {
			property = violation.Property
		}
		if f.Category == conformance.CategoryConformance && f.Step < len(trace.States) {
			if actual, perr := a.Project(ctx); perr == nil {
				for _, name := range a.observed {
					if !reflect.DeepEqual(actual[name], trace.States[f.Step].Values[name]) {
						diverged = append(diverged, name)
					}
				}
			}
		}
	}
	closed := a.Close()
	if err == nil {
		err = closed
	}
	return report, diverged, property, err
}

// adapter supplies the fixtures and routes replay events to the generated
// environment, gating and runtime. It receives events, never expected
// state.
type adapter struct {
	api      client.Client
{{if .Cache}}	cache    *replaycache.Cache
{{end}}	worker   *cr.Worker
	gate     *effect.Gate
	cancel   context.CancelFunc
	observed []string
	done     chan invocationEnd
	// held keeps the boundary or the end a shape invocation took from the
	// gate that belongs to the next effect (ADR-0017).
	held    *effect.Boundary
	heldEnd *invocationEnd
	// returned is the error the last invocation returned.
	returned error
}

func newScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
{{range .Types}}	{
		gv := {{.GV}}
		scheme.AddKnownTypes(gv, {{.Expr}})
		metav1.AddToGroupVersion(scheme, gv)
	}
{{end}}{{range .Passthrough}}	{
		gv := {{.GV}}
		scheme.AddKnownTypes(gv, {{.Expr}})
		metav1.AddToGroupVersion(scheme, gv)
	}
{{end}}	return scheme, nil
}

// newMapper maps every kind of the scheme with its scope, as the API's
// discovery would; the fake API's default mapper knows no kind.
func newMapper() meta.RESTMapper {
	mapper := meta.NewDefaultRESTMapper(nil)
{{range .Types}}	mapper.Add({{.GVK}}, {{.Scope}})
{{end}}{{range .Passthrough}}	mapper.Add({{.GVK}}, {{.Scope}})
{{end}}	return mapper
}

// fixtures builds the objects that exist before the replay, with the
// initial value of each selected field.
func fixtures() ([]client.Object, []client.Object, error) {
	var api, cache []client.Object
{{range .Objects}}	{
		obj := &unstructured.Unstructured{Object: map[string]any{}}
{{if .Manifest}}		if err := yaml.Unmarshal([]byte({{q .Manifest}}), &obj.Object); err != nil {
			return nil, nil, err
		}
{{end}}
		obj.SetGroupVersionKind({{gvk .Resource}})
		obj.SetNamespace({{q .Namespace}})
		obj.SetName({{q .Name}})
{{range .Fields}}{{if .Keyed.Keyed}}		{{keyedSet .Keyed .Literal}}
{{else}}		if err := unstructured.SetNestedField(obj.Object, {{if eq .Type "int"}}int64({{.Literal}}){{else}}{{.Literal}}{{end}}, {{path .Path}}); err != nil {
			return nil, nil, err
		}
{{end}}
{{end}}		api = append(api, obj)
{{if or .Cached .Listed}}		cache = append(cache, obj.DeepCopy())
{{end}}	}
{{end}}{{range .Fixtures}}	{
		obj := &unstructured.Unstructured{}
		if err := yaml.Unmarshal([]byte({{q .}}), &obj.Object); err != nil {
			return nil, nil, err
		}
		api = append(api, obj)
	}
{{end}}	return api, cache, nil
}

func newAdapter(ctx context.Context, m *model.Compiled) (*adapter, error) {
	ctx, cancel := context.WithCancel(ctx)
	scheme, err := newScheme()
	if err != nil {
		cancel()
		return nil, err
	}
	objects, cached, err := fixtures()
	if err != nil {
		cancel()
		return nil, err
	}
	_ = cached
	// Every registered kind has a status subresource, as on an API server
	// with the kinds the abstraction describes: a status update leaves the
	// spec alone, and an update leaves the status alone.
	a := &adapter{api: fake.NewClientBuilder().WithScheme(scheme).WithRESTMapper(newMapper()).WithObjects(objects...).WithStatusSubresource(subresources()...){{range .Indexes}}.WithIndex(&{{.Type}}{}, {{q .Field}}, indexOwner({{q .OwnerKind}})){{end}}.Build(), gate: effect.NewGate(), cancel: cancel}
{{if .Cache}}	// The cache holds each object as the API delivered it, version included.
	if a.cache, err = replaycache.New(scheme, cached...); err != nil {
		cancel()
		return nil, err
	}
	cache := a.cache
{{end}}	api := a.api
	observer := cr.Observer{Actor: {{q .Actor}}, Registry: m.Effects(), Scheme: scheme, Hook: a.gate.Hook}
	_ = observer
	r := &{{.Reconciler}}{
{{range .Fields}}		{{.Name}}: {{.Value}},
{{end}}	}
{{- if .Injections}}
	// The gated service interfaces (ADR-0016): each field holds a proxy
	// over a stub, so a released call performs nothing real.
	{{.ReconcilerPkg}}.ArchReplayInject(r{{range .Injections}}, {{.}}{{end}})
{{- end}}
	if a.worker, err = cr.NewWorkerWith(ctx, reconcile.Request{NamespacedName: client.ObjectKey{Namespace: {{q .Key.Namespace}}, Name: {{q .Key.Name}}}}, cr.WorkerOptions{Queue: {{q .Queue}}, RetryTicks: {{.RetryTicks}}}, r); err != nil {
		cancel()
		return nil, err
	}
	initial, err := m.Initial()
	if err == nil {
		var state map[string]any
		if state, err = a.project(ctx); err == nil {
			for name := range state {
				if _, declared := initial[name]; declared {
					a.observed = append(a.observed, name)
				}
			}
			sort.Strings(a.observed)
		}
	}
	if err != nil {
		_ = a.Close()
		return nil, err
	}
	return a, nil
}

func (a *adapter) Close() error { a.cancel(); return a.worker.Close() }

// subresources lists one object of every registered kind for the status
// subresource of the client.
func subresources() []client.Object {
	return []client.Object{
{{range .Types}}		{{.Object}},
{{end}}	}
}

// indexOwner is the field index of a List with a field selector on the
// request name: an object is indexed under the name of its controller
// owner reference when the owner has the given kind.
func indexOwner(kind string) client.IndexerFunc {
	return func(o client.Object) []string {
		if owner := metav1.GetControllerOf(o); owner != nil && owner.Kind == kind {
			return []string{owner.Name}
		}
		return nil
	}
}

// invocationEnd is the result of an invocation the adapter waited for.
type invocationEnd struct {
	outcome string
	err     error
	// returned is the error the controller returned, nil for none.
	returned error
}

// Begin starts an invocation and waits for its result in the background,
// so Next can report the controller's return as well as its effects.
func (a *adapter) Begin(ctx context.Context) error {
	if err := a.worker.StartOne(); err != nil {
		return err
	}
	a.done = make(chan invocationEnd, 1)
	go func() {
		err := a.worker.Wait()
		a.done <- invocationEnd{outcome: a.worker.Outcome(), err: err, returned: a.worker.Err()}
	}()
	return nil
}

// take waits for the controller's next effect boundary or its return,
// serving one a shape invocation held first.
func (a *adapter) take(ctx context.Context) (*effect.Boundary, *invocationEnd, error) {
	if a.held != nil {
		b := a.held
		a.held = nil
		return b, nil, nil
	}
	if a.heldEnd != nil {
		end := a.heldEnd
		a.heldEnd = nil
		return nil, end, nil
	}
	select {
	case b := <-a.gate.Boundaries():
		return b, nil, nil
	case end := <-a.done:
		return nil, &end, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// Next waits for the controller's next effect boundary or its return. A
// boundary that is no effect of the process, or addresses the wrong
// object, is a conformance failure.
func (a *adapter) Next(ctx context.Context) (conformance.Pending, string, error) {
	b, end, err := a.take(ctx)
	if err != nil {
		return nil, "", err
	}
	if b != nil {
		if err := CheckBoundary(b); err != nil {
			return nil, "", &conformance.Failure{Category: conformance.CategoryConformance, Err: err}
		}
		return &pendingBoundary{a: a, b: b}, "", nil
	}
	a.returned = end.returned
	if end.err != nil {
		return nil, "", end.err
	}
	event, ok := RuntimeFinish(end.outcome)
	if !ok {
		return nil, "", fmt.Errorf("the controller returned %s, which no finish event of the model names", end.outcome)
	}
	return nil, event, nil
}

// pendingBoundary is an effect boundary the controller waits at. A call
// that helper shapes cover names them as candidates beside its own
// descriptor; the replay completes it under the candidates the model
// admits (ADR-0017).
type pendingBoundary struct {
	a *adapter
	b *effect.Boundary
}

func (p *pendingBoundary) Effect() string { return p.b.Call.Descriptor.ID }

func (p *pendingBoundary) Candidates() []string {
	var ids []string
	for _, d := range p.b.Call.Candidates {
		ids = append(ids, d.ID)
	}
	return ids
}

// boundaryShapes names the helper shape of each shape effect.
var boundaryShapes = map[string]string{
{{- range .Shapes}}
	{{q .Effect}}: {{q .Shape}},
{{- end}}
}

// Complete executes the call, or injects a transient error, and names the
// outcome the result classifies as.
func (p *pendingBoundary) Complete(ctx context.Context, inject bool) (string, error) {
	outcomes, err := p.CompleteCandidates(ctx, []string{p.Effect()}, inject)
	if err != nil {
		return "", err
	}
	return outcomes[p.Effect()], nil
}

// CompleteCandidates completes the call as each admitted effect, which
// must share one grouping: a single call, or the helper shapes of one
// group, whose invocation it completes every inner call of, injecting the
// error where the helper fails and holding the call or the return that
// follows. The result classifies as an outcome of each admitted effect.
func (p *pendingBoundary) CompleteCandidates(ctx context.Context, admitted []string, inject bool) (map[string]string, error) {
	shape := boundaryShapes[admitted[0]]
	for _, id := range admitted[1:] {
		if cr.ShapeGroup(boundaryShapes[id]) != cr.ShapeGroup(shape) {
			return nil, &conformance.Failure{Category: conformance.CategoryTool, Err: fmt.Errorf("the call may complete %s, which the replay groups differently (ADR-0017)", strings.Join(admitted, ", "))}
		}
	}
	var failed error
	if shape == "" {
		done, err := CompleteBoundary(ctx, p.b, inject)
		if err != nil {
			return nil, err
		}
		failed = done.Result.Err
	} else {
		inv := cr.NewShapeInvocation(shape, admitted, p.b.Call)
		b := p.b
		for {
			injected := inject && inv.Injectable(b.Call)
			done, err := CompleteBoundary(ctx, b, injected)
			if err != nil {
				return nil, err
			}
			inject = inject && !injected
			inv.Record(done.Result)
			next, end, err := p.a.take(ctx)
			if err != nil {
				return nil, err
			}
			if end != nil {
				p.a.heldEnd = end
				break
			}
			if !inv.Accept(next.Call) {
				p.a.held = next
				break
			}
			b = next
		}
		failed = inv.Err()
	}
	outcomes := map[string]string{}
	for _, id := range admitted {
		outcomes[id] = ClassifyBoundary(id, failed)
	}
	return outcomes, nil
}
{{if .Contained}}
// replaySchedule classifies the model's actions for the contained replay.
func replaySchedule() conformance.Schedule {
	s := conformance.Schedule{Begin: {{q .Begin}}, Finish: []string{ {{- range $i, $f := .Finish}}{{if $i}}, {{end}}{{q $f}}{{end -}} }, Effects: map[string]conformance.EffectEvent{}, Unobserved: map[string]bool{ {{- range $i, $e := .Unobserved}}{{if $i}}, {{end}}{{q $e}}: true{{end -}} }}
	for name, o := range BoundaryOutcomes() {
		s.Effects[name] = conformance.EffectEvent{Effect: o.Effect, Outcome: o.Outcome, Error: o.Inject, Silent: o.Silent}
	}
	return s
}
{{end}}
{{- if .HasClock}}
// fixedClock is the controller's clock: every reading is the declared
// instant, so time-dependent decisions are the same on every run.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }
{{end}}

// Apply routes event to the generated environment, boundary gating or
// runtime routing. The controller takes its own steps between effect
// boundaries, so process events need no driving.
func (a *adapter) Apply(ctx context.Context, event string) error {
	if ok, err := ApplyEnvironment(ctx, a.api{{if .Cache}}, a.cache{{end}}, event); ok {
		return err
	}
	if _, ok, err := ApplyBoundary(ctx, a.gate, event); ok {
		return err
	}
	if ok, err := ApplyRuntime(a.worker, event); ok {
		return err
	}
	if _, ok := conformance.NodeID(event); ok {
		return nil
	}
	return fmt.Errorf("unknown event %s", event)
}

// Project returns the observed model variables.
func (a *adapter) Project(ctx context.Context) (map[string]any, error) {
	state, err := a.project(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(a.observed))
	for _, name := range a.observed {
		out[name] = state[name]
	}
	return out, nil
}

func (a *adapter) project(ctx context.Context) (map[string]any, error) {
	state, err := Project(ctx, a.api{{if .Cache}}, a.cache{{end}})
	if err != nil {
		return nil, err
	}
	for name, v := range ProjectRuntime(a.worker) {
		if _, dup := state[name]; dup {
			return nil, fmt.Errorf("runtime variable %s collides with a projected API variable", name)
		}
		state[name] = v
	}
	return state, nil
}
{{- if .Passthrough}}
// passthroughKinds are the kinds the model does not abstract: the client
// serves them from the fixtures without observing the reads, as the
// controller's libraries read environment state the abstraction excludes
// (ADR-0016). A write to one is refused.
var passthroughKinds = map[schema.GroupVersionKind]bool{
{{- range .Passthrough}}
	{{.GVK}}: true,
{{- end}}
}

func passes(direct client.Client, obj runtime.Object) bool {
	gvk, err := apiutil.GVKForObject(obj, direct.Scheme())
	if err != nil {
		return false
	}
	gvk.Kind = strings.TrimSuffix(gvk.Kind, "List")
	return passthroughKinds[gvk]
}

func refuse(obj runtime.Object) error {
	return fmt.Errorf("replay: %T is a passthrough kind the model does not abstract; a write to it is not modelled", obj)
}

type passthroughClient struct {
	client.Client
	direct client.Client
}

func (c passthroughClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if passes(c.direct, obj) {
		return c.direct.Get(ctx, key, obj, opts...)
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

func (c passthroughClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if passes(c.direct, list) {
		return c.direct.List(ctx, list, opts...)
	}
	return c.Client.List(ctx, list, opts...)
}

func (c passthroughClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	if passes(c.direct, obj) {
		return refuse(obj)
	}
	return c.Client.Create(ctx, obj, opts...)
}

func (c passthroughClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	if passes(c.direct, obj) {
		return refuse(obj)
	}
	return c.Client.Update(ctx, obj, opts...)
}

func (c passthroughClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	if passes(c.direct, obj) {
		return refuse(obj)
	}
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (c passthroughClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if passes(c.direct, obj) {
		return refuse(obj)
	}
	return c.Client.Delete(ctx, obj, opts...)
}

type passthroughReader struct {
	client.Reader
	direct client.Client
}

func (r passthroughReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if passes(r.direct, obj) {
		return r.direct.Get(ctx, key, obj, opts...)
	}
	return r.Reader.Get(ctx, key, obj, opts...)
}

func (r passthroughReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if passes(r.direct, list) {
		return r.direct.List(ctx, list, opts...)
	}
	return r.Reader.List(ctx, list, opts...)
}
{{end}}
`

// GenerateReplayInject emits a file of the reconciler's package, named pkg
// at import path pkgPath, defining
//
//	func ArchReplayInject(r *<Receiver>, v0 <type of field 0>, v1 ...)
//
// which sets the fields the gates fill (ADR-0016). The fields may be
// unexported, which is why the function lives in the reconciler's package;
// the replay program adds the file to the package through its build
// overlay and calls the function with one gate value per field, in the
// order of gates and their fields.
func GenerateReplayInject(pkg, pkgPath, receiver string, gates []ReplayGate) ([]byte, error) {
	if err := validPackage(pkg); err != nil {
		return nil, err
	}
	if pkgPath == "" || receiver == "" {
		return nil, fmt.Errorf("inject: the reconciler's package path and receiver are required")
	}
	q := &proxyQualifier{self: pkgPath, byPath: map[string]string{}, aliases: map[string]bool{}}
	type param struct{ Name, Type, Field string }
	var params []param
	for _, g := range gates {
		if g.Iface == nil {
			return nil, fmt.Errorf("inject: a gate needs a named interface")
		}
		for _, f := range g.Fields {
			if f.Name == "" || f.Type == nil {
				return nil, fmt.Errorf("inject: gate %s has a field without a name or a type", g.Iface.Obj().Name())
			}
			params = append(params, param{Name: fmt.Sprintf("v%d", len(params)), Type: types.TypeString(f.Type, q.qualify), Field: f.Name})
		}
	}
	if len(params) == 0 {
		return nil, fmt.Errorf("inject: at least one gate field is required")
	}
	var imports []proxyImport
	for path, alias := range q.byPath {
		imports = append(imports, proxyImport{Alias: alias, Path: path})
	}
	sort.Slice(imports, func(i, j int) bool { return imports[i].Path < imports[j].Path })
	return render("replay inject", injectTemplate, struct {
		Header, Package, Receiver, Func string
		Imports                         []proxyImport
		Params                          []param
	}{Header, pkg, receiver, InjectFunc, imports, params})
}

const injectTemplate = `{{.Header}}

package {{.Package}}
{{if .Imports}}
import (
{{- range .Imports}}
	{{.Alias}} {{q .Path}}
{{- end}}
)
{{end}}
// {{.Func}} fills the service fields of r with the gates of a replay
// (ADR-0016). The replay program adds this file to the package through its
// build overlay; the module's own tree does not hold it.
func {{.Func}}(r *{{.Receiver}}{{range .Params}}, {{.Name}} {{.Type}}{{end}}) {
{{- range .Params}}
	r.{{.Field}} = {{.Name}}
{{- end}}
}
`

// restScope renders the REST scope of a kind for the fake API's mapper.
func restScope(clusterScoped bool) string {
	if clusterScoped {
		return "meta.RESTScopeRoot"
	}
	return "meta.RESTScopeNamespace"
}
