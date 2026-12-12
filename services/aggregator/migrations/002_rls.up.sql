-- The role with which the application runs. Password is for local development only.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'paws_app') THEN
        CREATE ROLE paws_app LOGIN PASSWORD 'paws_app_dev';
    END IF;
END
$$;

-- Minimum privileges: no DELETE, no DDL.
GRANT USAGE ON SCHEMA usage TO paws_app;
GRANT SELECT, INSERT, UPDATE ON usage.events, usage.aggregates, usage.late_events TO paws_app;

ALTER TABLE usage.events      ENABLE ROW LEVEL SECURITY;
ALTER TABLE usage.aggregates  ENABLE ROW LEVEL SECURITY;
ALTER TABLE usage.late_events ENABLE ROW LEVEL SECURITY;

-- The row is visible (and allowed for insertion) only if the tenant_id matches the tenant from the transaction.
-- Without a set app.tenant_id, the condition is never true, so nothing is visible.
CREATE POLICY tenant_isolation ON usage.events
    USING (tenant_id = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation ON usage.aggregates
    USING (tenant_id = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation ON usage.late_events
    USING (tenant_id = current_setting('app.tenant_id', true));