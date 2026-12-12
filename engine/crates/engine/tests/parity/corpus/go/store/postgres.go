package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// DB wraps the Postgres connection pool.
type DB struct {
	conn *sql.DB
}

// Open connects to Postgres using the DSN from config/app.toml.
func Open(dsn string) (*DB, error) {
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn.SetMaxOpenConns(20)
	return &DB{conn: conn}, nil
}

// RunMigrations applies every .sql file in dir that has not run yet, in
// file name order, and records each one in schema_migrations.
func (db *DB) RunMigrations(dir string) error {
	if _, err := db.conn.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, f := range files {
		name := filepath.Base(f)
		var done bool
		row := db.conn.QueryRow(`SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name)
		if err := row.Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		body, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err := db.conn.Exec(string(body)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := db.conn.Exec(`INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			return err
		}
	}
	return nil
}
