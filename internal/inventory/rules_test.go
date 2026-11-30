package inventory

import (
	"maps"
	"slices"
	"testing"

	"omni-cd/internal/omni"
)

func onSwitch(id, sw, port string, opts ...func(*omni.Machine)) omni.Machine {
	m := machine(id, "aa:bb:cc:dd:ee:"+id[len(id)-2:])
	m.LLDP = []omni.LLDPNeighbor{{Link: "eth0", SystemName: sw, ChassisID: "44:4c:a8:00:00:01", PortID: port}}
	m.LLDPStatus = "ok"
	for _, o := range opts {
		o(&m)
	}
	return m
}

func rule(id, sw, port string, labels map[string]string) LabelRule {
	return LabelRule{ID: id, Name: id, Switch: sw, Port: port, Labels: labels}
}

func TestGlobMatch(t *testing.T) {
	for _, tc := range []struct {
		pattern, s string
		want       []string
		ok         bool
	}{
		{"ams-*", "ams-r01-tor1", []string{"r01-tor1"}, true},
		{"AMS-*", "ams-r01-tor1", []string{"r01-tor1"}, true},
		{"*-*-tor*", "ams-r01-tor1", []string{"ams", "r01", "1"}, true},
		{"*-*-tor*", "fra-dc1-leaf03", nil, false},
		{"*", "anything", []string{"anything"}, true},
		{"leaf-01", "leaf-01", []string{}, true},
		{"leaf-01", "leaf-012", nil, false},
		{"sw.example.net", "swXexample.net", nil, false}, // "." is literal
	} {
		got, ok := globMatch(tc.pattern, tc.s)
		if ok != tc.ok || (ok && !slices.Equal(got, tc.want)) {
			t.Errorf("globMatch(%q, %q) = %q, %v; want %q, %v", tc.pattern, tc.s, got, ok, tc.want, tc.ok)
		}
	}
}

func TestValidateRule(t *testing.T) {
	good := rule("r", "*-*-tor*", "", map[string]string{"site": "{1}", "rack": "{2}", "switch": "{switch}", "env": "prod"})
	if err := good.Validate(); err != nil {
		t.Errorf("valid rule rejected: %v", err)
	}
	for name, r := range map[string]LabelRule{
		"no name":        {Switch: "*", Labels: map[string]string{"a": "b"}},
		"no switch":      {Name: "x", Labels: map[string]string{"a": "b"}},
		"no labels":      {Name: "x", Switch: "*"},
		"capture beyond": rule("x", "ams-*", "", map[string]string{"rack": "{2}"}),
		"unknown":        rule("x", "*", "", map[string]string{"rack": "{rack}"}),
		"bad static":     rule("x", "*", "", map[string]string{"rack": "a b"}),
		"omni label":     rule("x", "*", "", map[string]string{"omni.sidero.dev/x": "y"}),
	} {
		if err := r.Validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	// A port pattern adds captures.
	if err := rule("x", "ams-*", "Ethernet*", map[string]string{"port": "{2}"}).Validate(); err != nil {
		t.Errorf("port capture rejected: %v", err)
	}
}

func TestEvaluateRules(t *testing.T) {
	site := rule("site", "ams-*", "", map[string]string{"site": "ams", "region": "eu-west"})
	rack := rule("rack", "*-*-tor*", "", map[string]string{"rack": "{2}", "switch": "{switch}", "port": "{port}"})

	m := onSwitch("m01", "ams-r01-tor1", "Gi1/0/12")
	got := EvaluateRules([]LabelRule{site, rack}, m)
	want := map[string]string{"site": "ams", "region": "eu-west", "rack": "r01", "switch": "ams-r01-tor1", "port": "Gi1-0-12"}
	if !maps.Equal(got.Labels, want) || len(got.Conflicts) != 0 {
		t.Errorf("labels = %v (conflicts %v), want %v", got.Labels, got.Conflicts, want)
	}
	if len(got.ByRule) != 2 || got.ByRule["site"]["site"] != "ams" {
		t.Errorf("byRule = %v", got.ByRule)
	}

	// Not on a matching switch.
	if got := EvaluateRules([]LabelRule{site}, onSwitch("m02", "fra-leaf03", "Ethernet1")); len(got.Labels) != 0 {
		t.Errorf("fra machine got %v", got.Labels)
	}

	// Dual-homed: two switches give the same rack, but different switch names.
	dual := onSwitch("m03", "ams-r02-tor1", "Ethernet3", func(m *omni.Machine) {
		m.LLDP = append(m.LLDP, omni.LLDPNeighbor{Link: "eth1", SystemName: "ams-r02-tor2", PortID: "Ethernet3"})
	})
	got = EvaluateRules([]LabelRule{rack}, dual)
	if got.Labels["rack"] != "r02" || got.Labels["port"] != "Ethernet3" {
		t.Errorf("dual-homed labels = %v", got.Labels)
	}
	if !slices.Equal(got.Conflicts, []string{"switch"}) {
		t.Errorf("conflicts = %v, want [switch]", got.Conflicts)
	}
	if _, set := got.Labels["switch"]; set {
		t.Error("conflicting key was set")
	}

	// Port pattern and chassis ID.
	byChassis := rule("c", "44:4C:A8:00:00:01", "ether*", map[string]string{"uplink": "ether{1}"})
	got = EvaluateRules([]LabelRule{byChassis}, onSwitch("m04", "", "ether2"))
	if got.Labels["uplink"] != "ether2" {
		t.Errorf("chassis rule = %v", got.Labels)
	}
	if got := EvaluateRules([]LabelRule{byChassis}, onSwitch("m05", "", "sfp1")); len(got.Labels) != 0 {
		t.Errorf("port mismatch matched: %v", got.Labels)
	}
}

func TestPlanLabels_Rules(t *testing.T) {
	site := rule("site", "ams-*", "", map[string]string{"site": "ams", "rack": "{1}"})
	m1 := onSwitch("m01", "ams-r01", "Ethernet1")

	t.Run("rule labels are set", func(t *testing.T) {
		acts := PlanLabels(nil, []LabelRule{site}, []omni.Machine{m1}, nil)
		if len(acts) != 1 || !maps.Equal(acts[0].Labels, map[string]string{"site": "ams", "rack": "r01"}) ||
			!slices.Equal(acts[0].RuleKeys, []string{"rack", "site"}) {
			t.Fatalf("acts = %+v", acts)
		}
	})
	t.Run("in sync", func(t *testing.T) {
		cur := LabelState{MachineID: "m01", Labels: map[string]string{"site": "ams", "rack": "r01"}, Keys: []string{"rack", "site"}, RuleKeys: []string{"site", "rack"}}
		if acts := PlanLabels(nil, []LabelRule{site}, []omni.Machine{m1}, []LabelState{cur}); len(acts) != 0 {
			t.Errorf("acts = %+v", acts)
		}
	})
	t.Run("removed in Omni is set again", func(t *testing.T) {
		cur := LabelState{MachineID: "m01", Labels: map[string]string{"site": "ams"}, Keys: []string{"rack", "site"}, RuleKeys: []string{"rack", "site"}}
		if acts := PlanLabels(nil, []LabelRule{site}, []omni.Machine{m1}, []LabelState{cur}); len(acts) != 1 || acts[0].Labels["rack"] != "r01" {
			t.Errorf("acts = %+v", acts)
		}
	})
	t.Run("entry wins over rule", func(t *testing.T) {
		e := labelled("e1", "aa:bb:cc:dd:ee:01", map[string]string{"rack": "custom"})
		acts := PlanLabels([]Entry{e}, []LabelRule{site}, []omni.Machine{m1}, nil)
		if len(acts) != 1 || acts[0].Labels["rack"] != "custom" || acts[0].Labels["site"] != "ams" ||
			!slices.Equal(acts[0].RuleKeys, []string{"site"}) || acts[0].EntryID != "e1" {
			t.Errorf("acts = %+v", acts)
		}
	})
	t.Run("LLDP unknown keeps rule labels", func(t *testing.T) {
		unread := m1
		unread.LLDP, unread.LLDPStatus = nil, ""
		cur := LabelState{MachineID: "m01", Labels: map[string]string{"site": "ams", "rack": "r01"}, Keys: []string{"rack", "site"}, RuleKeys: []string{"rack", "site"}}
		if acts := PlanLabels(nil, []LabelRule{site}, []omni.Machine{unread}, []LabelState{cur}); len(acts) != 0 {
			t.Errorf("acts = %+v", acts)
		}
		// ... but a deleted rule's keys still go.
		if acts := PlanLabels(nil, nil, []omni.Machine{unread}, []LabelState{cur}); len(acts) != 1 || len(acts[0].Labels) != 0 {
			t.Errorf("deleted rule: acts = %+v", acts)
		}
	})
	t.Run("moved to another switch", func(t *testing.T) {
		moved := onSwitch("m01", "fra-01", "Ethernet1")
		cur := LabelState{MachineID: "m01", Labels: map[string]string{"site": "ams", "rack": "r01"}, Keys: []string{"rack", "site"}, RuleKeys: []string{"rack", "site"}}
		if acts := PlanLabels(nil, []LabelRule{site}, []omni.Machine{moved}, []LabelState{cur}); len(acts) != 1 || len(acts[0].Labels) != 0 {
			t.Errorf("acts = %+v", acts)
		}
	})
	t.Run("machine in cluster is labelled", func(t *testing.T) {
		m := onSwitch("m02", "ams-r02", "Ethernet1", inCluster("prod"))
		if acts := PlanLabels(nil, []LabelRule{site}, []omni.Machine{m}, nil); len(acts) != 1 {
			t.Errorf("acts = %+v", acts)
		}
	})
}
