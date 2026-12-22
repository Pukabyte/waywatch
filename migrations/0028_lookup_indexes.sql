-- The plays of a device: the Devices page counts them, forgetting a user looks
-- for devices nobody else used, and deleting a device clears the reference.
-- Without it each device reads every play.
CREATE INDEX plays_device ON plays(device_id, state);
-- Deleting a tracked item clears the reference in its events. Without it each
-- item reads every event.
CREATE INDEX library_item_events_item ON library_item_events(item_id);
