-- +goose Up
-- A form can be answered by an agent through MCP, for its assignee. Such a
-- form records 'mcp' as how it was submitted, so its reader can tell an
-- agent's answers from the ones a person gave in the browser ('web') or with
-- their own API token ('api').
-- +goose StatementBegin
ALTER TABLE forms
    DROP CONSTRAINT forms_submitted_via_check,
    ADD CONSTRAINT forms_submitted_via_check CHECK (submitted_via IN ('web', 'api', 'mcp'));
-- +goose StatementEnd

-- +goose Down
-- A form answered through MCP was still submitted outside the browser, so it
-- reads as 'api' once 'mcp' is no longer a value.
-- +goose StatementBegin
UPDATE forms SET submitted_via = 'api' WHERE submitted_via = 'mcp';
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE forms
    DROP CONSTRAINT forms_submitted_via_check,
    ADD CONSTRAINT forms_submitted_via_check CHECK (submitted_via IN ('web', 'api'));
-- +goose StatementEnd
