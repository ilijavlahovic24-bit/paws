CREATE SCHEMA IF NOT EXISTS billing;

-- Same application role as in the aggregator migration (created if missing).
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'paws_app') THEN
        CREATE ROLE paws_app LOGIN PASSWORD 'paws_app_dev';
    END IF;
END
$$;

-- UNIQUE (id, tenant_id) on parents lets children reference BOTH columns,
-- so a row can never point to a parent that belongs to a different tenant.

CREATE TABLE billing.meters (
    id          TEXT        PRIMARY KEY,
    tenant_id   TEXT        NOT NULL REFERENCES control.tenants(id),
    name        TEXT        NOT NULL CHECK (name ~ '^[a-z][a-z0-9_]{0,63}$'),
    unit        TEXT        NOT NULL,
    aggregation TEXT        NOT NULL CHECK (aggregation IN ('sum')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name),
    UNIQUE (id, tenant_id)
);

CREATE TABLE billing.plans (
    id         TEXT        PRIMARY KEY,
    tenant_id  TEXT        NOT NULL REFERENCES control.tenants(id),
    name       TEXT        NOT NULL,
    currency   TEXT        NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    base_fee   BIGINT      NOT NULL DEFAULT 0 CHECK (base_fee >= 0), -- minor units
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name),
    UNIQUE (id, tenant_id)
);

-- tiers: [{"up_to": 1000, "unit_price": 0}, {"up_to": null, "unit_price": 200000}]
-- Structure is validated in Go (validateTiers); the database checks only the type.
CREATE TABLE billing.plan_prices (
    plan_id   TEXT  NOT NULL,
    meter_id  TEXT  NOT NULL,
    tenant_id TEXT  NOT NULL,
    tiers     JSONB NOT NULL CHECK (jsonb_typeof(tiers) = 'array'),
    PRIMARY KEY (plan_id, meter_id),
    FOREIGN KEY (plan_id,  tenant_id) REFERENCES billing.plans  (id, tenant_id),
    FOREIGN KEY (meter_id, tenant_id) REFERENCES billing.meters (id, tenant_id)
);

CREATE TABLE billing.subscriptions (
    id         TEXT        PRIMARY KEY,
    tenant_id  TEXT        NOT NULL REFERENCES control.tenants(id),
    plan_id    TEXT        NOT NULL,
    period     TEXT        NOT NULL CHECK (period IN ('monthly')),
    start_date DATE        NOT NULL,
    status     TEXT        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'cancelled')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    FOREIGN KEY (plan_id, tenant_id) REFERENCES billing.plans (id, tenant_id),
    UNIQUE (id, tenant_id)
);

-- At most one ACTIVE subscription per tenant and plan (cancelled ones do not count).
CREATE UNIQUE INDEX subscriptions_one_active
    ON billing.subscriptions (tenant_id, plan_id) WHERE status = 'active';

CREATE TABLE billing.invoices (
    id              TEXT        PRIMARY KEY,
    tenant_id       TEXT        NOT NULL,
    subscription_id TEXT        NOT NULL,
    period_start    TIMESTAMPTZ NOT NULL,
    period_end      TIMESTAMPTZ NOT NULL,
    currency        TEXT        NOT NULL,
    status          TEXT        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'finalized')),
    total           BIGINT      NOT NULL, -- minor units; may be negative for credit corrections
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    finalized_at    TIMESTAMPTZ,
    CHECK (period_start < period_end),
    FOREIGN KEY (subscription_id, tenant_id) REFERENCES billing.subscriptions (id, tenant_id),
    UNIQUE (id, tenant_id),
    -- Idempotency key of the billing run: one invoice per subscription and period.
    UNIQUE (subscription_id, period_start)
);

CREATE TABLE billing.invoice_lines (
    invoice_id  TEXT   NOT NULL,
    line_no     INT    NOT NULL,
    tenant_id   TEXT   NOT NULL,
    kind        TEXT   NOT NULL CHECK (kind IN ('base_fee', 'usage', 'correction')),
    meter       TEXT,
    description TEXT   NOT NULL,
    quantity    BIGINT NOT NULL,
    amount      BIGINT NOT NULL, -- minor units
    tiers       JSONB,
    PRIMARY KEY (invoice_id, line_no),
    FOREIGN KEY (invoice_id, tenant_id) REFERENCES billing.invoices (id, tenant_id)
);

-- Least privilege: the app role cannot delete anything, and invoice lines are append-only.
GRANT USAGE ON SCHEMA billing TO paws_app;
GRANT SELECT, INSERT, UPDATE ON billing.meters, billing.plans, billing.plan_prices,
                                billing.subscriptions, billing.invoices TO paws_app;
GRANT SELECT, INSERT ON billing.invoice_lines TO paws_app;

-- Row-Level Security on every billing table.
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['meters', 'plans', 'plan_prices', 'subscriptions', 'invoices', 'invoice_lines']
    LOOP
        EXECUTE format('ALTER TABLE billing.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format(
            'CREATE POLICY tenant_isolation ON billing.%I USING (tenant_id = current_setting(''app.tenant_id'', true))',
            t);
    END LOOP;
END
$$;