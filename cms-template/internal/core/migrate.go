package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// CoreID ist die Modul-ID, unter der der Kern seine eigenen Migrationen
// (Tabellen core_…) in schema_migrations führt.
const CoreID = "core"

//go:embed migrations/*.sql
var coreMigrations embed.FS

func coreMigrationsFS() fs.FS {
	sub, _ := fs.Sub(coreMigrations, "migrations")
	return sub
}

// Migrationsdateien heißen NNN_name.sql (z. B. 001_shop.sql).
var migrationName = regexp.MustCompile(`^(\d{3})_[a-z0-9_]+\.sql$`)

type migration struct {
	module   string
	version  int
	name     string
	sql      string
	checksum string
}

type appliedMigration struct {
	name, checksum string
}

const schemaMigrationsDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
	module     TEXT    NOT NULL,
	version    INTEGER NOT NULL,
	name       TEXT    NOT NULL,
	checksum   TEXT    NOT NULL,
	applied_at TEXT    NOT NULL DEFAULT (datetime('now')),
	PRIMARY KEY (module, version)
)`

// Migrate wendet alle ausstehenden Migrationen an: zuerst die des Kerns
// (Modul-ID „core“), dann die der Module in der Reihenfolge von mods,
// innerhalb eines Moduls nach Version.
//
// Regeln: Migrationen werden nie geändert, nur angehängt. Eine geänderte,
// fehlende oder nachträglich eingeschobene Migration ist ein Fehler.
// Jede Datei läuft in einer eigenen Transaktion zusammen mit ihrem Eintrag in
// schema_migrations. Laufen mehrere Prozesse gleichzeitig (CGI), wendet genau
// einer die Datei an; die anderen warten (busy_timeout) und überspringen sie.
//
// Gibt es nichts zu tun, kostet ein Aufruf zwei kurze Abfragen – wichtig, weil im
// CGI-Modus jede Anfrage migriert.
func Migrate(ctx context.Context, db *sql.DB, mods []Module) error {
	pending, err := pendingMigrations(ctx, db, mods)
	if err != nil || len(pending) == 0 {
		return err
	}
	for _, m := range pending {
		if err := apply(ctx, db, m); err != nil {
			return err
		}
	}
	return nil
}

// MigrationsPending liefert die Zahl der ausstehenden Migrationen (für /healthz).
// Ein Fehler bedeutet: Datenbank nicht lesbar oder Migrationen passen nicht zum Binary.
func MigrationsPending(ctx context.Context, db *sql.DB, mods []Module) (int, error) {
	pending, err := pendingMigrations(ctx, db, mods)
	return len(pending), err
}

func pendingMigrations(ctx context.Context, db *sql.DB, mods []Module) ([]migration, error) {
	all, err := loadMigrations(CoreID, coreMigrationsFS())
	if err != nil {
		return nil, err
	}
	for _, m := range mods {
		ms, err := loadMigrations(m.ID(), m.Migrations())
		if err != nil {
			return nil, err
		}
		all = append(all, ms...)
	}
	applied, err := readApplied(ctx, db)
	if err != nil {
		return nil, err
	}
	return plan(all, applied)
}

func loadMigrations(module string, fsys fs.FS) ([]migration, error) {
	if fsys == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("migrate %s: %w", module, err)
	}
	var out []migration
	seen := map[int]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		mm := migrationName.FindStringSubmatch(e.Name())
		if mm == nil {
			return nil, fmt.Errorf("migrate %s: ungültiger Dateiname %q (erwartet NNN_name.sql)", module, e.Name())
		}
		v, _ := strconv.Atoi(mm[1])
		if v == 0 {
			return nil, fmt.Errorf("migrate %s: Version 000 ist nicht erlaubt (%s)", module, e.Name())
		}
		if prev, dup := seen[v]; dup {
			return nil, fmt.Errorf("migrate %s: Version %03d doppelt (%s, %s)", module, v, prev, e.Name())
		}
		seen[v] = e.Name()
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("migrate %s: %w", module, err)
		}
		sum := sha256.Sum256(b)
		out = append(out, migration{module: module, version: v, name: e.Name(), sql: string(b), checksum: hex.EncodeToString(sum[:])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

func readApplied(ctx context.Context, db *sql.DB) (map[string]map[int]appliedMigration, error) {
	if _, err := db.ExecContext(ctx, schemaMigrationsDDL); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	rows, err := db.QueryContext(ctx, `SELECT module, version, name, checksum FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	defer rows.Close()
	out := map[string]map[int]appliedMigration{}
	for rows.Next() {
		var mod string
		var v int
		var a appliedMigration
		if err := rows.Scan(&mod, &v, &a.name, &a.checksum); err != nil {
			return nil, fmt.Errorf("migrate: %w", err)
		}
		if out[mod] == nil {
			out[mod] = map[int]appliedMigration{}
		}
		out[mod][v] = a
	}
	return out, rows.Err()
}

// plan prüft die Dateien gegen den Stand der Datenbank und liefert die
// ausstehenden Migrationen. Module, die im Binary fehlen, werden nicht geprüft:
// Ihre Tabellen bleiben einfach liegen (z. B. nach Wechsel der Modulauswahl).
func plan(all []migration, applied map[string]map[int]appliedMigration) ([]migration, error) {
	files := map[string]map[int]migration{}
	for _, m := range all {
		if files[m.module] == nil {
			files[m.module] = map[int]migration{}
		}
		files[m.module][m.version] = m
	}
	for mod, versions := range applied {
		fm, present := files[mod]
		if !present {
			continue
		}
		for v, a := range versions {
			f, ok := fm[v]
			switch {
			case !ok:
				return nil, fmt.Errorf("migrate %s: angewendete Migration %03d (%s) fehlt im Binary", mod, v, a.name)
			case f.checksum != a.checksum:
				return nil, fmt.Errorf("migrate %s: Migration %s wurde nach dem Anwenden geändert – neue Migration anlegen statt bestehende zu ändern", mod, f.name)
			}
		}
	}
	var pending []migration
	for _, m := range all {
		if _, done := applied[m.module][m.version]; done {
			continue
		}
		for v := range applied[m.module] {
			if v > m.version {
				return nil, fmt.Errorf("migrate %s: Migration %s ist älter als bereits angewendete Version %03d – Migrationen nur anhängen", m.module, m.name, v)
			}
		}
		pending = append(pending, m)
	}
	return pending, nil
}

// MarkerForeignKeysOff als erste Zeile einer Migration schaltet für ihre
// Transaktion die Fremdschlüssel ab. Nötig, um eine Tabelle neu aufzubauen
// (z. B. für einen geänderten CHECK) – sonst löscht DROP TABLE abhängige Zeilen
// per ON DELETE CASCADE. Vor dem Commit prüft PRAGMA foreign_key_check, dass
// alle Bezüge noch stimmen (Verfahren nach sqlite.org/lang_altertable.html).
const MarkerForeignKeysOff = "-- styrixa:foreign-keys-off"

func apply(ctx context.Context, db *sql.DB, m migration) (err error) {
	// Eigene Verbindung: Das Pragma gilt pro Verbindung und wirkt nur außerhalb
	// einer Transaktion.
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
	}
	defer conn.Close()
	fkOff := strings.HasPrefix(m.sql, MarkerForeignKeysOff+"\n") || strings.HasPrefix(m.sql, MarkerForeignKeysOff+"\r\n")
	if fkOff {
		if _, err = conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
		}
		defer func() {
			if _, e := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`); e != nil {
				// Verbindung nicht zurück in den Pool geben: Sie liefe sonst ohne Fremdschlüssel.
				_ = conn.Raw(func(any) error { return driver.ErrBadConn })
				if err == nil {
					err = fmt.Errorf("migrate %s/%s: %w", m.module, m.name, e)
				}
			}
		}()
	}
	tx, err := conn.BeginTx(ctx, nil) // BEGIN IMMEDIATE (DSN): serialisiert parallele Prozesse
	if err != nil {
		return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	// Nach Erhalt der Sperre erneut prüfen: Ein anderer Prozess kann sie schon angewendet haben.
	var checksum string
	switch err = tx.QueryRowContext(ctx,
		`SELECT checksum FROM schema_migrations WHERE module = ? AND version = ?`, m.module, m.version).Scan(&checksum); {
	case err == nil:
		if checksum != m.checksum {
			return fmt.Errorf("migrate %s: Migration %s wurde nach dem Anwenden geändert", m.module, m.name)
		}
		return tx.Commit()
	case err != sql.ErrNoRows:
		return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
	}
	if _, err = tx.ExecContext(ctx, m.sql); err != nil {
		return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
	}
	if fkOff {
		if err = foreignKeyCheck(ctx, tx); err != nil {
			return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
		}
	}
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (module, version, name, checksum) VALUES (?, ?, ?, ?)`,
		m.module, m.version, m.name, m.checksum); err != nil {
		return fmt.Errorf("migrate %s/%s: %w", m.module, m.name, err)
	}
	return tx.Commit()
}

// foreignKeyCheck meldet einen Fehler, wenn eine Zeile auf einen fehlenden
// Eintrag verweist.
func foreignKeyCheck(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return err
		}
		return fmt.Errorf("Fremdschlüssel verletzt: %s (Zeile %d) → %s", table, rowid.Int64, parent)
	}
	return rows.Err()
}
