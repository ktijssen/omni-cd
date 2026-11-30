package omni

import (
	"context"
	"fmt"
	"time"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	omniapi "github.com/siderolabs/omni/client/pkg/omni/resources/omni"
)

// LabelInventoryEntry marks config patches created by Omni CD for a machine
// inventory entry; its value is the entry ID. Only patches carrying it are
// ever updated or deleted by Omni CD.
const LabelInventoryEntry = "omni-cd/inventory-entry"

// InventoryPatch is a config patch in Omni created by Omni CD.
type InventoryPatch struct {
	ID        string
	MachineID string
	EntryID   string
	Data      string
}

// ListInventoryPatches returns every config patch Omni CD created for the
// machine inventory.
func ListInventoryPatches() ([]InventoryPatch, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.ConfigPatch](ctx, omniState,
		cosistate.WithLabelQuery(resource.LabelExists(LabelInventoryEntry)))
	if err != nil {
		return nil, err
	}
	out := make([]InventoryPatch, 0, list.Len())
	for p := range list.All() {
		if p.Metadata().Phase() != resource.PhaseRunning {
			continue
		}
		buf, err := p.TypedSpec().Value.GetUncompressedData()
		if err != nil {
			return nil, fmt.Errorf("config patch %s: %w", p.Metadata().ID(), err)
		}
		data := string(buf.Data())
		buf.Free()
		machineID, _ := p.Metadata().Labels().Get(omniapi.LabelMachine)
		entryID, _ := p.Metadata().Labels().Get(LabelInventoryEntry)
		out = append(out, InventoryPatch{ID: p.Metadata().ID(), MachineID: machineID, EntryID: entryID, Data: data})
	}
	return out, nil
}

// PutInventoryPatch creates or updates the machine-level config patch id for
// machineID. Omni applies it to the machine right away while it is in
// maintenance mode, and as part of its config once it joins a cluster.
//
// An existing patch with the same ID that Omni CD did not create is left
// alone and reported as an error.
func PutInventoryPatch(id, machineID, entryID, name, data string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	p := omniapi.NewConfigPatch(id)
	setInventoryPatch(p, machineID, entryID, name, data)
	if err := p.TypedSpec().Value.SetUncompressedData([]byte(data)); err != nil {
		return err
	}

	cur, err := safe.StateGet[*omniapi.ConfigPatch](ctx, omniState, p.Metadata())
	switch {
	case cosistate.IsNotFoundError(err):
		return omniState.Create(ctx, p)
	case err != nil:
		return err
	}
	if _, ours := cur.Metadata().Labels().Get(LabelInventoryEntry); !ours {
		return fmt.Errorf("config patch %s exists and was not created by Omni CD", id)
	}
	_, err = safe.StateUpdateWithConflicts(ctx, omniState, cur.Metadata(), func(r *omniapi.ConfigPatch) error {
		setInventoryPatch(r, machineID, entryID, name, data)
		return r.TypedSpec().Value.SetUncompressedData([]byte(data))
	})
	return err
}

func setInventoryPatch(p *omniapi.ConfigPatch, machineID, entryID, name, data string) {
	p.Metadata().Labels().Set(omniapi.LabelMachine, machineID)
	p.Metadata().Labels().Set(LabelInventoryEntry, entryID)
	p.Metadata().Annotations().Set(omniapi.ConfigPatchName, "Omni CD network: "+name)
	p.Metadata().Annotations().Set(omniapi.ConfigPatchDescription,
		"Static network for "+name+", managed by Omni CD (Machines). Changes here are overwritten.")
}

// DeleteInventoryPatch removes a config patch Omni CD created. A patch
// without the Omni CD label is never deleted.
func DeleteInventoryPatch(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	md := omniapi.NewConfigPatch(id).Metadata()
	cur, err := safe.StateGet[*omniapi.ConfigPatch](ctx, omniState, md)
	if cosistate.IsNotFoundError(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, ours := cur.Metadata().Labels().Get(LabelInventoryEntry); !ours {
		return fmt.Errorf("config patch %s was not created by Omni CD", id)
	}
	if err := omniState.TeardownAndDestroy(ctx, md); err != nil && !cosistate.IsNotFoundError(err) {
		return err
	}
	return nil
}
