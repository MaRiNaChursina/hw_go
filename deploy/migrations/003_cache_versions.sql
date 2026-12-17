-- +goose Up
CREATE TABLE cache_versions (
    username TEXT NOT NULL,
    scope TEXT NOT NULL,
    version BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (username, scope)
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION bump_cache_version() RETURNS trigger AS $$
DECLARE
    subject TEXT;
BEGIN
    subject := CASE WHEN TG_OP = 'DELETE' THEN OLD.username ELSE NEW.username END;
    INSERT INTO cache_versions (username, scope, version)
    VALUES (subject, 'report', 1)
    ON CONFLICT (username, scope) DO UPDATE SET version = cache_versions.version + 1;
    IF TG_TABLE_NAME = 'budgets' THEN
        INSERT INTO cache_versions (username, scope, version)
        VALUES (subject, 'budgets', 1)
        ON CONFLICT (username, scope) DO UPDATE SET version = cache_versions.version + 1;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER budgets_cache_version
AFTER INSERT OR UPDATE OR DELETE ON budgets
FOR EACH ROW EXECUTE FUNCTION bump_cache_version();

CREATE TRIGGER expenses_cache_version
AFTER INSERT OR UPDATE OR DELETE ON expenses
FOR EACH ROW EXECUTE FUNCTION bump_cache_version();

-- +goose Down
DROP TRIGGER expenses_cache_version ON expenses;
DROP TRIGGER budgets_cache_version ON budgets;
DROP FUNCTION bump_cache_version();
DROP TABLE cache_versions;
