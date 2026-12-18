-- Linked people, labels and groups for media users (docs/users.md).
-- Additive only: the people, labels and media_user_labels tables exist since
-- 0001; this adds the columns the management API needs.

-- A label is a free tag (a user can have any number). A group is a label
-- kind a user belongs to at most one of; the API enforces that.
ALTER TABLE labels ADD COLUMN kind TEXT NOT NULL DEFAULT 'label';
ALTER TABLE labels ADD COLUMN description TEXT NOT NULL DEFAULT '';
ALTER TABLE labels ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;

-- Filtering the users list and history by a label reads members by label.
CREATE INDEX media_user_labels_label ON media_user_labels(label_id);

ALTER TABLE people ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
