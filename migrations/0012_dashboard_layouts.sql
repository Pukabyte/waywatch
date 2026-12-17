-- Overview dashboard layouts, one per Waywatch account. The layout is JSON
-- validated by internal/dashboard before it is stored. Accounts without a row
-- see the administrator's default (settings key dashboard.default_layout) or,
-- when none is set, the built-in layout.

CREATE TABLE dashboard_layouts (
    account_id INTEGER PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    layout     TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
