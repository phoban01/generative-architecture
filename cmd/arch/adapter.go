package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phoban01/generative-architecture/pkg/abstraction"
	"github.com/phoban01/generative-architecture/pkg/adaptergen"
	cr "github.com/phoban01/generative-architecture/pkg/controllerruntime"
	"github.com/phoban01/generative-architecture/pkg/goflow"
	"github.com/phoban01/generative-architecture/pkg/ir"
	"github.com/phoban01/generative-architecture/pkg/model"
	"github.com/phoban01/generative-architecture/pkg/project"
	"github.com/phoban01/generative-architecture/pkg/summaries"
)

// adapterDir holds the generated replay adapter under the output
// directory: a main package that arch replay builds in the project's
// module and runs over the saved traces.
const (
	adapterDir  = "adapter"
	adapterMain = "main_generated.go"
)

// adapterTypes maps the type of a reconciler field to how the replay
// adapter fills it.
var adapterTypes = map[string]string{
	"sigs.k8s.io/controller-runtime/pkg/client.Client": adaptergen.ReplayClient,
	"sigs.k8s.io/controller-runtime/pkg/client.Reader": adaptergen.ReplayReader,
	"*k8s.io/apimachinery/pkg/runtime.Scheme":          adaptergen.ReplayScheme,
	objectKeyType: adaptergen.ReplayKey,
	"k8s.io/client-go/tools/record.EventRecorder": adaptergen.ReplayRecorder,
}

// replayAdapter builds the replay adapter of a model of one controller:
// the projection, environment, gating, runtime and program files of a main
// package, by file name. When the model or the controller is outside what
// the adapter covers, it returns the reason instead of files.
func (gen generated) replayAdapter() (map[string][]byte, string, error) {
	if len(gen.controllers) != 1 || len(gen.boundaries) != 0 {
		return nil, "a replay adapter covers a model of one controller without boundaries", nil
	}
	o := gen.controllers[0]
	objects := objectsOf(*gen.abs)
	cached, written, read, listed := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	type effectNode struct {
		id, name, operation, consistency string
		external                         bool
		object                           abstraction.Object
	}
	var effects []effectNode
	names := o.process.EffectActions()
	for _, n := range o.program.Nodes {
		if n.Effect == "" {
			continue
		}
		if n.Kind == goflow.KindEffect {
			// An external effect: its outcomes are declared (ARCH-13) and
			// the gate of its interface completes it (ADR-0016).
			effects = append(effects, effectNode{id: n.Effect, name: names[strconv.Itoa(n.ID)], external: true})
			continue
		}
		obj, ok := objects[n.Bindings["$exists"]]
		if !ok && n.Kind == ir.OpList {
			// A list addresses a resource; the gate matches the call by its
			// effect alone and the proxy records the namespace.
			if n.Consistency == ir.ConsistencyCached {
				// The cache must hold the objects the list returns.
				if r, ok := resourceByKind(*gen.abs, n.Bindings["$resource"]); ok {
					for _, obj := range r.Objects {
						if ns := n.Options["namespace"]; ns == "" || obj.Namespace == ns {
							listed[obj.ID] = true
						}
					}
				}
			}
			effects = append(effects, effectNode{id: n.Effect, name: names[strconv.Itoa(n.ID)], operation: n.Kind, consistency: n.Consistency})
			continue
		}
		if !ok {
			return nil, "", fmt.Errorf("effect %s addresses no abstracted object", n.Effect)
		}
		switch {
		case n.Kind == ir.OpGet && n.Consistency == ir.ConsistencyCached:
			cached[obj.object.ID], read[obj.object.ID] = true, true
		case n.Kind == ir.OpGet, n.Kind == shapeOwnerRead:
			read[obj.object.ID] = true
		default:
			written[obj.object.ID] = true
		}
		effects = append(effects, effectNode{id: n.Effect, name: names[strconv.Itoa(n.ID)], operation: n.Kind, consistency: n.Consistency, object: obj.object})
	}
	sort.Slice(effects, func(i, j int) bool { return effects[i].name < effects[j].name })
	var changed, cachedIDs []string
	for _, id := range sortedObjectIDs(*gen.abs) {
		if read[id] && !written[id] {
			changed = append(changed, id)
		}
		if cached[id] {
			cachedIDs = append(cachedIDs, id)
		}
	}
	const pkg = "main"
	files := map[string][]byte{}
	ps, err := adaptergen.FromSpec(gen.abs.Spec, cachedIDs...)
	if err != nil {
		return nil, "projection: " + err.Error(), nil
	}
	if files["projection_generated.go"], err = adaptergen.GenerateReaderProjection(pkg, ps); err != nil {
		return nil, "projection: " + err.Error(), nil
	}
	if files["environment_generated.go"], err = adaptergen.GenerateReaderValueEnvironment(pkg, gen.abs.Spec, changed, cachedIDs); err != nil {
		return nil, "environment: " + err.Error(), nil
	}
	library := summaries.Builtin()
	var events []adaptergen.BoundaryEvent
	var shapes []adaptergen.ReplayShape
	shaped := map[string]bool{}
	targets := map[string]ir.ObjectRef{}
	for _, e := range effects {
		if e.external {
			var declared *ir.Effect
			for i := range o.irEffects {
				if o.irEffects[i].ID == e.id {
					declared = &o.irEffects[i]
				}
			}
			if declared == nil {
				return nil, "", fmt.Errorf("external effect %s is not declared", e.id)
			}
			for _, out := range declared.Outcomes {
				class := ""
				if out.Error {
					class = "transient"
				}
				events = append(events, adaptergen.BoundaryEvent{Name: e.name + "_" + out.Name, Effect: e.id, Outcome: out.Name, Class: class})
			}
			continue
		}
		s, err := library.Lookup(e.operation, e.consistency)
		if err != nil {
			return nil, "", fmt.Errorf("effect %s: %w", e.id, err)
		}
		for _, out := range s.Outcomes {
			events = append(events, adaptergen.BoundaryEvent{Name: e.name + "_" + out.Name, Effect: e.id, Outcome: out.Name, Class: out.Error, Silent: out.Silent})
		}
		// A Cluster API helper shape (ADR-0015) is one effect of the model but
		// several client calls, or none, of the implementation: the replay
		// groups the calls of one invocation and takes a silent outcome as a
		// free step (ADR-0017).
		if (project.Shapes[e.operation] || e.operation == summaries.ShapeMergePatch) && !shaped[e.id] {
			shaped[e.id] = true
			shapes = append(shapes, adaptergen.ReplayShape{Effect: e.id, Shape: e.operation})
		}
		if e.object.Name != "" {
			targets[e.id] = ir.ObjectRef{Namespace: e.object.Namespace, Name: e.object.Name}
		}
	}
	if files["gating_generated.go"], err = adaptergen.GenerateBoundaryGating(pkg, o.process, events, targets); err != nil {
		return nil, "gating: " + err.Error(), nil
	}
	g, err := cr.BuildGroupModel(o.profile)
	if err != nil {
		return nil, "", err
	}
	controller, key := o.profile.Controllers[0].Name, o.profile.Controllers[0].Keys[0]
	prefix := controller + "_" + key.ID + "_"
	dropped := map[string]bool{controller + "_next": true, prefix + "order": true}
	binding := adaptergen.RuntimeBinding{
		Events:    map[string]string{"advance": eventAdvance, prefix + "enqueue": eventEnqueue, prefix + "start": eventBegin, prefix + "fire": eventFire, prefix + "success": eventFinish, prefix + "error": eventFinishError, prefix + "requeue": eventFinishRequeue, prefix + "after": eventFinishAfter, prefix + "errorAfter": eventFinishErrorAfter},
		Variables: map[string]string{},
	}
	for name := range g.Spec.State {
		if !dropped[name] {
			binding.Variables[name] = strings.TrimPrefix(name, prefix)
		}
	}
	if files["runtime_generated.go"], err = adaptergen.GenerateRuntime(pkg, g, binding); err != nil {
		return nil, "runtime: " + err.Error(), nil
	}
	main, reason, err := gen.replayMain(o, cached, listed)
	if err != nil || reason != "" {
		return nil, reason, err
	}
	main.Key = ir.ObjectRef{Namespace: key.Namespace, Name: key.Name}
	// External effects route through the gates of the interfaces the
	// reconciler holds; the effects no gate reaches stay unobserved, and
	// the kinds the model does not abstract pass through (ADR-0016).
	gates, extra, reason, err := gen.gateFiles(o, pkg)
	if err != nil || reason != "" {
		return nil, reason, err
	}
	main.Gates = gates
	for name, b := range extra {
		files[name] = b
	}
	for id := range o.unobserved {
		main.Unobserved = append(main.Unobserved, id)
	}
	sort.Strings(main.Unobserved)
	if o.passthroughReason != "" {
		return nil, o.passthroughReason, nil
	}
	main.Passthrough = o.passthrough
	// A model with choices replays contained (ADR-0016): the trace
	// schedules the environment and the controller takes its own path. So
	// does a model with helper shapes, whose silent outcomes the replay
	// cannot observe (ADR-0017).
	main.Shapes = shapes
	main.Contained = hasChoices(*gen.spec) || len(shapes) > 0
	main.Begin = eventBegin
	main.Finish = []string{eventFinish, eventFinishError, eventFinishRequeue, eventFinishAfter, eventFinishErrorAfter}
	if main.Queue, err = o.profile.QueueOf(o.profile.Controllers[0]); err != nil {
		return nil, "", err
	}
	if files[adapterMain], err = adaptergen.GenerateReplayMain(pkg, main); err != nil {
		return nil, "program: " + err.Error(), nil
	}
	return files, "", nil
}

// replayMain describes the replay program: the scheme from the Go types
// the reconciler holds, the fixtures from the abstraction's objects and
// their initial values, and the reconciler's fields.
func (gen generated) replayMain(o controllerOutput, cached, listed map[string]bool) (adaptergen.ReplayMain, string, error) {
	var r adaptergen.ReplayMain
	r.Reconciler.Import, r.Reconciler.Name = o.controller.Package, o.controller.Receiver
	r.RetryTicks = o.decl.RetryTicks
	// A List with a field selector lists the objects the key owns; the
	// client needs the index the controller registers at setup.
	indexed := map[ir.GVK]bool{}
	for _, n := range o.program.Nodes {
		key := n.Options["indexKey"]
		if n.Kind != ir.OpList || key == "" {
			continue
		}
		res, ok := resourceByKind(*gen.abs, n.Bindings["$resource"])
		if !ok {
			return r, "", fmt.Errorf("list %s: %s is not an abstracted resource", n.Effect, n.Bindings["$resource"])
		}
		if indexed[res.GVK] {
			continue
		}
		indexed[res.GVK] = true
		keyObject, found := objectByID(*gen.abs, o.decl.Key)
		if !found {
			return r, "", fmt.Errorf("key %s is not an abstracted object", o.decl.Key)
		}
		kind := ""
		for _, kr := range gen.abs.Spec.Resources {
			for _, ko := range kr.Objects {
				if ko.ID == keyObject.ID {
					kind = kr.GVK.Kind
				}
			}
		}
		r.Indexes = append(r.Indexes, adaptergen.ReplayIndex{Resource: res.GVK, Field: key, OwnerKind: kind})
	}
	manifests, reason, err := replayManifests(o.decl, filepath.Dir(gen.projectPath), *gen.abs)
	if err != nil || reason != "" {
		return r, reason, err
	}
	for _, res := range gen.abs.Spec.Resources {
		t, ok := o.goTypes[res.GVK]
		if !ok {
			return r, fmt.Sprintf("the reconciler holds no %s, so the adapter cannot register its Go type", res.GVK.Kind), nil
		}
		r.Types = append(r.Types, adaptergen.ReplayType{Import: t.pkg, Name: t.name, Resource: res.GVK, ClusterScoped: o.clusterScoped[res.GVK]})
		for _, obj := range res.Objects {
			exists, err := existsInitial(gen.project.Spec.Initial, obj.ID)
			if err != nil {
				return r, "", err
			}
			if exists == "false" {
				continue
			}
			fixture := adaptergen.ReplayObject{Resource: res.GVK, Namespace: obj.Namespace, Name: obj.Name, Manifest: manifests[obj.ID], Cached: cached[obj.ID], Listed: listed[obj.ID] && !cached[obj.ID]}
			for _, f := range res.Fields {
				literal, ok := initialValue(gen.project.Spec.Initial, res, obj.ID, f)
				if !ok {
					literal = abstraction.Initial(f.Type)
				}
				fixture.Fields = append(fixture.Fields, adaptergen.ReplayValue{Path: abstraction.JSONPath(f.Path), Type: f.Type, Literal: literal, Keyed: adaptergen.KeyedOf(res, f.Path)})
			}
			r.Objects = append(r.Objects, fixture)
		}
	}
	clock := ""
	if o.decl.Replay != nil && o.decl.Replay.Clock != "" {
		clock = o.decl.Replay.Clock
		if !o.clocks[clock] {
			return r, fmt.Sprintf("replay clock %s is not an exported field of %s with a clock interface type (Now() time.Time)", clock, o.controller.Receiver), nil
		}
		instant, err := time.Parse(time.RFC3339Nano, o.decl.Replay.Instant)
		if err != nil {
			return r, "", fmt.Errorf("replay instant: %w", err)
		}
		r.Clock = instant
	}
	gated := map[string]bool{}
	for _, g := range o.gates {
		gated[g.name] = true
	}
	for _, f := range o.fields {
		if gated[f.Name] {
			// A gate fills it (ADR-0016).
			continue
		}
		if o.scalars[f.Name] {
			// Configuration the replay leaves at its zero value.
			continue
		}
		if f.Name == clock {
			r.Reconciler.Fields = append(r.Reconciler.Fields, adaptergen.ReplayField{Name: f.Name, Kind: adaptergen.ReplayClock})
			continue
		}
		kind, ok := adapterTypes[f.Type]
		if !ok {
			return r, fmt.Sprintf("field %s of %s has type %s, which the adapter cannot supply", f.Name, o.controller.Receiver, f.Type), nil
		}
		field := adaptergen.ReplayField{Name: f.Name, Kind: kind}
		if kind == adaptergen.ReplayKey {
			id, declared := o.decl.ObjectKeys[o.controller.Package+"."+o.controller.Receiver+"."+f.Name]
			if !declared {
				return r, fmt.Sprintf("key field %s of %s addresses no declared object; declare it under objectKeys", f.Name, o.controller.Receiver), nil
			}
			obj, found := objectByID(*gen.abs, id)
			if !found {
				return r, "", fmt.Errorf("objectKeys: %s is not an abstracted object", id)
			}
			field.Key = ir.ObjectRef{Namespace: obj.Namespace, Name: obj.Name}
		}
		r.Reconciler.Fields = append(r.Reconciler.Fields, field)
	}
	return r, "", nil
}

// sortedObjectIDs lists the abstraction's object IDs in document order.
func sortedObjectIDs(abs abstraction.Abstraction) []string {
	var out []string
	for _, r := range abs.Spec.Resources {
		for _, o := range r.Objects {
			out = append(out, o.ID)
		}
	}
	return out
}

// objectByID finds an abstraction object.
func objectByID(abs abstraction.Abstraction, id string) (abstraction.Object, bool) {
	for _, r := range abs.Spec.Resources {
		for _, o := range r.Objects {
			if o.ID == id {
				return o, true
			}
		}
	}
	return abstraction.Object{}, false
}

// writeAdapter writes the replay adapter under <out>/adapter, or removes a
// stale one and reports why none was written.
func (gen generated) writeAdapter(out string) ([]string, string, error) {
	dir := filepath.Join(out, adapterDir)
	if err := os.RemoveAll(dir); err != nil {
		return nil, "", err
	}
	if gen.spec == nil {
		return nil, "", nil
	}
	files, reason, err := gen.replayAdapter()
	if err != nil || reason != "" {
		return nil, reason, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var written []string
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return nil, "", err
		}
		written = append(written, filepath.ToSlash(filepath.Join(adapterDir, name)))
	}
	return written, "", nil
}

// hasChoices reports whether the model lets the environment choose a
// local: it has a choose_<local>_<k> action (ADR-0012).
func hasChoices(spec model.Spec) bool {
	for _, a := range spec.Actions {
		if strings.HasPrefix(a.Name, "choose_") {
			return true
		}
	}
	return false
}

// adapterOverlayDir is the directory under adapter/ whose files the replay
// adds to the project's packages by their path under the module root,
// such as the inject function of the reconciler's package.
const adapterOverlayDir = "overlay"

// injectFile is the generated file that sets the gated fields.
const injectFile = "archreplay_inject_generated.go"

// gateFiles generates the proxy and the stub of every interface a gate
// fills, in package pkg, and the inject function of the reconciler's
// package, by file name. It returns the gates in field order.
func (gen generated) gateFiles(o controllerOutput, pkg string) ([]adaptergen.ReplayGate, map[string][]byte, string, error) {
	files := map[string][]byte{}
	var gates []adaptergen.ReplayGate
	index := map[string]int{}
	for _, g := range o.gates {
		key := g.iface.Obj().Pkg().Path() + "." + g.iface.Obj().Name()
		i, ok := index[key]
		if !ok {
			i = len(gates)
			index[key] = i
			gates = append(gates, adaptergen.ReplayGate{Iface: g.iface})
		}
		gates[i].Fields = append(gates[i].Fields, adaptergen.ReplayGateField{Name: g.name, Type: g.typ})
	}
	names := map[string]bool{}
	for _, g := range gates {
		name := g.Iface.Obj().Name()
		if names[name] {
			return nil, nil, fmt.Sprintf("two gated interfaces are named %s", name), nil
		}
		names[name] = true
		effects := map[string]ir.Effect{}
		for _, e := range o.irEffects {
			if e.External() && e.Target.Package == g.Iface.Obj().Pkg().Path() && e.Target.Receiver == name {
				effects[e.Target.Func] = e
			}
		}
		proxy, err := adaptergen.GenerateInterfaceProxy(pkg, g.Iface, effects)
		if err != nil {
			return nil, nil, "gate " + name + ": " + err.Error(), nil
		}
		stub, err := adaptergen.GenerateInterfaceStub(pkg, g.Iface)
		if err != nil {
			return nil, nil, "gate " + name + ": " + err.Error(), nil
		}
		files["gate_"+strings.ToLower(name)+"_generated.go"] = proxy
		files["stub_"+strings.ToLower(name)+"_generated.go"] = stub
	}
	if len(gates) == 0 {
		return nil, files, "", nil
	}
	inject, err := adaptergen.GenerateReplayInject(o.pkgName, o.controller.Package, o.controller.Receiver, gates)
	if err != nil {
		return nil, nil, "inject: " + err.Error(), nil
	}
	dir := strings.TrimPrefix(strings.TrimPrefix(o.controller.Package, gen.project.Spec.Module), "/")
	files[path.Join(adapterOverlayDir, dir, injectFile)] = inject
	return gates, files, "", nil
}
