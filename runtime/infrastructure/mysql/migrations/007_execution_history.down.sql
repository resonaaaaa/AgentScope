DROP TABLE IF EXISTS task_effect_accesses;

ALTER TABLE task_effects
 DROP KEY idx_task_effects_created,
 DROP KEY uq_task_effect_id,
 DROP COLUMN effect_id;

ALTER TABLE task_checkpoints
 DROP COLUMN state_bytes;
