-- +goose Up
-- +goose StatementBegin
-- An iOS device records the token it was registered with, so its pushes end
-- when that sign-in is revoked. NULL is a browser subscription, or a device
-- registered before this column existed.
ALTER TABLE push_subscriptions
    ADD COLUMN auth_token_id UUID REFERENCES auth_tokens(id) ON DELETE SET NULL;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE INDEX push_subscriptions_auth_token
    ON push_subscriptions(auth_token_id)
    WHERE auth_token_id IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS push_subscriptions_auth_token;
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE push_subscriptions DROP COLUMN IF EXISTS auth_token_id;
-- +goose StatementEnd
