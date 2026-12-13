-- +goose Up
CREATE TABLE users (
 username TEXT PRIMARY KEY,
 password_hash TEXT NOT NULL
);

-- +goose Down
DROP TABLE users;
