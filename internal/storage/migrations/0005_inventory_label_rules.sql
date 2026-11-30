-- Label rules: labels set on every machine whose LLDP neighbors match a
-- switch (and port) pattern. The full inventory.LabelRule is kept as JSON;
-- position preserves the order they were added in.
CREATE TABLE inventory_label_rules (
    id       TEXT    PRIMARY KEY,
    position INTEGER NOT NULL UNIQUE,
    name     TEXT    NOT NULL,
    data     TEXT    NOT NULL -- JSON inventory.LabelRule
);
