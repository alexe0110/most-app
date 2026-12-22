-- +goose Up
-- Keep worker throttles on their owners so they survive process changes
-- and disappear together with the status message or user settings.
alter table status_messages add column last_edit_at timestamptz;
alter table docs_settings add column reconnect_prompt_at timestamptz;

-- +goose Down
alter table docs_settings drop column reconnect_prompt_at;
alter table status_messages drop column last_edit_at;
