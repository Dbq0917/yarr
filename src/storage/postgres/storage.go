package postgres

import (
	"database/sql"
	"log"

	_ "github.com/lib/pq"
)

type PostgresStorage struct {
	db *sql.DB
}

func New(connStr string) (*PostgresStorage, error) {
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, err
	}

	if err := db.Ping(); err != nil {
		return nil, err
	}

	if err := migrate(db); err != nil {
		return nil, err
	}
	if err := repairFeedFolders(db); err != nil {
		db.Close()
		return nil, err
	}

	log.Print("connected to postgres")
	return &PostgresStorage{db: db}, nil
}

func (s *PostgresStorage) Close() error {
	return s.db.Close()
}

func repairFeedFolders(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	result, err := tx.Exec(`
		update feeds set folder_id = null
		where folder_id is not null
		  and not exists (select 1 from folders where folders.id = feeds.folder_id)
	`)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err == nil && count > 0 {
		log.Printf("moved %d feed(s) with missing folders to the top level", count)
	}
	return tx.Commit()
}
