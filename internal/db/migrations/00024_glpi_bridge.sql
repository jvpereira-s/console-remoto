-- +goose Up
ALTER TABLE auth_tokens ADD COLUMN glpi_binding TEXT;

-- +goose Down
ALTER TABLE auth_tokens DROP COLUMN glpi_binding;
