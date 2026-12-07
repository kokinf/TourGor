package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

//go:embed *.up.sql
var scripts embed.FS

const legacyInitial = "000001_init.up.sql"
const cleanInitial = "000001_schema.up.sql"

// Проверяет готовность схемы и контрольные суммы миграций
func Check(ctx context.Context, db *sql.DB) error {
	var schema string
	if err := db.QueryRowContext(ctx, "SELECT quote_ident(current_schema())").Scan(&schema); err != nil {
		return errors.New("database migrations are not ready")
	}
	ledger := schema + ".schema_migrations"
	var legacy, clean bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+ledger+" WHERE version=$1),EXISTS(SELECT 1 FROM "+ledger+" WHERE version=$2)", legacyInitial, cleanInitial).Scan(&legacy, &clean); err != nil || legacy == clean {
		return errors.New("database migration baseline is not ready")
	}
	files, err := fs.Glob(scripts, "*.up.sql")
	if err != nil {
		return err
	}
	for _, name := range files {
		if (legacy && name == cleanInitial) || (!legacy && name == legacyInitial) {
			continue
		}
		var checksum string
		if err := db.QueryRowContext(ctx, "SELECT checksum FROM "+schema+".schema_migrations WHERE version=$1", name).Scan(&checksum); err != nil {
			return errors.New("database migrations are not ready")
		}
		data, err := scripts.ReadFile(name)
		if err != nil {
			return err
		}
		if checksum != digest(data) {
			return fmt.Errorf("applied migration checksum differs: %s", name)
		}
	}
	return nil
}

// Apply не предполагает автоматически применение начальной миграции старой схемы
func Apply(ctx context.Context, db *sql.DB, baselineLegacy bool) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var schema string
	if err := conn.QueryRowContext(ctx, "SELECT quote_ident(current_schema())").Scan(&schema); err != nil {
		return err
	}
	ledger := schema + ".schema_migrations"
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock(745189001)"); err != nil {
		return err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock(745189001)"); err != nil {
			// При ошибке снятия блокировки соединение не должно вернуться в пул
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	var usersExist, ledgerExists bool
	if err := conn.QueryRowContext(ctx, "SELECT to_regclass(format('%I.users',current_schema())) IS NOT NULL, to_regclass(format('%I.schema_migrations',current_schema())) IS NOT NULL").Scan(&usersExist, &ledgerExists); err != nil {
		return err
	}
	if usersExist && !ledgerExists && !baselineLegacy {
		return errors.New("legacy database requires verified backup/restore and explicit -baseline-legacy")
	}
	if baselineLegacy && !ledgerExists {
		if !usersExist {
			return errors.New("legacy baseline requires an existing schema")
		}
		var count int
		if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND
            (table_name,column_name) IN (('users','password_hash'),('tours','price'),('passengers','user_id'),('documents','file_path'),('bookings','travel_start'))`).Scan(&count); err != nil {
			return err
		}
		if count != 5 {
			return errors.New("legacy schema does not match the baseline; manual reconciliation required")
		}
	}
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+ledger+` (
        version TEXT PRIMARY KEY, checksum TEXT NOT NULL, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	var legacy, clean bool
	if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+ledger+" WHERE version=$1),EXISTS(SELECT 1 FROM "+ledger+" WHERE version=$2)", legacyInitial, cleanInitial).Scan(&legacy, &clean); err != nil {
		return err
	}
	if legacy && clean {
		return errors.New("conflicting migration baselines; manual reconciliation required")
	}
	if !legacy && !clean {
		legacy = usersExist && !ledgerExists && baselineLegacy
	}
	files, err := fs.Glob(scripts, "*.up.sql")
	if err != nil {
		return err
	}
	for _, name := range files {
		if (legacy && name == cleanInitial) || (!legacy && name == legacyInitial) {
			continue
		}
		data, err := scripts.ReadFile(name)
		if err != nil {
			return err
		}
		checksum := digest(data)
		var applied string
		err = conn.QueryRowContext(ctx, "SELECT checksum FROM "+ledger+" WHERE version=$1", name).Scan(&applied)
		if err == nil {
			if checksum != applied {
				return fmt.Errorf("applied migration checksum differs: %s", name)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if !(name == legacyInitial && usersExist && !ledgerExists && baselineLegacy) {
			_, err = tx.ExecContext(ctx, string(data))
		}
		if err == nil {
			var result sql.Result
			result, err = tx.ExecContext(ctx, "INSERT INTO "+ledger+"(version,checksum) VALUES($1,$2)", name, checksum)
			if err == nil {
				var count int64
				count, err = result.RowsAffected()
				if err == nil && count != 1 {
					err = errors.New("migration version was not recorded")
				}
			}
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s failed: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Вычисляет контрольную сумму содержимого
func digest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
