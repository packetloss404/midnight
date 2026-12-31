-- 0074_reusable_deleted_names.down.sql — restore uniqueness over all rows.
--
-- The older schema cannot hold a deleted row that shares its name with another
-- row. Such rows are renamed, not removed: a delete would cascade into
-- deployments, backups and other history. The ID in the new name keeps it
-- unique. Of several deleted rows without a live one, the lowest ID keeps the
-- name.

UPDATE environments a
   SET slug = a.slug || '-deleted-' || a.id
 WHERE a.deleted_at IS NOT NULL
   AND EXISTS (
       SELECT 1
         FROM environments b
        WHERE b.project_id = a.project_id
          AND b.slug = a.slug
          AND b.id <> a.id
          AND (b.deleted_at IS NULL OR b.id < a.id)
   );

DROP INDEX IF EXISTS environments_project_slug_live_uq;

ALTER TABLE environments
    ADD CONSTRAINT environments_project_id_slug_key UNIQUE (project_id, slug);

UPDATE volumes a
   SET name = a.name || '-deleted-' || a.id
 WHERE a.status IN ('soft_deleted', 'deleted')
   AND EXISTS (
       SELECT 1
         FROM volumes b
        WHERE b.service_id = a.service_id
          AND b.environment_id = a.environment_id
          AND b.name = a.name
          AND b.id <> a.id
          AND (b.status NOT IN ('soft_deleted', 'deleted') OR b.id < a.id)
   );

DROP INDEX IF EXISTS volumes_service_environment_name_live_uq;

ALTER TABLE volumes
    ADD CONSTRAINT volumes_service_id_environment_id_name_key
    UNIQUE (service_id, environment_id, name);

DELETE FROM schema_migrations
 WHERE version = 74
   AND name = 'reusable_deleted_names';
