package omni

import (
	"context"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	omniapi "github.com/siderolabs/omni/client/pkg/omni/resources/omni"
)

// WatchInventoryResources watches the resources the inventory reconciler
// writes: Omni CD's network config patches and every MachineLabels resource.
// onChange is called once both watches have delivered their initial contents
// (so changes missed while disconnected are picked up) and then on every
// change, including changes made by hand in Omni. Blocks until ctx is
// cancelled or the watch fails — run it in a goroutine.
func WatchInventoryResources(ctx context.Context, onChange func()) error {
	patchCh := make(chan safe.WrappedStateEvent[*omniapi.ConfigPatch], 64)
	if err := safe.StateWatchKind[*omniapi.ConfigPatch](ctx, omniState, omniapi.NewConfigPatch("").Metadata(), patchCh,
		cosistate.WithBootstrapContents(true),
		cosistate.WatchWithLabelQuery(resource.LabelExists(LabelInventoryEntry))); err != nil {
		return err
	}
	labelCh := make(chan safe.WrappedStateEvent[*omniapi.MachineLabels], 64)
	if err := safe.StateWatchKind[*omniapi.MachineLabels](ctx, omniState, omniapi.NewMachineLabels("").Metadata(), labelCh,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	patchesReady, labelsReady := false, false
	handle := func(t cosistate.EventType, err error, ready *bool) error {
		switch t {
		case cosistate.Bootstrapped:
			*ready = true
		case cosistate.Errored:
			return err
		case cosistate.Created, cosistate.Updated, cosistate.Destroyed:
		default:
			return nil
		}
		// Initial contents arrive as one Created event per resource; report
		// them once, when both lists are complete.
		if patchesReady && labelsReady {
			onChange()
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-patchCh:
			if err := handle(event.Type(), event.Error(), &patchesReady); err != nil {
				return err
			}
		case event := <-labelCh:
			if err := handle(event.Type(), event.Error(), &labelsReady); err != nil {
				return err
			}
		}
	}
}
