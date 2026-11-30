package inventory

import (
	"maps"
	"slices"
	"sort"

	"omni-cd/internal/omni"
)

// LabelState is what Omni CD manages on a machine: the managed keys (from
// the annotation), the values those keys currently have, and which of the
// keys come from label rules.
type LabelState struct {
	MachineID string
	Labels    map[string]string
	Keys      []string
	RuleKeys  []string
}

// LabelStates turns the MachineLabels of all machines into the managed state
// per machine, plus every machine's full label set.
func LabelStates(sets []omni.MachineLabelSet) (managed []LabelState, all map[string]map[string]string) {
	all = make(map[string]map[string]string, len(sets))
	for _, s := range sets {
		all[s.MachineID] = s.Labels
		if len(s.Managed) == 0 {
			continue
		}
		vals := make(map[string]string, len(s.Managed))
		for _, k := range s.Managed {
			if v, ok := s.Labels[k]; ok {
				vals[k] = v
			}
		}
		managed = append(managed, LabelState{MachineID: s.MachineID, Labels: vals, Keys: s.Managed, RuleKeys: s.RuleKeys})
	}
	return managed, all
}

// RemovedInOmni returns, per entry ID, the label keys that were removed from
// the machine in Omni: they are in the entry and were confirmed on its bound
// machine (AppliedLabels), but the machine no longer has them. all holds the
// full labels of every machine with a MachineLabels resource; a machine
// without one has no labels left. Machines gone from Omni are skipped.
func RemovedInOmni(entries []Entry, machines []omni.Machine, all map[string]map[string]string) map[string][]string {
	exists := make(map[string]bool, len(machines))
	for _, m := range machines {
		exists[m.ID] = true
	}
	out := make(map[string][]string)
	for _, e := range entries {
		if e.MachineID == "" || !exists[e.MachineID] || len(e.AppliedLabels) == 0 {
			continue
		}
		have := all[e.MachineID]
		var removed []string
		for k := range e.AppliedLabels {
			if _, inEntry := e.Labels[k]; !inEntry {
				continue
			}
			if _, onMachine := have[k]; !onMachine {
				removed = append(removed, k)
			}
		}
		if len(removed) > 0 {
			sort.Strings(removed)
			out[e.ID] = removed
		}
	}
	return out
}

// AppliedNow returns, per entry ID, the labels to record as applied: the
// entry's labels when its single matched machine now carries all of them as
// Omni CD-managed labels (after the writes of this pass, in managed; label
// rules may have added more).
// Entries whose record is already right are left out.
func AppliedNow(entries []Entry, machines []omni.Machine, managed map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string)
	for _, e := range entries {
		ms := Matching(e, machines)
		if len(ms) != 1 || ms[0].ID != e.MachineID {
			continue
		}
		if !containsLabels(managed[e.MachineID], e.Labels) || equalLabels(e.AppliedLabels, e.Labels) {
			continue
		}
		out[e.ID] = maps.Clone(e.Labels)
	}
	return out
}

// LabelAction sets the Omni CD-managed labels of a machine to Labels; an
// empty map removes all of them. RuleKeys are the keys that come from label
// rules.
type LabelAction struct {
	MachineID string
	EntryID   string
	EntryName string
	Labels    map[string]string
	RuleKeys  []string
}

// PlanLabels returns the label changes that make each machine carry exactly
// the labels of its inventory entry plus those of the label rules matching
// its LLDP neighbors (as far as Omni CD manages them). An entry's label wins
// over a rule's label with the same key.
//
// Labels are set on machines in a cluster too: unlike the network patch they
// do not change the machine's config. Nothing changes for a machine matched
// ambiguously by entries (conflict), or one an entry is bound to but does
// not match right now (e.g. LLDP not read yet). While a machine's LLDP is not
// known (not read yet, or the read failed), its rule labels stay as they are.
// Managed labels are removed from machines nothing asks for them any more;
// machines gone from Omni are skipped, as Omni removes their MachineLabels
// itself.
func PlanLabels(entries []Entry, rules []LabelRule, machines []omni.Machine, current []LabelState) []LabelAction {
	exists := make(map[string]bool, len(machines))
	for _, m := range machines {
		exists[m.ID] = true
	}

	byEntry := make(map[string]LabelAction) // machine ID -> entry labels
	keep := make(map[string]bool)           // machines left as they are
	entriesByMachine := make(map[string]int)
	matched := make(map[string]string) // entry ID -> machine ID
	for _, e := range entries {
		ms := Matching(e, machines)
		if len(ms) == 1 {
			matched[e.ID] = ms[0].ID
			entriesByMachine[ms[0].ID]++
			continue
		}
		if len(ms) > 1 {
			for _, m := range ms {
				keep[m.ID] = true
			}
		}
		if exists[e.MachineID] {
			keep[e.MachineID] = true
		}
	}
	for _, e := range entries {
		id, ok := matched[e.ID]
		if !ok {
			continue
		}
		if entriesByMachine[id] > 1 {
			keep[id] = true
			continue
		}
		byEntry[id] = LabelAction{MachineID: id, EntryID: e.ID, EntryName: e.DisplayName(), Labels: e.Labels}
	}

	cur := make(map[string]LabelState, len(current))
	for _, c := range current {
		cur[c.MachineID] = c
	}
	ruleKeys := RuleKeys(rules)

	var actions []LabelAction
	for _, m := range machines {
		if keep[m.ID] {
			continue
		}
		c := cur[m.ID]
		var fromRules map[string]string
		if LLDPKnown(m) {
			fromRules = EvaluateRules(rules, m).Labels
		} else {
			// Keep what the rules set before, as long as a rule still has
			// that key.
			for _, k := range c.RuleKeys {
				if v, ok := c.Labels[k]; ok && ruleKeys[k] {
					if fromRules == nil {
						fromRules = map[string]string{}
					}
					fromRules[k] = v
				}
			}
		}
		want := byEntry[m.ID]
		want.MachineID = m.ID
		merged := make(map[string]string, len(fromRules)+len(want.Labels))
		var rk []string
		for k, v := range fromRules {
			if _, own := want.Labels[k]; !own {
				merged[k] = v
				rk = append(rk, k)
			}
		}
		maps.Copy(merged, want.Labels)
		sort.Strings(rk)
		want.Labels, want.RuleKeys = merged, rk
		if len(merged) == 0 {
			want.Labels = nil
		}
		if equalLabels(c.Labels, want.Labels) && sameKeys(c.Keys, want.Labels) && slices.Equal(sortedCopy(c.RuleKeys), rk) {
			continue
		}
		actions = append(actions, want)
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i].MachineID < actions[j].MachineID })
	return actions
}

func sortedCopy(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	out := slices.Clone(s)
	sort.Strings(out)
	return out
}

// containsLabels reports whether have holds every label of want.
func containsLabels(have, want map[string]string) bool {
	for k, v := range want {
		if hv, ok := have[k]; !ok || hv != v {
			return false
		}
	}
	return true
}

// sameKeys reports whether the managed keys recorded on a machine are
// exactly the keys of want (a key removed in Omni stays in the record until
// Omni CD rewrites it).
func sameKeys(keys []string, want map[string]string) bool {
	if len(keys) != len(want) {
		return false
	}
	for _, k := range keys {
		if _, ok := want[k]; !ok {
			return false
		}
	}
	return true
}

func equalLabels(a, b map[string]string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return maps.Equal(a, b)
}
