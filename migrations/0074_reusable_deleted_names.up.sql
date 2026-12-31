-- 0074_reusable_deleted_names.up.sql — free the slug of a deleted environment
-- and the name of a deleted volume.
--
-- Both resources are soft-deleted, and nothing removes the rows later. The
-- total UNIQUE constraints from 0001 and 0008 counted those rows, so a name
-- could never be used again. Partial unique indexes over live rows replace
-- them, as 0071 did for services.
--
-- Nothing on the host is derived from either name. Docker volumes, networks,
-- containers and generated hostnames use the resource ID, so a new row never
-- reaches the data of the deleted one.
--
-- A volume replaced by a restore (restore_retained) is not deleted. It keeps
-- its name until it is.
--
-- Schema bumps to schema_version = 74.

ALTER TABLE environments
    DROP CONSTRAINT environments_project_id_slug_key;

CREATE UNIQUE INDEX environments_project_slug_live_uq
    ON environments (project_id, slug)
    WHERE deleted_at IS NULL;

ALTER TABLE volumes
    DROP CONSTRAINT volumes_service_id_environment_id_name_key;

CREATE UNIQUE INDEX volumes_service_environment_name_live_uq
    ON volumes (service_id, environment_id, name)
    WHERE status NOT IN ('soft_deleted', 'deleted');

INSERT INTO schema_migrations(version, name, applied_at)
VALUES (74, 'reusable_deleted_names', CURRENT_TIMESTAMP)
ON CONFLICT (version) DO NOTHING;
