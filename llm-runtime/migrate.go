package main

import "database/sql"

func migrateDB(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS summaries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INT NOT NULL,
			summary TEXT NOT NULL
		);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_summaries_user_id
		ON summaries(user_id);
	`)
	return err
}
