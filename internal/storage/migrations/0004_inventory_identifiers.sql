-- Entries can now be identified by LLDP (switch + port) instead of a MAC, so
-- mac may be empty and is no longer unique at the database level; Omni CD
-- checks that MACs and switch ports are unique. SQLite cannot drop a
-- constraint, so the table is rebuilt.
CREATE TABLE inventory_machines_new (
    id       TEXT    PRIMARY KEY,
    position INTEGER NOT NULL UNIQUE,
    name     TEXT    NOT NULL,
    mac      TEXT    NOT NULL DEFAULT '',
    data     TEXT    NOT NULL -- JSON inventory.Entry
);
INSERT INTO inventory_machines_new (id, position, name, mac, data)
    SELECT id, position, name, mac, data FROM inventory_machines;
DROP TABLE inventory_machines;
ALTER TABLE inventory_machines_new RENAME TO inventory_machines;
