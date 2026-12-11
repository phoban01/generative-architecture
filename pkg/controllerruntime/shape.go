package controllerruntime

import (
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/phoban01/generative-architecture/pkg/effect"
	"github.com/phoban01/generative-architecture/pkg/summaries"
)

// Shape observation (ADR-0017). A helper shape of the summaries library is
// one effect of the model but several client calls of the implementation,
// or none. The observer names the shapes of a resource that cover a call
// as its candidates, and ShapeInvocation groups the calls of one helper
// invocation and aggregates their results.

// shapeCovers reports whether a shape covers an inner call of operation op.
// An owner read is one get; the patch shapes read the object, patch it and
// patch its status. The helpers read through the client the controller
// hands them, so the consistency of the inner call does not matter: the
// model reads the owner live.
func shapeCovers(shape, op string) bool {
	switch shape {
	case summaries.ShapeOwnerRead:
		return op == "get"
	case summaries.ShapePausedCondition, summaries.ShapeMergePatch:
		return op == "get" || op == "patch" || op == "status.patch"
	}
	return false
}

// coveringDescriptors lists the shape descriptors of the actor's resource
// that cover the call, in registry order.
func coveringDescriptors(r *effect.Registry, actor string, resource effect.Resource, op string) []effect.Descriptor {
	if r == nil {
		return nil
	}
	var out []effect.Descriptor
	for _, d := range r.Descriptors() {
		if d.Actor == actor && d.Resource == resource && shapeCovers(d.Operation, op) {
			out = append(out, d)
		}
	}
	return out
}

// Completes reports whether the call may complete the effect: as its own
// descriptor or as one of its candidates.
func Completes(call effect.Call, effectID string) bool {
	if call.Descriptor.ID == effectID {
		return true
	}
	for _, d := range call.Candidates {
		if d.ID == effectID {
			return true
		}
	}
	return false
}

// ShapeInvocation groups the inner calls of one helper invocation. The
// patch helper of Cluster API sends a get and a status patch with an
// optimistic lock for the conditions, then one patch of spec and
// metadata, then one status patch. It repeats the get after a conflict
// of the locked patch and after a failed get that is not a not-found;
// any other failed call ends the helper with its error. An owner read is
// one get. Accept advances through that order; a call it refuses starts
// the next effect.
type ShapeInvocation struct {
	shape   string
	effects []string
	key     effect.Key
	res     effect.Resource
	stage   shapeStage
	// lastOp is the operation of the last accepted call; retry is set when
	// the helper answers its result with another get; pendingGet is the
	// error of a failed get the helper has not retried yet.
	lastOp     string
	retry      bool
	pendingGet error
	// notFound and failed are the first errors of those classes a call of
	// the invocation returned; a conflict is the helper's retry.
	notFound, failed error
}

type shapeStage int

const (
	stageStart shapeStage = iota
	stageConditionsGet
	stageConditionsDone
	stageObjectDone
	stageStatusDone
	stageOwnerDone
)

// NewShapeInvocation starts the invocation of shape for the effects the
// first call may complete, which share the shape. The first call must be
// one the shape covers; it is accepted.
func NewShapeInvocation(shape string, effects []string, first effect.Call) *ShapeInvocation {
	s := &ShapeInvocation{shape: shape, effects: append([]string(nil), effects...), key: first.Key, res: first.Descriptor.Resource}
	s.Accept(first)
	return s
}

// Accept reports whether the call continues the invocation and, when it
// does, advances the stage. The call must address the invocation's object
// and be able to complete one of its effects.
func (s *ShapeInvocation) Accept(call effect.Call) bool {
	if call.Key != s.key || call.Descriptor.Resource != s.res {
		return false
	}
	if s.stage != stageStart {
		completes := false
		for _, id := range s.effects {
			completes = completes || Completes(call, id)
		}
		if !completes {
			return false
		}
	}
	op := call.Operation
	if s.shape == summaries.ShapeOwnerRead {
		if s.stage == stageStart && op == "get" {
			s.stage = stageOwnerDone
			return true
		}
		return false
	}
	locked := call.Options["resourceVersion"] != ""
	switch {
	case op == "get" && s.stage == stageStart, op == "get" && (s.stage == stageConditionsDone || s.stage == stageConditionsGet) && s.retry:
		s.stage = stageConditionsGet
	case op == "status.patch" && locked && s.stage == stageConditionsGet:
		s.stage = stageConditionsDone
	case op == "patch" && (s.stage == stageStart || s.stage == stageConditionsDone):
		s.stage = stageObjectDone
	case op == "status.patch" && !locked && (s.stage == stageStart || s.stage == stageConditionsDone || s.stage == stageObjectDone):
		s.stage = stageStatusDone
	default:
		return false
	}
	s.lastOp, s.retry, s.pendingGet = op, false, nil
	return true
}

// Injectable reports whether an injected error on the call makes the
// helper fail: the get of an owner read, and a write of the patch
// helper, which retries a failed get.
func (s *ShapeInvocation) Injectable(call effect.Call) bool {
	return s.shape == summaries.ShapeOwnerRead || call.Operation != "get"
}

// Record notes the result of the last accepted call.
func (s *ShapeInvocation) Record(result effect.Result) {
	switch {
	case result.Err == nil:
	case apierrors.IsNotFound(result.Err):
		if s.notFound == nil {
			s.notFound = result.Err
		}
	case apierrors.IsConflict(result.Err), s.lastOp == "get" && s.shape != summaries.ShapeOwnerRead:
		// The helper retries with a get; the error counts only when the
		// invocation ends on it.
		s.retry = true
		if s.lastOp == "get" {
			s.pendingGet = result.Err
		}
	default:
		if s.failed == nil {
			s.failed = result.Err
		}
	}
}

// Err is the error the invocation classifies as: a not-found error when
// any call returned one, otherwise the first other error, otherwise nil.
// A conflict is the helper's retry and no error of the invocation; a
// failed get counts when the helper gave up on it.
func (s *ShapeInvocation) Err() error {
	if s.notFound != nil {
		return s.notFound
	}
	if s.failed == nil {
		return s.pendingGet
	}
	return s.failed
}

// ShapeGroup names how the replay groups the calls of a shape: an owner
// read is one get, the two patch shapes are the patch helper's invocation,
// and a plain effect ("") is one call. Effects of one group are told
// apart by the model, not by their calls.
func ShapeGroup(shape string) string {
	switch shape {
	case summaries.ShapePausedCondition, summaries.ShapeMergePatch:
		return "patch"
	}
	return shape
}
