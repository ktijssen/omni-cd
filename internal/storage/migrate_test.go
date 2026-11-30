package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A database at schema version 3 (inventory with a unique mac column) keeps
// its entries when upgraded, and afterwards accepts several LLDP entries
// without a MAC.
func TestMigrate_InventoryV3ToCurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), DatabaseFile)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"0001_initial.sql", "0002_maintenance_windows.sql", "0003_inventory_machines.sql"} {
		body, err := migrationsFS.ReadFile("migrations/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	must(t, execErr(db, `PRAGMA user_version = 3`))
	must(t, execErr(db, `INSERT INTO app_state (id, last_reconcile, clusters_enabled) VALUES (1, '{}', 1)`))
	must(t, execErr(db, `INSERT INTO inventory_machines (id, position, name, mac, data) VALUES
		('i1', 0, 'node-a1', 'aa:bb:cc:dd:ee:01', '{"id":"i1","name":"node-a1","mac":"aa:bb:cc:dd:ee:01","address":"10.0.12.11/24"}')`))
	must(t, db.Close())

	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck
	ps, err := s.LoadState()
	if err != nil || ps == nil || len(ps.InventoryEntries) != 1 || ps.InventoryEntries[0].MAC != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("after upgrade: %+v, %v", ps, err)
	}

	ps.InventoryEntries = append(ps.InventoryEntries,
		ps.InventoryEntries[0], ps.InventoryEntries[0])
	ps.InventoryEntries[1].ID, ps.InventoryEntries[1].MAC = "i2", ""
	ps.InventoryEntries[2].ID, ps.InventoryEntries[2].MAC = "i3", ""
	if err := s.SaveState(*ps); err != nil {
		t.Fatalf("two entries without MAC after upgrade: %v", err)
	}
}

func execErr(db *sql.DB, q string) error {
	_, err := db.Exec(q)
	return err
}
