-- Which (closed) period a correction line refers to.
ALTER TABLE billing.invoice_lines ADD COLUMN corrects_period_start TIMESTAMPTZ;
ALTER TABLE billing.invoice_lines ADD CONSTRAINT correction_has_period
    CHECK ((kind = 'correction') = (corrects_period_start IS NOT NULL));

-- A finalized invoice can never be changed again, no matter who connects.
CREATE FUNCTION billing.reject_finalized_invoice_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status = 'finalized' THEN
        RAISE EXCEPTION 'invoice % is finalized and immutable', OLD.id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER invoices_immutable BEFORE UPDATE ON billing.invoices
    FOR EACH ROW EXECUTE FUNCTION billing.reject_finalized_invoice_change();

-- No new lines on a finalized invoice either.
CREATE FUNCTION billing.reject_line_on_finalized_invoice() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM billing.invoices
                WHERE id = NEW.invoice_id AND status = 'finalized') THEN
        RAISE EXCEPTION 'invoice % is finalized and immutable', NEW.invoice_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER lines_immutable BEFORE INSERT ON billing.invoice_lines
    FOR EACH ROW EXECUTE FUNCTION billing.reject_line_on_finalized_invoice();