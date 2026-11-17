ALTER TABLE brain_turns ADD COLUMN capability_hash TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX brain_turn_capability ON brain_turns(capability_hash) WHERE capability_hash<>'';
