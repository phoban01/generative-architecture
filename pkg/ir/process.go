package ir

import (
	"sort"
	"strconv"
	"strings"
)

// Node kinds in a process graph.
const (
	NodeBranch = "branch"
	NodeEffect = "effect"
	NodeAssign = "assign"
	NodeReturn = "return"
)

// Requeue requests of a return node, named as the runtime model names the
// outcomes they cause.
const (
	// RequeueImmediate is a rate-limited requeue: Result{Requeue: true}.
	RequeueImmediate = "requeue"
	// RequeueAfter is a delayed requeue: Result{RequeueAfter: d}.
	RequeueAfter = "after"
)

// Node is one step of a process. Branch nodes evaluate Expression and go to
// Next or Else; effect nodes perform the named Effect; return nodes end the
// process.
type Node struct {
	ID         string `yaml:"id"`
	Kind       string `yaml:"kind"`
	Effect     string `yaml:"effect,omitempty"`
	Expression string `yaml:"expression,omitempty"`
	Next       string `yaml:"next,omitempty"`
	Else       string `yaml:"else,omitempty"`
	Source     Source `yaml:"source,omitempty"`
	// Code is the Go source text of the statement or condition, when the
	// frontend keeps it.
	Code string `yaml:"code,omitempty"`
	// Requeue is the requeue a return node asks for: RequeueImmediate,
	// RequeueAfter or empty for none.
	Requeue string `yaml:"requeue,omitempty"`
}

// Process is the control-flow graph of one reconcile method.
type Process struct {
	ID         string     `yaml:"id"`
	Controller string     `yaml:"controller"`
	Method     string     `yaml:"method"`
	Entry      string     `yaml:"entry"`
	Nodes      []Node     `yaml:"nodes"`
	Provenance Provenance `yaml:"provenance"`
}

// EffectActions maps the ID of each effect node to the prefix of its outcome
// actions in the generated model: the effect name when the process performs
// the effect once, and <effect>_<k> when it performs it at several nodes,
// with k the 1-based position of the node among them in source order. A
// prefix names no node ID, so a constraint over an event such as
// writeTarget_ok survives an edit elsewhere in the method that renumbers
// the nodes (CON-2); only a new occurrence of the same effect inserted
// before the node moves k.
func (p Process) EffectActions() map[string]string {
	byEffect := map[string][]Node{}
	for _, n := range p.Nodes {
		if n.Effect != "" {
			byEffect[n.Effect] = append(byEffect[n.Effect], n)
		}
	}
	out := map[string]string{}
	for effect, nodes := range byEffect {
		if len(nodes) == 1 {
			out[nodes[0].ID] = effect
			continue
		}
		sort.SliceStable(nodes, func(i, j int) bool {
			if nodes[i].Source.Line != nodes[j].Source.Line {
				return nodes[i].Source.Line < nodes[j].Source.Line
			}
			return nodeLess(nodes[i].ID, nodes[j].ID)
		})
		for k, n := range nodes {
			out[n.ID] = effect + "_" + strconv.Itoa(k+1)
		}
	}
	return out
}

// nodeLess orders node IDs numerically when both are numbers, as the
// generated processes name them, and by string otherwise.
func nodeLess(a, b string) bool {
	x, errX := strconv.Atoi(a)
	y, errY := strconv.Atoi(b)
	if errX == nil && errY == nil {
		return x < y
	}
	return a < b
}

// ActionNode returns the node whose action the model took: a step named
// node<id>_<operation>, or an effect outcome named <prefix>_<outcome> with
// the prefix from EffectActions. Any other action, such as an environment
// or runtime event, has no node.
func (p Process) ActionNode(action string) (Node, bool) {
	byID := map[string]Node{}
	for _, n := range p.Nodes {
		byID[n.ID] = n
	}
	if rest, ok := strings.CutPrefix(action, "node"); ok {
		if id, _, ok := strings.Cut(rest, "_"); ok {
			if n, ok := byID[id]; ok {
				return n, true
			}
		}
	}
	for id, prefix := range p.EffectActions() {
		if strings.HasPrefix(action, prefix+"_") {
			return byID[id], true
		}
	}
	return Node{}, false
}

// EffectOutcome splits an effect outcome action, <effect>_<outcome> or
// <effect>_<k>_<outcome>, into the effect and the outcome. isEffect says
// whether a name is an effect of the model; an effect name may itself
// contain underscores.
func EffectOutcome(action string, isEffect func(string) bool) (effect, outcome string, ok bool) {
	for i := len(action) - 1; i > 0; i-- {
		if action[i] != '_' || !isEffect(action[:i]) {
			continue
		}
		effect, outcome = action[:i], action[i+1:]
		if k, rest, found := strings.Cut(outcome, "_"); found {
			if _, err := strconv.Atoi(k); err == nil {
				outcome = rest
			}
		}
		if outcome == "" {
			return "", "", false
		}
		return effect, outcome, true
	}
	return "", "", false
}
