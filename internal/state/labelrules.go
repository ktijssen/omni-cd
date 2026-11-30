package state

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"omni-cd/internal/inventory"
)

// ErrLabelRuleNotFound is returned for an unknown label rule ID.
var ErrLabelRuleNotFound = errors.New("label rule not found")

// MaxLabelRules bounds the number of label rules.
const MaxLabelRules = 200

// LabelRuleView is a label rule plus the machines it currently matches, as
// shown in the UI.
type LabelRuleView struct {
	inventory.LabelRule
	Machines []LabelRuleMachine `json:"machines"`
}

// LabelRuleMachine is a machine a rule matches and the labels it gives it.
type LabelRuleMachine struct {
	ID       string            `json:"id"`
	Hostname string            `json:"hostname,omitempty"`
	Cluster  string            `json:"cluster,omitempty"`
	Labels   map[string]string `json:"labels"`
	// Conflicts are keys another rule (or another switch port) gives a
	// different value; they are not set.
	Conflicts []string `json:"conflicts,omitempty"`
	// Overridden are keys the machine's own inventory entry sets instead.
	Overridden []string `json:"overridden,omitempty"`
}

// GetLabelRules returns a copy of the label rules.
func (s *AppState) GetLabelRules() []inventory.LabelRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneRules(s.labelRules)
}

// CreateLabelRule validates r, gives it an ID and stores it.
func (s *AppState) CreateLabelRule(r inventory.LabelRule) (inventory.LabelRule, error) {
	r.Normalize()
	if err := r.Validate(); err != nil {
		return inventory.LabelRule{}, err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return inventory.LabelRule{}, err
	}
	r.ID = hex.EncodeToString(b)

	s.mu.Lock()
	if len(s.labelRules) >= MaxLabelRules {
		s.mu.Unlock()
		return inventory.LabelRule{}, fmt.Errorf("at most %d label rules", MaxLabelRules)
	}
	if err := s.checkRuleLocked(r); err != nil {
		s.mu.Unlock()
		return inventory.LabelRule{}, err
	}
	s.labelRules = append(s.labelRules, inventory.CloneRule(r))
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	s.RequestInventorySync()
	return r, nil
}

// UpdateLabelRule replaces the rule with r.ID.
func (s *AppState) UpdateLabelRule(r inventory.LabelRule) error {
	r.Normalize()
	if err := r.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	idx := s.ruleIndexLocked(r.ID)
	if idx < 0 {
		s.mu.Unlock()
		return ErrLabelRuleNotFound
	}
	if err := s.checkRuleLocked(r); err != nil {
		s.mu.Unlock()
		return err
	}
	s.labelRules[idx] = inventory.CloneRule(r)
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	s.RequestInventorySync()
	return nil
}

// DeleteLabelRule removes the rule and returns its name.
func (s *AppState) DeleteLabelRule(id string) (string, error) {
	s.mu.Lock()
	idx := s.ruleIndexLocked(id)
	if idx < 0 {
		s.mu.Unlock()
		return "", ErrLabelRuleNotFound
	}
	name := s.labelRules[idx].Name
	s.labelRules = slices.Delete(s.labelRules, idx, idx+1)
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	s.RequestInventorySync()
	return name, nil
}

// checkRuleLocked rejects a rule whose name is already used. Caller holds
// s.mu.
func (s *AppState) checkRuleLocked(r inventory.LabelRule) error {
	for _, o := range s.labelRules {
		if o.ID != r.ID && strings.EqualFold(o.Name, r.Name) {
			return fmt.Errorf("a label rule named %q already exists", o.Name)
		}
	}
	return nil
}

func (s *AppState) ruleIndexLocked(id string) int {
	return slices.IndexFunc(s.labelRules, func(r inventory.LabelRule) bool { return r.ID == id })
}

// labelRuleViewsLocked builds the UI view of every rule. Caller holds s.mu.
func (s *AppState) labelRuleViewsLocked() []LabelRuleView {
	out := make([]LabelRuleView, 0, len(s.labelRules))
	if len(s.labelRules) == 0 {
		return out
	}
	machines := s.machinesWithLLDPLocked()

	// The labels each machine's own entry sets, which win over rules.
	entryLabels := map[string]map[string]string{}
	for _, e := range s.inventory {
		if ms := inventory.Matching(e, machines); len(ms) == 1 && len(e.Labels) > 0 {
			entryLabels[ms[0].ID] = e.Labels
		}
	}

	byRule := map[string][]LabelRuleMachine{}
	for _, m := range machines {
		res := inventory.EvaluateRules(s.labelRules, m)
		for ruleID, labels := range res.ByRule {
			rm := LabelRuleMachine{ID: m.ID, Hostname: m.Hostname, Cluster: m.Cluster, Labels: labels}
			for _, k := range inventory.SortedKeys(labels) {
				if slices.Contains(res.Conflicts, k) {
					rm.Conflicts = append(rm.Conflicts, k)
				}
				if _, own := entryLabels[m.ID][k]; own {
					rm.Overridden = append(rm.Overridden, k)
				}
			}
			byRule[ruleID] = append(byRule[ruleID], rm)
		}
	}
	for _, r := range s.labelRules {
		ms := byRule[r.ID]
		slices.SortFunc(ms, func(a, b LabelRuleMachine) int {
			return strings.Compare(a.Hostname+"\x00"+a.ID, b.Hostname+"\x00"+b.ID)
		})
		if ms == nil {
			ms = []LabelRuleMachine{}
		}
		out = append(out, LabelRuleView{LabelRule: inventory.CloneRule(r), Machines: ms})
	}
	return out
}

func cloneRules(in []inventory.LabelRule) []inventory.LabelRule {
	if in == nil {
		return nil
	}
	out := make([]inventory.LabelRule, len(in))
	for i, r := range in {
		out[i] = inventory.CloneRule(r)
	}
	return out
}
