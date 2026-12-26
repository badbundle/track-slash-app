-- +goose Up
-- kind says what the thread that asked a form is doing. A 'continuation'
-- form's thread has stopped, and continuation_prompt is what a new thread
-- needs to carry on. An 'async' form's thread is still working. Forms from
-- before kinds, and forms that do not say, have ''.
-- +goose StatementBegin
ALTER TABLE forms
    ADD COLUMN kind TEXT NOT NULL DEFAULT ''
        CONSTRAINT forms_kind_known CHECK (kind IN ('', 'continuation', 'async')),
    ADD COLUMN continuation_prompt TEXT NOT NULL DEFAULT ''
        CONSTRAINT forms_continuation_prompt_length CHECK (length(continuation_prompt) <= 4000),
    ADD CONSTRAINT forms_continuation_has_prompt CHECK ((kind = 'continuation') = (continuation_prompt <> ''));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE forms
    DROP COLUMN IF EXISTS continuation_prompt,
    DROP COLUMN IF EXISTS kind;
-- +goose StatementEnd
