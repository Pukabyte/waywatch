-- The profile inside an account a play was started from. Only Silo has such
-- profiles; empty for everything else. Additive only.
ALTER TABLE plays ADD COLUMN profile_name TEXT NOT NULL DEFAULT '';

-- Imported Silo history kept the name with its import details. A UUID there
-- is a profile without a name.
UPDATE plays SET profile_name = json_extract(provenance, '$.extra.profile')
WHERE server_id IN (SELECT id FROM servers WHERE provider = 'silo')
  AND provenance LIKE '%"profile":%' AND json_valid(provenance)
  AND json_type(provenance, '$.extra.profile') = 'text'
  AND json_extract(provenance, '$.extra.profile') NOT LIKE '________-____-____-____-____________';
