-- +goose Up
CREATE TABLE budgets (
 id BIGSERIAL PRIMARY KEY,
 username TEXT NOT NULL,
 category TEXT NOT NULL,
 limit_amount NUMERIC(14,2) NOT NULL CHECK (limit_amount > 0),
 UNIQUE(username,category)
);
CREATE TABLE expenses (
 id BIGSERIAL PRIMARY KEY,
 username TEXT NOT NULL,
 amount NUMERIC(14,2) NOT NULL CHECK (amount > 0),
 category TEXT NOT NULL,
 description TEXT NOT NULL,
 date DATE NOT NULL
);
CREATE INDEX expenses_lookup ON expenses(username,category,date);

-- +goose Down
DROP TABLE expenses;
DROP TABLE budgets;

