-- tenants scoped by location; parent_account_id enables aggregate queries
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

CREATE TABLE IF NOT EXISTS tenants (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_account_id UUID,
    name TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS stock_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id),
    sku TEXT NOT NULL,
    name TEXT NOT NULL,
    quantity INT NOT NULL DEFAULT 0 CHECK (quantity >= 0),
    reorder_level INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, sku)
);

CREATE TABLE IF NOT EXISTS stock_movements (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id),
    item_id UUID NOT NULL REFERENCES stock_items(id),
    type TEXT NOT NULL CHECK (type IN ('sale', 'restock', 'waste')),
    quantity INT NOT NULL CHECK (quantity > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Partial index for low-stock scans per tenant
CREATE INDEX IF NOT EXISTS idx_stock_items_tenant_low_stock
    ON stock_items (tenant_id, quantity)
    WHERE quantity <= reorder_level;

CREATE INDEX IF NOT EXISTS idx_stock_movements_tenant_item
    ON stock_movements (tenant_id, item_id, created_at DESC);

-- Row-level security for tenant isolation at the data layer.
-- The connection role is a superuser (and table owner), both of which bypass
-- RLS. So per-request queries run as a dedicated NOBYPASSRLS role (app_user) via
-- SET LOCAL ROLE, and FORCE ensures the policy applies even to the table owner.
ALTER TABLE stock_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE stock_movements ENABLE ROW LEVEL SECURITY;
ALTER TABLE stock_items FORCE ROW LEVEL SECURITY;
ALTER TABLE stock_movements FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS stock_items_tenant_isolation ON stock_items;
CREATE POLICY stock_items_tenant_isolation ON stock_items
    USING (tenant_id = current_setting('app.tenant_id', true)::uuid);

DROP POLICY IF EXISTS stock_movements_tenant_isolation ON stock_movements;
CREATE POLICY stock_movements_tenant_isolation ON stock_movements
    USING (tenant_id = current_setting('app.tenant_id', true)::uuid);

-- Non-superuser role that is actually subject to RLS. Created idempotently.
DO $$ BEGIN
    CREATE ROLE app_user NOLOGIN NOSUPERUSER NOBYPASSRLS;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON stock_items, stock_movements TO app_user;
GRANT SELECT ON tenants TO app_user;

-- Parent aggregate queries bypass RLS via SECURITY DEFINER function
CREATE OR REPLACE FUNCTION aggregate_stock_by_sku(parent UUID)
RETURNS TABLE (sku TEXT, name TEXT, total_quantity BIGINT, location_count BIGINT)
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT si.sku, MIN(si.name), SUM(si.quantity), COUNT(DISTINCT si.tenant_id)
    FROM stock_items si
    JOIN tenants t ON t.id = si.tenant_id
    WHERE t.parent_account_id = parent OR t.id = parent
    GROUP BY si.sku;
$$;
