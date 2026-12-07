-- +goose Up
-- A user's request to delete their account (App Store 5.1.1(v)): set from the app, cleared when an
-- admin rejects it or the user withdraws it; an admin's deletion removes the row.
ALTER TABLE at_users ADD COLUMN deletion_requested_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE at_users DROP COLUMN deletion_requested_at;
