ALTER TABLE service_environment_configs
    DROP COLUMN IF EXISTS memory_limit_mib,
    DROP COLUMN IF EXISTS cpu_limit_millicores;

DELETE FROM schema_migrations
 WHERE version = 73
   AND name = 'service_resource_limits';
