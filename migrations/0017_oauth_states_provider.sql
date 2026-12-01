-- +goose Up
-- The callback must know which cloud a state was issued for. Every state so far
-- was issued for Google.
alter table oauth_states
    add column provider text not null default 'google';

-- +goose Down
alter table oauth_states
    drop column provider;
