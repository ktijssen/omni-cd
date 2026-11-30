package inventory

import (
	"testing"

	"omni-cd/internal/omni"
)

func labelled(id, mac string, labels map[string]string) Entry {
	e := entry(id, mac, "10.0.12."+id[len(id)-1:]+"1/24")
	e.Labels = labels
	return e
}

// ls is the managed label state of a machine whose managed keys are the
// keys of labels.
func ls(id string, labels map[string]string) LabelState {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	return LabelState{MachineID: id, Labels: labels, Keys: keys}
}

func TestValidateLabels(t *testing.T) {
	ok := map[string]string{"rack": "a1", "topology.example.com/zone": "eu-1", "gpu": ""}
	if err := validateLabels(ok); err != nil {
		t.Errorf("valid labels rejected: %v", err)
	}
	for name, l := range map[string]map[string]string{
		"system prefix": {"omni.sidero.dev/cluster": "x"},
		"space in key":  {"my rack": "a1"},
		"bad value":     {"rack": "a 1"},
		"bad prefix":    {"Bad_Prefix/rack": "a1"},
	} {
		if err := validateLabels(l); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	e := Entry{MAC: "aa:bb:cc:dd:ee:01", Address: "10.0.12.11/24", Labels: map[string]string{" rack ": " a1 ", "": "x"}}
	if err := e.Normalize(); err != nil || len(e.Labels) != 1 || e.Labels["rack"] != "a1" {
		t.Errorf("normalised labels = %v, %v", e.Labels, err)
	}
}

func TestPlanLabels(t *testing.T) {
	m1 := machine("m1", "aa:bb:cc:dd:ee:01")
	e1 := labelled("e1", "aa:bb:cc:dd:ee:01", map[string]string{"rack": "a1", "role": "worker"})

	t.Run("matched machine gets the labels", func(t *testing.T) {
		acts := PlanLabels([]Entry{e1}, nil, []omni.Machine{m1}, nil)
		if len(acts) != 1 || acts[0].MachineID != "m1" || acts[0].Labels["rack"] != "a1" {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("up to date: nothing", func(t *testing.T) {
		acts := PlanLabels([]Entry{e1}, nil, []omni.Machine{m1}, []LabelState{ls("m1", map[string]string{"rack": "a1", "role": "worker"})})
		if len(acts) != 0 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("changed value or removed key", func(t *testing.T) {
		acts := PlanLabels([]Entry{e1}, nil, []omni.Machine{m1}, []LabelState{ls("m1", map[string]string{"rack": "b2", "old": "x"})})
		if len(acts) != 1 || acts[0].Labels["rack"] != "a1" || len(acts[0].Labels) != 2 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("machine in a cluster still gets labels", func(t *testing.T) {
		acts := PlanLabels([]Entry{e1}, nil, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01", inCluster("prod"))}, nil)
		if len(acts) != 1 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("entry removed: managed labels are removed", func(t *testing.T) {
		acts := PlanLabels(nil, nil, []omni.Machine{m1}, []LabelState{ls("m1", map[string]string{"rack": "a1"})})
		if len(acts) != 1 || acts[0].MachineID != "m1" || len(acts[0].Labels) != 0 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("entry without labels and none set: nothing", func(t *testing.T) {
		e := e1
		e.Labels = nil
		if acts := PlanLabels([]Entry{e}, nil, []omni.Machine{m1}, nil); len(acts) != 0 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("machine gone from Omni: skipped", func(t *testing.T) {
		if acts := PlanLabels(nil, nil, nil, []LabelState{ls("gone", map[string]string{"rack": "a1"})}); len(acts) != 0 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("conflict: labels left alone", func(t *testing.T) {
		m2 := machine("m2", "aa:bb:cc:dd:ee:01")
		acts := PlanLabels([]Entry{e1}, nil, []omni.Machine{m1, m2}, []LabelState{ls("m1", map[string]string{"rack": "a1"})})
		if len(acts) != 0 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("bound LLDP entry without LLDP data: labels kept", func(t *testing.T) {
		e := lldpEntry("l1", "leaf-01", "Ethernet12", "10.0.12.11/24")
		e.MachineID = "m1"
		e.Labels = map[string]string{"rack": "a1"}
		acts := PlanLabels([]Entry{e}, nil, []omni.Machine{m1}, []LabelState{ls("m1", map[string]string{"rack": "a1"})})
		if len(acts) != 0 {
			t.Errorf("labels must not be removed while LLDP data is missing: %+v", acts)
		}
	})

	t.Run("replaced machine: labels move", func(t *testing.T) {
		m2 := machine("m2", "aa:bb:cc:dd:ee:01")
		old := machine("m1", "aa:bb:cc:dd:ee:99")
		acts := PlanLabels([]Entry{e1}, nil, []omni.Machine{old, m2}, []LabelState{ls("m1", map[string]string{"rack": "a1", "role": "worker"})})
		if len(acts) != 2 || acts[0].MachineID != "m1" || len(acts[0].Labels) != 0 || acts[1].MachineID != "m2" {
			t.Errorf("acts=%+v", acts)
		}
	})
}

func TestRemovedInOmni(t *testing.T) {
	m1 := machine("m1", "aa:bb:cc:dd:ee:01")
	e := labelled("e1", "aa:bb:cc:dd:ee:01", map[string]string{"rack": "a1", "role": "worker"})
	e.MachineID = "m1"

	t.Run("not applied yet: nothing removed", func(t *testing.T) {
		got := RemovedInOmni([]Entry{e}, []omni.Machine{m1}, map[string]map[string]string{})
		if len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})

	applied := e
	applied.AppliedLabels = map[string]string{"rack": "a1", "role": "worker"}

	t.Run("applied and still there", func(t *testing.T) {
		got := RemovedInOmni([]Entry{applied}, []omni.Machine{m1}, map[string]map[string]string{"m1": {"rack": "a1", "role": "worker", "other": "x"}})
		if len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})

	t.Run("one label removed in Omni", func(t *testing.T) {
		got := RemovedInOmni([]Entry{applied}, []omni.Machine{m1}, map[string]map[string]string{"m1": {"role": "worker"}})
		if len(got["e1"]) != 1 || got["e1"][0] != "rack" {
			t.Errorf("got %v", got)
		}
	})

	t.Run("value changed in Omni is not a removal", func(t *testing.T) {
		got := RemovedInOmni([]Entry{applied}, []omni.Machine{m1}, map[string]map[string]string{"m1": {"rack": "b2", "role": "worker"}})
		if len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})

	t.Run("all labels deleted (no MachineLabels resource)", func(t *testing.T) {
		got := RemovedInOmni([]Entry{applied}, []omni.Machine{m1}, map[string]map[string]string{})
		if len(got["e1"]) != 2 {
			t.Errorf("got %v", got)
		}
	})

	t.Run("machine gone from Omni: skipped", func(t *testing.T) {
		if got := RemovedInOmni([]Entry{applied}, nil, nil); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})

	t.Run("label already removed from the entry: skipped", func(t *testing.T) {
		x := applied
		x.Labels = map[string]string{"role": "worker"}
		got := RemovedInOmni([]Entry{x}, []omni.Machine{m1}, map[string]map[string]string{"m1": {"role": "worker"}})
		if len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
}

func TestAppliedNow(t *testing.T) {
	m1 := machine("m1", "aa:bb:cc:dd:ee:01")
	e := labelled("e1", "aa:bb:cc:dd:ee:01", map[string]string{"rack": "a1"})
	e.MachineID = "m1"
	if got := AppliedNow([]Entry{e}, []omni.Machine{m1}, map[string]map[string]string{"m1": {"rack": "a1"}}); got["e1"]["rack"] != "a1" {
		t.Errorf("in sync: %v", got)
	}
	if got := AppliedNow([]Entry{e}, []omni.Machine{m1}, map[string]map[string]string{}); len(got) != 0 {
		t.Errorf("not on the machine yet: %v", got)
	}
	e.AppliedLabels = map[string]string{"rack": "a1"}
	if got := AppliedNow([]Entry{e}, []omni.Machine{m1}, map[string]map[string]string{"m1": {"rack": "a1"}}); len(got) != 0 {
		t.Errorf("already recorded: %v", got)
	}
}

func TestPlanLabels_StaleManagedKey(t *testing.T) {
	// "rack" was removed in Omni and from the entry, but the annotation still
	// lists it: rewrite so the record matches.
	m1 := machine("m1", "aa:bb:cc:dd:ee:01")
	e := labelled("e1", "aa:bb:cc:dd:ee:01", map[string]string{"role": "worker"})
	cur := LabelState{MachineID: "m1", Labels: map[string]string{"role": "worker"}, Keys: []string{"rack", "role"}}
	if acts := PlanLabels([]Entry{e}, nil, []omni.Machine{m1}, []LabelState{cur}); len(acts) != 1 {
		t.Errorf("acts=%+v", acts)
	}
}
