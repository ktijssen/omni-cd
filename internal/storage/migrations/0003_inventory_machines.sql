-- Machines planned in the inventory before they register with Omni. The full
-- inventory.Entry is kept as JSON; mac is unique, as it identifies the
-- machine, and position preserves the order they were added in.
CREATE TABLE inventory_machines (
    id       TEXT    PRIMARY KEY,
    position INTEGER NOT NULL UNIQUE,
    name     TEXT    NOT NULL,
    mac      TEXT    NOT NULL UNIQUE,
    data     TEXT    NOT NULL -- JSON inventory.Entry
);
