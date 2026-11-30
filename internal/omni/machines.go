package omni

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	omnispec "github.com/siderolabs/omni/client/api/omni/specs"
	omniapi "github.com/siderolabs/omni/client/pkg/omni/resources/omni"
)

// Machine is the inventory view of a machine registered with Omni, built
// from its MachineStatus resource.
type Machine struct {
	// ID is the machine UUID (SMBIOS system UUID unless overridden).
	ID       string `json:"id"`
	Hostname string `json:"hostname,omitempty"`

	Connected   bool `json:"connected"`
	Maintenance bool `json:"maintenance"`
	// Available is true when the machine can be added to a cluster.
	Available bool `json:"available"`
	// Installed is true when Talos is installed on a disk.
	Installed bool `json:"installed"`
	// PowerState is "on" or "off" when a bare metal provider reports it.
	PowerState string `json:"powerState,omitempty"`
	LastError  string `json:"lastError,omitempty"`

	Cluster string `json:"cluster,omitempty"`
	// Role is "controlplane" or "worker" when the machine is in a cluster.
	Role string `json:"role,omitempty"`

	TalosVersion        string   `json:"talosVersion,omitempty"`
	InitialTalosVersion string   `json:"initialTalosVersion,omitempty"`
	SchematicID         string   `json:"schematicId,omitempty"`
	Extensions          []string `json:"extensions,omitempty"`
	KernelArgs          []string `json:"kernelArgs,omitempty"`
	SecureBoot          bool     `json:"secureBoot,omitempty"`
	BootedWithUKI       bool     `json:"bootedWithUki,omitempty"`

	Arch         string `json:"arch,omitempty"`
	Platform     string `json:"platform,omitempty"`
	Region       string `json:"region,omitempty"`
	Zone         string `json:"zone,omitempty"`
	InstanceType string `json:"instanceType,omitempty"`
	InstanceID   string `json:"instanceId,omitempty"`

	ManagementAddress string        `json:"managementAddress,omitempty"`
	Addresses         []string      `json:"addresses,omitempty"`
	DefaultGateways   []string      `json:"defaultGateways,omitempty"`
	Links             []MachineLink `json:"links,omitempty"`

	CPUs          []MachineCPU    `json:"cpus,omitempty"`
	MemoryMB      uint64          `json:"memoryMB,omitempty"`
	MemoryModules []MachineMemory `json:"memoryModules,omitempty"`
	Disks         []MachineDisk   `json:"disks,omitempty"`

	// Labels are the user labels on the machine (omni.sidero.dev/* dropped).
	Labels map[string]string `json:"labels,omitempty"`
	// LLDP lists the switch ports seen on the machine's links (Talos 1.15+).
	// It is not part of MachineStatus: Omni CD reads it from Talos and
	// merges it in.
	LLDP []LLDPNeighbor `json:"lldp,omitempty"`
	// LLDPStatus is the result of the last LLDP read: "ok" (LLDP is read;
	// LLDP may still be empty), "unavailable" (Talos does not report LLDP)
	// or "error: …". Empty when LLDP was not read (not connected or Talos
	// before 1.15).
	LLDPStatus string `json:"lldpStatus,omitempty"`
	// CreatedAt is when the machine first registered with Omni.
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

// MachineLink is a physical network interface.
type MachineLink struct {
	Name        string `json:"name"`
	MAC         string `json:"mac,omitempty"`
	SpeedMbps   uint32 `json:"speedMbps,omitempty"`
	Up          bool   `json:"up"`
	Description string `json:"description,omitempty"`
}

// MachineCPU is one processor socket.
type MachineCPU struct {
	Description  string `json:"description,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Cores        uint32 `json:"cores,omitempty"`
	Threads      uint32 `json:"threads,omitempty"`
	FrequencyMHz uint32 `json:"frequencyMHz,omitempty"`
}

// MachineMemory is one memory module.
type MachineMemory struct {
	SizeMB      uint32 `json:"sizeMB"`
	Description string `json:"description,omitempty"`
}

// MachineDisk is a block device (CD-ROMs are left out).
type MachineDisk struct {
	Path       string `json:"path"`
	Model      string `json:"model,omitempty"`
	Serial     string `json:"serial,omitempty"`
	WWID       string `json:"wwid,omitempty"`
	Type       string `json:"type,omitempty"`
	Transport  string `json:"transport,omitempty"`
	SizeBytes  uint64 `json:"sizeBytes"`
	SystemDisk bool   `json:"systemDisk,omitempty"`
	Readonly   bool   `json:"readonly,omitempty"`
	BusPath    string `json:"busPath,omitempty"`
	// Virtual marks devices without hardware behind them (device-mapper,
	// NVMe-oF volumes, loop devices): their bus path starts with /virtual.
	Virtual bool `json:"virtual,omitempty"`
}

// secretArg matches credentials in kernel args, e.g. the SideroLink join
// token in siderolink.api=https://…?jointoken=… .
var secretArg = regexp.MustCompile(`(?i)((?:join)?token=)[^&\s]+`)

// redactKernelArgs masks credentials so the inventory never exposes them to
// viewers.
func redactKernelArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = secretArg.ReplaceAllString(a, "${1}<redacted>")
	}
	return out
}

// machineFromStatus converts an Omni MachineStatus into a Machine.
func machineFromStatus(r *omniapi.MachineStatus) Machine {
	md := r.Metadata()
	spec := r.TypedSpec().Value
	_, available := md.Labels().Get(omniapi.MachineStatusLabelAvailable)
	_, installed := md.Labels().Get(omniapi.MachineStatusLabelInstalled)

	m := Machine{
		ID:                  md.ID(),
		Hostname:            spec.GetNetwork().GetHostname(),
		Connected:           spec.GetConnected(),
		Maintenance:         spec.GetMaintenance(),
		Available:           available,
		Installed:           installed,
		LastError:           spec.GetLastError(),
		Cluster:             spec.GetCluster(),
		TalosVersion:        spec.GetTalosVersion(),
		InitialTalosVersion: spec.GetInitialTalosVersion(),
		SchematicID:         spec.GetSchematic().GetFullId(),
		Extensions:          spec.GetSchematic().GetExtensions(),
		KernelArgs:          redactKernelArgs(spec.GetSchematic().GetKernelArgs()),
		SecureBoot:          spec.GetSecurityState().GetSecureBoot(),
		BootedWithUKI:       spec.GetSecurityState().GetBootedWithUki(),
		Arch:                spec.GetHardware().GetArch(),
		Platform:            spec.GetPlatformMetadata().GetPlatform(),
		Region:              spec.GetPlatformMetadata().GetRegion(),
		Zone:                spec.GetPlatformMetadata().GetZone(),
		InstanceType:        spec.GetPlatformMetadata().GetInstanceType(),
		InstanceID:          spec.GetPlatformMetadata().GetInstanceId(),
		ManagementAddress:   spec.GetManagementAddress(),
		Addresses:           spec.GetNetwork().GetAddresses(),
		DefaultGateways:     spec.GetNetwork().GetDefaultGateways(),
		Labels:              UserLabels(md.Labels().Raw()),
		CreatedAt:           md.Created(),
	}

	if m.Cluster != "" {
		switch spec.GetRole() {
		case omnispec.MachineStatusSpec_CONTROL_PLANE:
			m.Role = "controlplane"
		case omnispec.MachineStatusSpec_WORKER:
			m.Role = "worker"
		}
	}
	switch spec.GetPowerState() {
	case omnispec.MachineStatusSpec_POWER_STATE_ON:
		m.PowerState = "on"
	case omnispec.MachineStatusSpec_POWER_STATE_OFF:
		m.PowerState = "off"
	}

	for _, l := range spec.GetNetwork().GetNetworkLinks() {
		m.Links = append(m.Links, MachineLink{
			Name:        l.GetLinuxName(),
			MAC:         l.GetHardwareAddress(),
			SpeedMbps:   l.GetSpeedMbps(),
			Up:          l.GetLinkUp(),
			Description: l.GetDescription(),
		})
	}
	for _, p := range spec.GetHardware().GetProcessors() {
		m.CPUs = append(m.CPUs, MachineCPU{
			Description:  p.GetDescription(),
			Manufacturer: p.GetManufacturer(),
			Cores:        p.GetCoreCount(),
			Threads:      p.GetThreadCount(),
			FrequencyMHz: p.GetFrequency(),
		})
	}
	for _, mm := range spec.GetHardware().GetMemoryModules() {
		m.MemoryMB += uint64(mm.GetSizeMb())
		m.MemoryModules = append(m.MemoryModules, MachineMemory{SizeMB: mm.GetSizeMb(), Description: mm.GetDescription()})
	}
	for _, d := range spec.GetHardware().GetBlockdevices() {
		if d.GetCdrom() {
			continue
		}
		path := d.GetDevPath()
		if path == "" {
			path = d.GetLinuxName()
		}
		m.Disks = append(m.Disks, MachineDisk{
			Path:       path,
			Model:      d.GetModel(),
			Serial:     d.GetSerial(),
			WWID:       d.GetWwid(),
			Type:       d.GetType(),
			Transport:  d.GetTransport(),
			SizeBytes:  d.GetSize(),
			SystemDisk: d.GetSystemDisk(),
			Readonly:   d.GetReadonly(),
			BusPath:    d.GetBusPath(),
			Virtual:    strings.HasPrefix(d.GetBusPath(), "/virtual"),
		})
	}
	return m
}

// WatchMachines watches MachineStatus resources and calls onUpdate with every
// machine known to Omni, sorted by ID: once when the initial list has been
// delivered and then on every change. Blocks until ctx is cancelled — run it
// in a goroutine. Returns an error only if the watch cannot be set up.
func WatchMachines(ctx context.Context, onUpdate func([]Machine)) error {
	ch := make(chan safe.WrappedStateEvent[*omniapi.MachineStatus], 64)
	if err := safe.StateWatchKind[*omniapi.MachineStatus](ctx, omniState, omniapi.NewMachineStatus("").Metadata(), ch,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	machines := make(map[string]Machine)
	snapshot := func() []Machine {
		out := make([]Machine, 0, len(machines))
		for _, m := range machines {
			out = append(out, m)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return out
	}

	// As in WatchMachineClasses, emit once on Bootstrapped instead of once per
	// pre-existing machine.
	bootstrapped := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-ch:
			switch event.Type() {
			case cosistate.Bootstrapped:
				bootstrapped = true
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				machines[r.Metadata().ID()] = machineFromStatus(r)
			case cosistate.Destroyed:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				delete(machines, r.Metadata().ID())
			case cosistate.Errored:
				return event.Error()
			default:
				continue
			}
			if bootstrapped {
				onUpdate(snapshot())
			}
		}
	}
}
