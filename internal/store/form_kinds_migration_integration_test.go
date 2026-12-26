package store_test

import (
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/bradleymackey/track-slash/internal/migrations"
	"github.com/bradleymackey/track-slash/internal/testutil"
)

// Migration 0071 adds forms.kind and forms.continuation_prompt. Forms that
// existed say nothing about their thread, only a continuation form takes a
// prompt, and the columns go on a rollback and come back.
func TestFormKindsMigration(t *testing.T) {
	db := testutil.NewEmptyDatabase(t)
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("goose.SetDialect: %v", err)
	}
	if err := goose.UpTo(db.SQL, ".", 70); err != nil {
		t.Fatalf("goose.UpTo(70): %v", err)
	}
	var userID, projectID string
	if err := db.SQL.QueryRow(`INSERT INTO users (email, name, username) VALUES ('fk@example.com', 'FK', 'fkuser') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := db.SQL.QueryRow(`INSERT INTO projects (key, name, owner_id) VALUES ('FKINDS', 'Fk', $1) RETURNING id`, userID).Scan(&projectID); err != nil {
		t.Fatalf("insert project: %v", err)
	}
	if _, err := db.SQL.Exec(`
		INSERT INTO forms (project_id, number, title, definition, assignee_id, created_by_id)
		VALUES ($1, 1, 'Ask', '{"sections":[]}', $2, $2)
	`, projectID, userID); err != nil {
		t.Fatalf("insert form before the migration: %v", err)
	}
	for range 2 {
		if err := goose.UpTo(db.SQL, ".", 71); err != nil {
			t.Fatalf("goose.UpTo(71): %v", err)
		}
		var kind, prompt string
		if err := db.SQL.QueryRow(`SELECT kind, continuation_prompt FROM forms WHERE number = 1`).Scan(&kind, &prompt); err != nil || kind != "" || prompt != "" {
			t.Fatalf("existing form = %q, %q, %v, want no kind and no prompt", kind, prompt, err)
		}
		for _, bad := range []string{
			`UPDATE forms SET kind = 'later'`,
			`UPDATE forms SET kind = 'continuation'`,
			`UPDATE forms SET kind = 'async', continuation_prompt = 'go'`,
			`UPDATE forms SET kind = 'continuation', continuation_prompt = repeat('a', 4001)`,
		} {
			if _, err := db.SQL.Exec(bad); err == nil {
				t.Fatalf("%s: want a constraint to refuse it", bad)
			}
		}
		if _, err := db.SQL.Exec(`UPDATE forms SET kind = 'continuation', continuation_prompt = 'go'`); err != nil {
			t.Fatalf("a continuation form with its prompt: %v", err)
		}
		if err := goose.DownTo(db.SQL, ".", 70); err != nil {
			t.Fatalf("goose.DownTo(70): %v", err)
		}
		var title string
		if err := db.SQL.QueryRow(`SELECT title FROM forms WHERE number = 1`).Scan(&title); err != nil || title != "Ask" {
			t.Fatalf("form after the rollback = %q, %v", title, err)
		}
	}
}
