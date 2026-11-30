package omni

import (
	"testing"

	omnispec "github.com/siderolabs/omni/client/api/omni/specs"
	omniapi "github.com/siderolabs/omni/client/pkg/omni/resources/omni"
)

func TestRedactKernelArgs(t *testing.T) {
	got := redactKernelArgs([]string{
		"siderolink.api=https://x.omni.siderolabs.io?jointoken=s3cr3t&grpc_tunnel=true",
		"talos.dashboard.disabled=1",
	})
	if got[0] != "siderolink.api=https://x.omni.siderolabs.io?jointoken=<redacted>&grpc_tunnel=true" || got[1] != "talos.dashboard.disabled=1" {
		t.Errorf("redacted = %q", got)
	}
}

func TestMachineFromStatus(t *testing.T) {
	r := omniapi.NewMachineStatus("4c4c4544-0042")
	r.Metadata().Labels().Set(omniapi.MachineStatusLabelAvailable, "")
	r.Metadata().Labels().Set(omniapi.MachineStatusLabelArch, "amd64")
	r.Metadata().Labels().Set("rack", "a1")
	r.TypedSpec().Value = &omnispec.MachineStatusSpec{
		TalosVersion: "v1.12.0",
		Connected:    true,
		Maintenance:  true,
		Cluster:      "",
		Role:         omnispec.MachineStatusSpec_WORKER, // ignored without a cluster
		PowerState:   omnispec.MachineStatusSpec_POWER_STATE_UNSUPPORTED,
		Hardware: &omnispec.MachineStatusSpec_HardwareStatus{
			Arch: "amd64",
			Processors: []*omnispec.MachineStatusSpec_HardwareStatus_Processor{
				{CoreCount: 8, ThreadCount: 16, Frequency: 3000, Description: "EPYC", Manufacturer: "AMD"},
			},
			MemoryModules: []*omnispec.MachineStatusSpec_HardwareStatus_MemoryModule{{SizeMb: 16384}, {SizeMb: 16384}},
			Blockdevices: []*omnispec.MachineStatusSpec_HardwareStatus_BlockDevice{
				{LinuxName: "/dev/nvme0n1", DevPath: "/dev/nvme0n1", Serial: "S123", Size: 1 << 40, SystemDisk: true, Type: "nvme", BusPath: "/pci0000:00/0000:00:01.0/nvme"},
				{LinuxName: "/dev/dm-0", DevPath: "/dev/dm-0", Size: 1 << 30, Transport: "dm", BusPath: "/virtual"},
				{LinuxName: "/dev/sr0", Cdrom: true},
			},
		},
		Network: &omnispec.MachineStatusSpec_NetworkStatus{
			Hostname:  "talos-abc",
			Addresses: []string{"10.0.0.5/24"},
			NetworkLinks: []*omnispec.MachineStatusSpec_NetworkStatus_NetworkLinkStatus{
				{LinuxName: "eth0", HardwareAddress: "aa:bb:cc:dd:ee:ff", SpeedMbps: 10000, LinkUp: true},
			},
		},
	}

	m := machineFromStatus(r)
	if m.ID != "4c4c4544-0042" || m.Hostname != "talos-abc" || !m.Connected || !m.Maintenance || !m.Available || m.Installed {
		t.Errorf("identity/status = %+v", m)
	}
	if m.Role != "" || m.PowerState != "" {
		t.Errorf("role %q / power %q should be empty", m.Role, m.PowerState)
	}
	if m.MemoryMB != 32768 || len(m.CPUs) != 1 || m.CPUs[0].Cores != 8 {
		t.Errorf("cpu/memory = %+v / %d", m.CPUs, m.MemoryMB)
	}
	if len(m.Disks) != 2 || m.Disks[0].Serial != "S123" || !m.Disks[0].SystemDisk || m.Disks[0].Virtual || !m.Disks[1].Virtual {
		t.Errorf("disks (cdrom dropped, dm-0 virtual) = %+v", m.Disks)
	}
	if len(m.Links) != 1 || m.Links[0].MAC != "aa:bb:cc:dd:ee:ff" || !m.Links[0].Up {
		t.Errorf("links = %+v", m.Links)
	}
	if len(m.Labels) != 1 || m.Labels["rack"] != "a1" {
		t.Errorf("labels must keep only user labels: %v", m.Labels)
	}

	r.TypedSpec().Value.Cluster = "prod"
	r.TypedSpec().Value.Role = omnispec.MachineStatusSpec_CONTROL_PLANE
	r.TypedSpec().Value.PowerState = omnispec.MachineStatusSpec_POWER_STATE_ON
	if m := machineFromStatus(r); m.Role != "controlplane" || m.Cluster != "prod" || m.PowerState != "on" {
		t.Errorf("in cluster: role %q cluster %q power %q", m.Role, m.Cluster, m.PowerState)
	}
}
