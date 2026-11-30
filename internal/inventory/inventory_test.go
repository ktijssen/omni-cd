package inventory

import (
	"fmt"
	"strings"
	"testing"

	"omni-cd/internal/omni"
)

func entry(id, mac, addr string) Entry {
	e := Entry{ID: id, Name: "node-" + id, MAC: mac, Address: addr, Gateway: "10.0.12.1"}
	if err := e.Normalize(); err != nil {
		panic(err)
	}
	return e
}

func TestNormalizeMAC(t *testing.T) {
	for _, in := range []string{"AA:BB:CC:DD:EE:FF", "aa-bb-cc-dd-ee-ff", " aabb.ccdd.eeff "} {
		if got, err := NormalizeMAC(in); err != nil || got != "aa:bb:cc:dd:ee:ff" {
			t.Errorf("NormalizeMAC(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "aa:bb:cc", "zz:bb:cc:dd:ee:ff", "00:00:00:00:fe:80:00:00:00:00:00:00:00:00:00:00:00:00:00:01"} {
		if _, err := NormalizeMAC(in); err == nil {
			t.Errorf("NormalizeMAC(%q) should fail", in)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := entry("1", "aa:bb:cc:dd:ee:01", "10.0.12.11/24")
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid entry: %v", err)
	}
	cases := map[string]func(e *Entry){
		"long name":         func(e *Entry) { e.Name = strings.Repeat("x", 65) },
		"multicast mac":     func(e *Entry) { e.MAC = "01:00:5e:00:00:01" },
		"no prefix":         func(e *Entry) { e.Address = "10.0.12.11" },
		"network address":   func(e *Entry) { e.Address = "10.0.12.0/24" },
		"broadcast address": func(e *Entry) { e.Address = "10.0.12.255/24" },
		"loopback":          func(e *Entry) { e.Address = "127.0.0.2/8"; e.Gateway = "" },
		"gateway outside":   func(e *Entry) { e.Gateway = "10.0.13.1" },
		"gateway is self":   func(e *Entry) { e.Gateway = "10.0.12.11" },
		"gateway family":    func(e *Entry) { e.Gateway = "fd00::1" },
		"bad dns":           func(e *Entry) { e.Nameservers = []string{"dns.example.com"} },
		"bad interface":     func(e *Entry) { e.Interface = "eth 0" },
		"long interface":    func(e *Entry) { e.Interface = "averyveryverylongname" },
		"too many dns":      func(e *Entry) { e.Nameservers = []string{"1.1.1.1", "1.0.0.1", "8.8.8.8", "8.8.4.4", "9.9.9.9"} },
	}
	for name, mutate := range cases {
		e := ok
		mutate(&e)
		if err := e.Validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	v6 := Entry{Name: "v6", MAC: "aa:bb:cc:dd:ee:02", Address: "fd00::11/64", Gateway: "fd00::1"}
	if err := v6.Validate(); err != nil {
		t.Errorf("IPv6 entry: %v", err)
	}
	p31 := Entry{Name: "p2p", MAC: "aa:bb:cc:dd:ee:03", Address: "10.0.0.0/31"}
	if err := p31.Validate(); err != nil {
		t.Errorf("/31 entry: %v", err)
	}
}

func TestPatch(t *testing.T) {
	e := entry("1", "AA-BB-CC-DD-EE-01", "10.0.12.11/24")
	e.Nameservers = []string{"1.1.1.1"}
	p, err := e.Patch("enp1s0f0")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"kind: LinkConfig", "name: enp1s0f0", "address: 10.0.12.11/24", "gateway: 10.0.12.1",
		"kind: ResolverConfig", "address: 1.1.1.1",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("patch missing %q:\n%s", want, p)
		}
	}
	for _, unwanted := range []string{"LinkAliasConfig", "machine:"} {
		if strings.Contains(p, unwanted) {
			t.Errorf("patch must not contain %q:\n%s", unwanted, p)
		}
	}

	e.Gateway, e.Nameservers = "", nil
	if p, err := e.Patch("eth0"); err != nil || strings.Contains(p, "routes") || strings.Contains(p, "ResolverConfig") {
		t.Errorf("minimal patch = %q, %v", p, err)
	}
	if _, err := e.Patch(""); err == nil {
		t.Error("a patch without interface name must fail")
	}
}

func TestTalosSupported(t *testing.T) {
	for v, want := range map[string]bool{"v1.12.0": true, "v1.14.5": true, "1.12.1": true, "v2.0.0": true, "v1.11.6": false, "v1.9.0": false, "": false, "garbage": false} {
		if got := talosSupported(v); got != want {
			t.Errorf("talosSupported(%q) = %v", v, got)
		}
	}
}

func machine(id, mac string, opts ...func(*omni.Machine)) omni.Machine {
	m := omni.Machine{ID: id, Connected: true, TalosVersion: "v1.14.0", Links: []omni.MachineLink{{Name: "eth0", MAC: mac}}}
	for _, o := range opts {
		o(&m)
	}
	return m
}

func inCluster(c string) func(*omni.Machine) { return func(m *omni.Machine) { m.Cluster = c } }

func TestPlan(t *testing.T) {
	e1 := entry("e1", "aa:bb:cc:dd:ee:01", "10.0.12.11/24")
	data1, _ := e1.Patch("eth0")

	t.Run("waiting", func(t *testing.T) {
		acts, st := Plan([]Entry{e1}, nil, nil)
		if len(acts) != 0 || st["e1"].State != StateWaiting {
			t.Errorf("acts=%+v st=%+v", acts, st)
		}
	})

	t.Run("patch names the machine's interface with the MAC", func(t *testing.T) {
		m := machine("m1", "aa:bb:cc:dd:ee:09", func(m *omni.Machine) {
			m.Links = append(m.Links, omni.MachineLink{Name: "enp2s0", MAC: "aa:bb:cc:dd:ee:01"})
		})
		acts, _ := Plan([]Entry{e1}, []omni.Machine{m}, nil)
		if len(acts) != 1 || !strings.Contains(acts[0].Data, "name: enp2s0") {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("interface overrides the NIC with the MAC", func(t *testing.T) {
		e := e1
		e.Interface = "enp1s0f1"
		m := machine("m1", "aa:bb:cc:dd:ee:01", func(m *omni.Machine) {
			m.Links = append(m.Links, omni.MachineLink{Name: "enp1s0f1", MAC: "aa:bb:cc:dd:ee:02"})
		})
		acts, _ := Plan([]Entry{e}, []omni.Machine{m}, nil)
		if len(acts) != 1 || !strings.Contains(acts[0].Data, "name: enp1s0f1") {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("missing interface is an error and writes nothing", func(t *testing.T) {
		e := e1
		e.Interface = "enp9s0"
		acts, st := Plan([]Entry{e}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")}, nil)
		if len(acts) != 0 || st["e1"].State != StateError || !strings.Contains(st["e1"].Message, `"enp9s0"`) {
			t.Errorf("acts=%+v st=%+v", acts, st["e1"])
		}
	})

	t.Run("new machine gets a patch", func(t *testing.T) {
		acts, st := Plan([]Entry{e1}, []omni.Machine{machine("m1", "AA:BB:CC:DD:EE:01")}, nil)
		if len(acts) != 1 || acts[0].Delete || acts[0].PatchID != PatchID("m1") || acts[0].Data != data1 || acts[0].EntryID != "e1" {
			t.Fatalf("acts=%+v", acts)
		}
		if st["e1"].State != StatePending || st["e1"].MachineID != "m1" {
			t.Errorf("status = %+v", st["e1"])
		}
	})

	t.Run("up to date and active", func(t *testing.T) {
		m := machine("m1", "aa:bb:cc:dd:ee:01", func(m *omni.Machine) { m.Addresses = []string{"10.0.12.11/24"} })
		acts, st := Plan([]Entry{e1}, []omni.Machine{m}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: data1}})
		if len(acts) != 0 || st["e1"].State != StateActive {
			t.Errorf("acts=%+v st=%+v", acts, st["e1"])
		}
	})

	t.Run("up to date, address not seen yet", func(t *testing.T) {
		acts, st := Plan([]Entry{e1}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: data1}})
		if len(acts) != 0 || st["e1"].State != StateConfigured {
			t.Errorf("acts=%+v st=%+v", acts, st["e1"])
		}
	})

	t.Run("changed entry updates the patch", func(t *testing.T) {
		acts, _ := Plan([]Entry{e1}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: "old"}})
		if len(acts) != 1 || acts[0].Delete || acts[0].Data != data1 {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("machine in cluster is never touched", func(t *testing.T) {
		m := machine("m1", "aa:bb:cc:dd:ee:01", inCluster("prod"))
		acts, st := Plan([]Entry{e1}, []omni.Machine{m}, nil)
		if len(acts) != 0 || st["e1"].State != StateInCluster {
			t.Errorf("missing patch: acts=%+v st=%+v", acts, st["e1"])
		}
		acts, st = Plan([]Entry{e1}, []omni.Machine{m}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: "old"}})
		if len(acts) != 0 || st["e1"].State != StateInCluster {
			t.Errorf("outdated patch: acts=%+v st=%+v", acts, st["e1"])
		}
		// Entry removed: the patch of a machine in a cluster stays.
		acts, _ = Plan(nil, []omni.Machine{m}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: data1}})
		if len(acts) != 0 {
			t.Errorf("removed entry, machine in cluster: acts=%+v", acts)
		}
	})

	t.Run("removed entry deletes the patch", func(t *testing.T) {
		acts, _ := Plan(nil, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: data1}})
		if len(acts) != 1 || !acts[0].Delete || acts[0].PatchID != PatchID("m1") {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("patch of a machine gone from Omni is cleaned up", func(t *testing.T) {
		acts, _ := Plan([]Entry{e1}, nil, []ExistingPatch{{ID: PatchID("gone"), MachineID: "gone", EntryID: "e1", Data: data1}})
		if len(acts) != 1 || !acts[0].Delete {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("replaced machine: patch moves", func(t *testing.T) {
		acts, _ := Plan([]Entry{e1}, []omni.Machine{machine("m2", "aa:bb:cc:dd:ee:01")}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: data1}})
		if len(acts) != 2 || acts[0].PatchID != PatchID("m1") || !acts[0].Delete || acts[1].PatchID != PatchID("m2") || acts[1].Delete {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("duplicate MAC is a conflict", func(t *testing.T) {
		acts, st := Plan([]Entry{e1}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01"), machine("m2", "aa:bb:cc:dd:ee:01")}, nil)
		if len(acts) != 0 || st["e1"].State != StateConflict {
			t.Errorf("acts=%+v st=%+v", acts, st["e1"])
		}
	})

	t.Run("one machine matched by two entries is a conflict", func(t *testing.T) {
		e2 := entry("e2", "aa:bb:cc:dd:ee:02", "10.0.12.12/24")
		m := machine("m1", "aa:bb:cc:dd:ee:01", func(m *omni.Machine) {
			m.Links = append(m.Links, omni.MachineLink{Name: "eth1", MAC: "aa:bb:cc:dd:ee:02"})
		})
		acts, st := Plan([]Entry{e1, e2}, []omni.Machine{m}, []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "e1", Data: data1}})
		if len(acts) != 0 || st["e1"].State != StateConflict || st["e2"].State != StateConflict {
			t.Errorf("acts=%+v st=%+v", acts, st)
		}
	})

	t.Run("old Talos is unsupported", func(t *testing.T) {
		m := machine("m1", "aa:bb:cc:dd:ee:01", func(m *omni.Machine) { m.TalosVersion = "v1.11.5" })
		acts, st := Plan([]Entry{e1}, []omni.Machine{m}, nil)
		if len(acts) != 0 || st["e1"].State != StateUnsupported {
			t.Errorf("acts=%+v st=%+v", acts, st["e1"])
		}
	})
}

func TestBindings(t *testing.T) {
	e1 := entry("e1", "aa:bb:cc:dd:ee:01", "10.0.12.11/24")
	m1 := machine("m1", "aa:bb:cc:dd:ee:01")

	t.Run("first match binds", func(t *testing.T) {
		bind, remove := Bindings([]Entry{e1}, []omni.Machine{m1})
		if bind["e1"] != "m1" || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})

	bound := e1
	bound.MachineID = "m1"

	t.Run("already bound: nothing to do", func(t *testing.T) {
		bind, remove := Bindings([]Entry{bound}, []omni.Machine{m1})
		if len(bind) != 0 || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})

	t.Run("machine deleted from Omni removes the entry", func(t *testing.T) {
		bind, remove := Bindings([]Entry{bound}, []omni.Machine{machine("other", "aa:bb:cc:dd:ee:99")})
		if len(bind) != 0 || len(remove) != 1 || remove[0] != "e1" {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})

	t.Run("never matched entry is kept", func(t *testing.T) {
		bind, remove := Bindings([]Entry{e1}, nil)
		if len(bind) != 0 || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})

	t.Run("replaced machine with the same MAC rebinds", func(t *testing.T) {
		bind, remove := Bindings([]Entry{bound}, []omni.Machine{machine("m2", "aa:bb:cc:dd:ee:01")})
		if bind["e1"] != "m2" || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})

	t.Run("bound machine still there with its MAC gone is kept", func(t *testing.T) {
		bind, remove := Bindings([]Entry{bound}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:77")})
		if len(bind) != 0 || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})

	t.Run("duplicate MAC neither binds nor removes", func(t *testing.T) {
		bind, remove := Bindings([]Entry{bound}, []omni.Machine{machine("m2", "aa:bb:cc:dd:ee:01"), machine("m3", "aa:bb:cc:dd:ee:01")})
		if len(bind) != 0 || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
	})
}

func lldpEntry(id, sw, port, addr string) Entry {
	e := Entry{ID: id, LLDP: &LLDPMatch{Switch: sw, Port: port}, Address: addr, Gateway: "10.0.12.1"}
	if err := e.Normalize(); err != nil {
		panic(err)
	}
	return e
}

func withLLDP(link, sysName, chassis, port, portDesc string) func(*omni.Machine) {
	return func(m *omni.Machine) {
		m.Links = append(m.Links, omni.MachineLink{Name: link, MAC: "aa:bb:cc:00:00:" + fmt.Sprintf("%02x", len(m.Links))})
		m.LLDP = append(m.LLDP, omni.LLDPNeighbor{Link: link, SystemName: sysName, ChassisID: chassis, PortID: port, PortDescription: portDesc})
	}
}

func TestLLDPValidate(t *testing.T) {
	ok := lldpEntry("l1", " leaf-01 ", "Ethernet12", "10.0.12.11/24")
	if err := ok.Validate(); err != nil || ok.LLDP.Switch != "leaf-01" {
		t.Fatalf("valid LLDP entry: %v (%+v)", err, ok.LLDP)
	}
	cases := map[string]Entry{
		"neither":   {Address: "10.0.12.11/24"},
		"both":      {MAC: "aa:bb:cc:dd:ee:01", LLDP: &LLDPMatch{Switch: "leaf-01", Port: "Ethernet12"}, Address: "10.0.12.11/24"},
		"no port":   {LLDP: &LLDPMatch{Switch: "leaf-01"}, Address: "10.0.12.11/24"},
		"no switch": {LLDP: &LLDPMatch{Port: "Ethernet12"}, Address: "10.0.12.11/24"},
	}
	for name, e := range cases {
		if err := e.Normalize(); err != nil {
			t.Fatalf("%s: normalize: %v", name, err)
		}
		if err := e.Validate(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if got := ok.DisplayName(); got != "leaf-01 Ethernet12" {
		t.Errorf("DisplayName = %q", got)
	}
}

func TestLLDPMatches(t *testing.T) {
	l := LLDPMatch{Switch: "LEAF-01", Port: "Ethernet12"}
	for _, n := range []omni.LLDPNeighbor{
		{SystemName: "leaf-01", PortID: "Ethernet12"},
		{ChassisID: "leaf-01", PortID: "Ethernet12"},
		{SystemName: "leaf-01", PortID: "xe-12", PortDescription: "Ethernet12"},
	} {
		if !l.Matches(n) {
			t.Errorf("should match %+v", n)
		}
	}
	for _, n := range []omni.LLDPNeighbor{
		{SystemName: "leaf-02", PortID: "Ethernet12"},
		{SystemName: "leaf-01", PortID: "Ethernet1"},
	} {
		if l.Matches(n) {
			t.Errorf("should not match %+v", n)
		}
	}
}

func TestPlanLLDP(t *testing.T) {
	e := lldpEntry("l1", "leaf-01", "Ethernet12", "10.0.12.11/24")

	t.Run("IP goes on the link the switch port was seen on", func(t *testing.T) {
		m := machine("m1", "aa:bb:cc:dd:ee:01", withLLDP("enp2s0", "leaf-02", "", "Ethernet1", ""), withLLDP("enp3s0", "leaf-01", "", "Ethernet12", ""))
		acts, st := Plan([]Entry{e}, []omni.Machine{m}, nil)
		if len(acts) != 1 || !strings.Contains(acts[0].Data, "name: enp3s0") || st["l1"].MachineID != "m1" {
			t.Errorf("acts=%+v st=%+v", acts, st["l1"])
		}
	})

	t.Run("interface overrides the LLDP link", func(t *testing.T) {
		e2 := e
		e2.Interface = "eth0"
		m := machine("m1", "aa:bb:cc:dd:ee:01", withLLDP("enp3s0", "leaf-01", "", "Ethernet12", ""))
		acts, _ := Plan([]Entry{e2}, []omni.Machine{m}, nil)
		if len(acts) != 1 || !strings.Contains(acts[0].Data, "name: eth0") {
			t.Errorf("acts=%+v", acts)
		}
	})

	t.Run("no LLDP data yet: waiting", func(t *testing.T) {
		acts, st := Plan([]Entry{e}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")}, nil)
		if len(acts) != 0 || st["l1"].State != StateWaiting {
			t.Errorf("acts=%+v st=%+v", acts, st["l1"])
		}
	})

	t.Run("bound machine without LLDP data keeps its patch", func(t *testing.T) {
		bound := e
		bound.MachineID = "m1"
		existing := []ExistingPatch{{ID: PatchID("m1"), MachineID: "m1", EntryID: "l1", Data: "x"}}
		acts, st := Plan([]Entry{bound}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")}, existing)
		if len(acts) != 0 {
			t.Errorf("patch must be kept while LLDP data is missing: %+v", acts)
		}
		if st["l1"].State != StateWaiting || st["l1"].MachineID != "m1" {
			t.Errorf("status = %+v", st["l1"])
		}
	})

	t.Run("same switch port on two machines is a conflict", func(t *testing.T) {
		m1 := machine("m1", "aa:bb:cc:dd:ee:01", withLLDP("eth0", "leaf-01", "", "Ethernet12", ""))
		m2 := machine("m2", "aa:bb:cc:dd:ee:02", withLLDP("eth0", "leaf-01", "", "Ethernet12", ""))
		acts, st := Plan([]Entry{e}, []omni.Machine{m1, m2}, nil)
		if len(acts) != 0 || st["l1"].State != StateConflict {
			t.Errorf("acts=%+v st=%+v", acts, st["l1"])
		}
	})

	t.Run("bindings: LLDP data missing does not remove the entry", func(t *testing.T) {
		bound := e
		bound.MachineID = "m1"
		bind, remove := Bindings([]Entry{bound}, []omni.Machine{machine("m1", "aa:bb:cc:dd:ee:01")})
		if len(bind) != 0 || len(remove) != 0 {
			t.Errorf("bind=%v remove=%v", bind, remove)
		}
		_, remove = Bindings([]Entry{bound}, nil)
		if len(remove) != 1 {
			t.Errorf("machine deleted from Omni should remove the entry: %v", remove)
		}
	})
}

func TestTalosAtLeast(t *testing.T) {
	if !TalosAtLeast("v1.15.0-alpha.1", MinLLDPTalosMinor) || TalosAtLeast("v1.14.5", MinLLDPTalosMinor) {
		t.Error("TalosAtLeast wrong for 1.15")
	}
}
