package omni

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/cosi-project/runtime/pkg/safe"
	omniapi "github.com/siderolabs/omni/client/pkg/omni/resources/omni"
)

// AnnotationInventoryLabels lists (as a JSON array) the label keys on a
// MachineLabels resource that Omni CD manages. MachineLabels is shared with
// the Omni UI and Omni itself (platform tags), so Omni CD only ever changes
// these keys and leaves every other label alone.
const AnnotationInventoryLabels = "omni-cd/managed-labels"

// AnnotationRuleLabels lists (as a JSON array) the managed keys that come
// from label rules (matched over LLDP) rather than from an inventory entry.
// They are kept while a machine's LLDP neighbors cannot be read.
const AnnotationRuleLabels = "omni-cd/rule-labels"

// MachineLabelSet is a machine's MachineLabels resource: all its labels,
// the keys Omni CD manages, and which of those come from label rules.
type MachineLabelSet struct {
	MachineID string
	Labels    map[string]string
	Managed   []string
	RuleKeys  []string
}

// ListMachineLabels returns the MachineLabels of every machine that has one.
func ListMachineLabels() ([]MachineLabelSet, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.MachineLabels](ctx, omniState)
	if err != nil {
		return nil, err
	}
	out := make([]MachineLabelSet, 0, list.Len())
	for r := range list.All() {
		out = append(out, MachineLabelSet{
			MachineID: r.Metadata().ID(),
			Labels:    r.Metadata().Labels().Raw(),
			Managed:   annotationKeys(r, AnnotationInventoryLabels),
			RuleKeys:  annotationKeys(r, AnnotationRuleLabels),
		})
	}
	return out, nil
}

func annotationKeys(r *omniapi.MachineLabels, annotation string) []string {
	raw, ok := r.Metadata().Annotations().Get(annotation)
	if !ok || raw == "" {
		return nil
	}
	var keys []string
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		return nil
	}
	return keys
}

// SetInventoryLabels makes labels the set of Omni CD-managed labels on the
// machine: keys Omni CD set before but that are not in labels are removed,
// labels are set, and all other labels are kept. ruleKeys records which of
// the keys come from label rules. An empty labels map removes every Omni
// CD-managed label. The MachineLabels resource is created when the machine
// has none yet.
func SetInventoryLabels(machineID string, labels map[string]string, ruleKeys []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return safe.StateModify(ctx, omniState, omniapi.NewMachineLabels(machineID), func(r *omniapi.MachineLabels) error {
		for _, k := range annotationKeys(r, AnnotationInventoryLabels) {
			if _, keep := labels[k]; !keep {
				r.Metadata().Labels().Delete(k)
			}
		}
		for k, v := range labels {
			r.Metadata().Labels().Set(k, v)
		}
		if err := setKeysAnnotation(r, AnnotationInventoryLabels, slices.Sorted(maps.Keys(labels))); err != nil {
			return err
		}
		return setKeysAnnotation(r, AnnotationRuleLabels, slices.Sorted(slices.Values(ruleKeys)))
	})
}

// setKeysAnnotation stores keys as a JSON array, or removes the annotation
// when there are none.
func setKeysAnnotation(r *omniapi.MachineLabels, annotation string, keys []string) error {
	if len(keys) == 0 {
		r.Metadata().Annotations().Delete(annotation)
		return nil
	}
	data, err := json.Marshal(keys)
	if err != nil {
		return fmt.Errorf("label keys: %w", err)
	}
	r.Metadata().Annotations().Set(annotation, string(data))
	return nil
}
