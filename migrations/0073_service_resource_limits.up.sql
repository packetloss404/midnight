-- 0073_service_resource_limits.up.sql — optional per-instance CPU and memory
-- limits for one service/environment.
--
-- Zero means "no limit" and is the default, so existing rows keep the
-- behavior they had before this column existed. The lower bounds are the
-- smallest values the Docker runtime can start a container with.

ALTER TABLE service_environment_configs
    ADD COLUMN cpu_limit_millicores INTEGER NOT NULL DEFAULT 0
        CHECK (cpu_limit_millicores = 0 OR cpu_limit_millicores BETWEEN 10 AND 1024000),
    ADD COLUMN memory_limit_mib INTEGER NOT NULL DEFAULT 0
        CHECK (memory_limit_mib = 0 OR memory_limit_mib BETWEEN 16 AND 1048576);

INSERT INTO schema_migrations(version, name, applied_at)
VALUES (73, 'service_resource_limits', CURRENT_TIMESTAMP)
ON CONFLICT (version) DO NOTHING;
