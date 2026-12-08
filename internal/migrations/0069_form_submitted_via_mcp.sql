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
-- 'web' and 'api' say the person submitted the form themselves, so a form an
-- agent answered can't be rewritten to either. The rollback stops while such
-- a form exists: delete those forms, or decide by hand what each should say.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM forms WHERE submitted_via = 'mcp') THEN
        RAISE EXCEPTION 'forms submitted through MCP exist: remove them before rolling back 0069';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
ALTER TABLE forms
    DROP CONSTRAINT forms_submitted_via_check,
    ADD CONSTRAINT forms_submitted_via_check CHECK (submitted_via IN ('web', 'api'));
-- +goose StatementEnd
