package dag

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var ports = strings.Split("abcdefghij", "")

// tenDevices raises an alert from a condition on each of ten devices.
func tenDevices(operator string) Workflow {
	w := fixture()
	w.Bindings, w.Edges = nil, []Edge{{"decide", "out", "alert", "in"}}
	w.Nodes = []Node{{"join", "join.v1", map[string]any{"mode": "latest"}}, {"decide", "boolean.v1", map[string]any{"operator": operator}}, {"alert", "action.alert.v1", map[string]any{"title": "Hot"}}}
	for i, port := range ports {
		w.Bindings = append(w.Bindings, Binding{"s" + port, deviceNumber(i), configuration, 1, parameter, "number", "C", 120})
		w.Nodes = append(w.Nodes, Node{"s" + port, "source.parameter.v1", map[string]any{"binding": "s" + port}}, Node{"hot" + port, "compare.v1", map[string]any{"operator": "gt", "value": float64(25)}})
		w.Edges = append(w.Edges, Edge{"s" + port, "out", "join", port}, Edge{"join", port, "hot" + port, "in"}, Edge{"hot" + port, "out", "decide", port})
	}
	return w
}

func deviceNumber(i int) string { return fmt.Sprintf("22222222-2222-4222-a222-2222222222%02d", i) }

func TestTenDevicesInOneJoinAndOneDecision(t *testing.T) {
	for _, tc := range []struct {
		operator string
		hot      int
		raised   bool
	}{{"or", 0, false}, {"or", 1, true}, {"and", 9, false}, {"and", 10, true}} {
		p := compiled(t, tenDevices(tc.operator))
		at := time.Unix(1800000000, 0).UTC()
		s, raised := p.Initial(at), false
		for i := range ports {
			// The hot devices report last, so the last port decides.
			value := float64(20)
			if i >= len(ports)-tc.hot {
				value = 30
			}
			now := at.Add(time.Duration(i+1) * time.Second)
			event := reading(fmt.Sprint(i), value, now)
			event.DeviceUUID = deviceNumber(i)
			r, err := p.Step(s, event, now)
			if err != nil {
				t.Fatal(err)
			}
			s = r.State
			for _, step := range r.Trace {
				if step.Node != "join" {
					continue
				}
				want := ""
				if i < len(ports)-1 {
					want = "join waiting for matching inputs: " + strings.Join(ports[i+1:], ", ")
				}
				if got := step.Outputs["a"].Reason; got != want {
					t.Fatalf("after %d devices the join says %q, want %q", i+1, got, want)
				}
			}
			raised = raised || len(r.Intents) > 0
		}
		if raised != tc.raised {
			t.Errorf("%s with %d of 10 hot: raised %v", tc.operator, tc.hot, raised)
		}
	}
}

func TestOptionalPortsAreChecked(t *testing.T) {
	without := func(w Workflow, target, port string) Workflow {
		edges := []Edge{}
		for _, e := range w.Edges {
			if e.Target != target || e.TargetPort != port {
				edges = append(edges, e)
			}
		}
		w.Edges = edges
		return w
	}
	// A free port in between is fine once nothing reads its output.
	w := without(without(without(tenDevices("or"), "join", "e"), "hote", "in"), "decide", "e")
	nodes := []Node{}
	for _, n := range w.Nodes {
		if n.ID != "se" && n.ID != "hote" {
			nodes = append(nodes, n)
		}
	}
	w.Nodes = nodes
	compiled(t, w)

	for name, bad := range map[string]struct {
		w    Workflow
		node string
		says string
	}{
		"a required input":            {without(tenDevices("or"), "decide", "b"), "decide", "Input is not connected"},
		"an output without its input": {without(tenDevices("or"), "join", "c"), "join", "Output c is in use, but its input is not connected"},
	} {
		_, d := Compile(bad.w)
		found := false
		for _, one := range d {
			found = found || one.Node == bad.node && one.Message == bad.says
		}
		if !found {
			t.Errorf("%s: %+v", name, d)
		}
	}
	w = tenDevices("or")
	w.Edges = append(w.Edges, Edge{"sa", "out", "join", "k"})
	if _, d := Compile(w); len(d) == 0 {
		t.Error("an eleventh input was accepted")
	}
}
