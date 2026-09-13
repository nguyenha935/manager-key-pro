// Package store owns the SQLite database: schema, migrations and repositories.
package store

import (
	"database/sql"
	_ "embed"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, no CGO toolchain needed
)

//go:embed schema.sql
var schemaSQL string

// DB wraps the SQLite handle shared by every repository.
type DB struct {
	sql *sql.DB
}

// Open prepares the database file and applies the schema. It is safe to call on
// an existing database: every statement in schema.sql is IF NOT EXISTS.
func Open(path string) (*DB, error) {
	// _txlock=immediate makes write transactions take the lock upfront, which
	// avoids "database is locked" surprises when two requests settle at once.
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_txlock=immediate", path)
	handle, errOpen := sql.Open("sqlite", dsn)
	if errOpen != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, errOpen)
	}
	// SQLite handles one writer at a time; keeping the pool small avoids lock churn.
	handle.SetMaxOpenConns(4)
	handle.SetMaxIdleConns(4)
	handle.SetConnMaxLifetime(time.Hour)

	db := &DB{sql: handle}
	if errMigrate := db.migrate(); errMigrate != nil {
		if errClose := handle.Close(); errClose != nil {
			return nil, fmt.Errorf("migrate: %w (and close: %v)", errMigrate, errClose)
		}
		return nil, errMigrate
	}
	return db, nil
}

func (d *DB) migrate() error {
	if _, errExec := d.sql.Exec(schemaSQL); errExec != nil {
		return fmt.Errorf("apply schema: %w", errExec)
	}
	version, errVersion := d.SchemaVersion()
	if errVersion != nil {
		return errVersion
	}
	if version < 2 {
		if errV2 := d.migrateV2(); errV2 != nil {
			return errV2
		}
	}
	if version < 3 {
		if errV3 := d.migrateV3(); errV3 != nil {
			return errV3
		}
	}
	if version < 4 {
		if errV4 := d.migrateV4(); errV4 != nil {
			return errV4
		}
	}
	if version < 5 {
		if errV5 := d.migrateV5(); errV5 != nil {
			return errV5
		}
	}
	if version < 6 {
		if errV6 := d.migrateV6(); errV6 != nil {
			return errV6
		}
	}
	if version < 7 {
		if errV7 := d.migrateV7(); errV7 != nil {
			return errV7
		}
	}
	if version < 8 {
		if errV8 := d.migrateV8(); errV8 != nil {
			return errV8
		}
	}
	if version < 9 {
		if errV9 := d.migrateV9(); errV9 != nil {
			return errV9
		}
	}
	if version < 10 {
		if errV10 := d.migrateV10(); errV10 != nil {
			return errV10
		}
	}
	if version < 11 {
		if errV11 := d.migrateV11(); errV11 != nil {
			return errV11
		}
	}
	if version < 12 {
		if errV12 := d.migrateV12(); errV12 != nil {
			return errV12
		}
	}
	if version < 13 {
		if errV13 := d.migrateV13(); errV13 != nil {
			return errV13
		}
	}
	if version < 14 {
		if errV14 := d.migrateV14(); errV14 != nil {
			return errV14
		}
	}
	if version < 15 {
		if errV15 := d.migrateV15(); errV15 != nil {
			return errV15
		}
	}
	if version < 16 {
		if errV16 := d.migrateV16(); errV16 != nil {
			return errV16
		}
	}
	if version < 17 {
		if errV17 := d.migrateV17(); errV17 != nil {
			return errV17
		}
	}
	if version < 18 {
		if errV18 := d.migrateV18(); errV18 != nil {
			return errV18
		}
	}
	if version < 19 {
		if errV19 := d.migrateV19(); errV19 != nil {
			return errV19
		}
	}
	if version < 20 {
		if errV20 := d.migrateV20(); errV20 != nil {
			return errV20
		}
	}
	if version < 21 {
		if errV21 := d.migrateV21(); errV21 != nil {
			return errV21
		}
	}
	if version < 22 {
		if errV22 := d.migrateV22(); errV22 != nil {
			return errV22
		}
	}
	if version < 23 {
		if errV23 := d.migrateV23(); errV23 != nil {
			return errV23
		}
	}
	if version < 24 {
		if errV24 := d.migrateV24(); errV24 != nil {
			return errV24
		}
	}
	if version < 25 {
		if errV25 := d.migrateV25(); errV25 != nil {
			return errV25
		}
	}
	if version < 26 {
		if errV26 := d.migrateV26(); errV26 != nil {
			return errV26
		}
	}
	if version < 27 {
		if errV27 := d.migrateV27(); errV27 != nil {
			return errV27
		}
	}
	if version < 28 {
		if errV28 := d.migrateV28(); errV28 != nil {
			return errV28
		}
	}
	if version < 29 {
		if errV29 := d.migrateV29(); errV29 != nil {
			return errV29
		}
	}
	if version < 30 {
		if errV30 := d.migrateV30(); errV30 != nil {
			return errV30
		}
	}
	if version < 31 {
		if errV31 := d.migrateV31(); errV31 != nil {
			return errV31
		}
	}
	if version < 32 {
		if errV32 := d.migrateV32(); errV32 != nil {
			return errV32
		}
	}
	if version < 33 {
		if errV33 := d.migrateV33(); errV33 != nil {
			return errV33
		}
	}
	if version < 34 {
		if errV34 := d.migrateV34(); errV34 != nil {
			return errV34
		}
	}
	if version < 35 {
		if errV35 := d.migrateV35(); errV35 != nil {
			return errV35
		}
	}
	if version < 36 {
		if errV36 := d.migrateV36(); errV36 != nil {
			return errV36
		}
	}
	if version < 37 {
		if errV37 := d.migrateV37(); errV37 != nil {
			return errV37
		}
	}
	// Runs on every boot: databases already at v3 but created before the
	// widening still carry the old reason CHECK, and the fix is idempotent.
	return d.rebuildLedgerCheck()
}

// SchemaVersion reports the applied schema version.
func (d *DB) SchemaVersion() (int, error) {
	var version int
	errQuery := d.sql.QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version)
	if errQuery != nil {
		return 0, fmt.Errorf("read schema version: %w", errQuery)
	}
	return version, nil
}

// SQL exposes the handle for repositories in this package.
func (d *DB) SQL() *sql.DB { return d.sql }

// Close releases the database handle.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// Tx runs fn inside a transaction, rolling back on error or panic. Money moves
// (wallet debit + ledger row + usage row) must always go through here so they
// cannot land half-written.
func (d *DB) Tx(fn func(tx *sql.Tx) error) (err error) {
	tx, errBegin := d.sql.Begin()
	if errBegin != nil {
		return fmt.Errorf("begin tx: %w", errBegin)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if errRollback := tx.Rollback(); errRollback != nil {
				err = fmt.Errorf("panic %v (rollback: %v)", recovered, errRollback)
				return
			}
			err = fmt.Errorf("panic during tx: %v", recovered)
		}
	}()
	if errFn := fn(tx); errFn != nil {
		if errRollback := tx.Rollback(); errRollback != nil {
			return fmt.Errorf("%w (rollback: %v)", errFn, errRollback)
		}
		return errFn
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("commit tx: %w", errCommit)
	}
	return nil
}

// Now returns the millisecond timestamp used across every table.
func Now() int64 { return time.Now().UnixMilli() }
