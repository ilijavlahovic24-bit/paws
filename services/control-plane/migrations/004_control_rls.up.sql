-- Key management runs as the application role under Row-Level Security, like billing.
-- Key VERIFICATION still uses the owner connection: the tenant is unknown until the key is checked.
GRANT USAGE ON SCHEMA control TO paws_app;
GRANT SELECT, INSERT, UPDATE ON control.api_keys TO paws_app;
GRANT SELECT ON control.tenants TO paws_app;

ALTER TABLE control.api_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE control.tenants  ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON control.api_keys
    USING (tenant_id = current_setting('app.tenant_id', true));
CREATE POLICY tenant_isolation ON control.tenants
    USING (id = current_setting('app.tenant_id', true));