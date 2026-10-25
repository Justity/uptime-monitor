package sqlstore

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/storage"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

const (
	millisPerDay            = 86_400_000
	pgMigrationLockID int64 = 0x757074696d65
)

//go:embed migrations/sqlite/*.sql migrations/postgres/*.sql
var migrationsFS embed.FS

type Store struct {
	db     *sql.DB
	driver string
	now    func() time.Time
}

var _ storage.Store = (*Store)(nil)

func Open(ctx context.Context, driver, dsn string) (*Store, error) {
	switch driver {
	case "sqlite":
		preparedDSN, err := prepareSQLiteDSN(dsn)
		if err != nil {
			return nil, err
		}
		db, err := sql.Open("sqlite", preparedDSN)
		if err != nil {
			return nil, fmt.Errorf("open sqlite: %w", err)
		}
		db.SetMaxOpenConns(1)
		if err := db.PingContext(ctx); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping sqlite: %w", err)
		}
		return &Store{
			db:     db,
			driver: driver,
			now:    func() time.Time { return time.Now().UTC() },
		}, nil
	case "postgres":
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			return nil, fmt.Errorf("open postgres: %w", err)
		}
		db.SetMaxOpenConns(25)
		db.SetMaxIdleConns(10)
		db.SetConnMaxLifetime(30 * time.Minute)
		db.SetConnMaxIdleTime(5 * time.Minute)
		if err := db.PingContext(ctx); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("ping postgres: %w", err)
		}
		return &Store{
			db:     db,
			driver: driver,
			now:    func() time.Time { return time.Now().UTC() },
		}, nil
	default:
		return nil, fmt.Errorf("unsupported storage driver %q", driver)
	}
}

func prepareSQLiteDSN(dsn string) (string, error) {
	if !strings.Contains(dsn, ":memory:") && !strings.Contains(dsn, "mode=memory") {
		pathPart := strings.TrimPrefix(dsn, "file:")
		if idx := strings.IndexByte(pathPart, '?'); idx >= 0 {
			pathPart = pathPart[:idx]
		}
		if pathPart != "" {
			dir := filepath.Dir(pathPart)
			if dir != "." && dir != "" {
				if err := os.MkdirAll(dir, 0o750); err != nil {
					return "", fmt.Errorf("create sqlite parent directory %q: %w", dir, err)
				}
			}
		}
	}

	if !strings.Contains(dsn, "_pragma") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn += sep + "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	}
	return dsn, nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) Close() error {
	return s.db.Close()
}

type migrationFile struct {
	version int
	name    string
	sql     string
}

type migrationRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

func (s *Store) Migrate(ctx context.Context) error {
	migrations, err := loadMigrations(s.driver)
	if err != nil {
		return err
	}

	if s.driver == "postgres" {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return fmt.Errorf("acquire postgres connection for migrations: %w", err)
		}
		defer conn.Close()

		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, pgMigrationLockID); err != nil {
			return fmt.Errorf("acquire postgres migration lock: %w", err)
		}
		defer func() {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, pgMigrationLockID)
		}()

		return s.applyMigrations(ctx, conn, migrations)
	}

	return s.applyMigrations(ctx, s.db, migrations)
}

func (s *Store) applyMigrations(ctx context.Context, runner migrationRunner, migrations []migrationFile) error {
	if _, err := runner.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at BIGINT NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := make(map[int]bool)
	rows, err := runner.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("query applied migrations: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate schema_migrations: %w", err)
	}
	_ = rows.Close()

	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := runner.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %04d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("execute migration %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, applied_at) VALUES ($1, $2)`,
			m.version, s.now().UTC().UnixMilli(),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", m.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", m.name, err)
		}
	}
	return nil
}

func loadMigrations(driver string) ([]migrationFile, error) {
	dir := filepath.ToSlash(filepath.Join("migrations", driver))
	entries, err := fs.ReadDir(migrationsFS, dir)
	if err != nil {
		return nil, fmt.Errorf("read migrations for %s: %w", driver, err)
	}

	var files []migrationFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("invalid migration filename %q", entry.Name())
		}
		version, err := strconv.Atoi(prefix)
		if err != nil {
			return nil, fmt.Errorf("parse migration version %q: %w", entry.Name(), err)
		}
		raw, err := fs.ReadFile(migrationsFS, dir+"/"+entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		files = append(files, migrationFile{
			version: version,
			name:    entry.Name(),
			sql:     string(raw),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].version < files[j].version
	})
	return files, nil
}

func (s *Store) SyncMonitors(ctx context.Context, monitors []monitor.Monitor) error {
	nowMs := s.now().UTC().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin monitor sync: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.ExecContext(ctx,
		`UPDATE monitors SET archived = TRUE, updated_at = $1 WHERE archived = FALSE`,
		nowMs,
	); err != nil {
		return fmt.Errorf("archive monitors: %w", err)
	}

	const upsertSQL = `
		INSERT INTO monitors (id, name, type, target, paused, archived, created_at, updated_at)
		VALUES ($1, $2, $3, $4, FALSE, FALSE, $5, $6)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			type = excluded.type,
			target = excluded.target,
			archived = FALSE,
			updated_at = excluded.updated_at`

	for _, m := range monitors {
		if _, err = tx.ExecContext(ctx, upsertSQL, m.ID, m.Name, string(m.Type), m.Target, nowMs, nowMs); err != nil {
			return fmt.Errorf("upsert monitor %q: %w", m.ID, err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit monitor sync: %w", err)
	}
	return nil
}

func (s *Store) ListMonitorRecords(ctx context.Context) ([]storage.MonitorRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, type, target, paused, archived
		FROM monitors
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list monitor records: %w", err)
	}
	defer rows.Close()

	var out []storage.MonitorRecord
	for rows.Next() {
		var rec storage.MonitorRecord
		var typ string
		if err := rows.Scan(&rec.ID, &rec.Name, &typ, &rec.Target, &rec.Paused, &rec.Archived); err != nil {
			return nil, fmt.Errorf("scan monitor record: %w", err)
		}
		rec.Type = monitor.Type(typ)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate monitor records: %w", err)
	}
	return out, nil
}

func (s *Store) SetMonitorPaused(ctx context.Context, id string, paused bool) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE monitors SET paused = $1, updated_at = $2 WHERE id = $3`,
		paused, s.now().UTC().UnixMilli(), id,
	)
	if err != nil {
		return fmt.Errorf("set monitor paused %q: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected for %q: %w", id, err)
	}
	if affected == 0 {
		return storage.ErrNotFound
	}
	return nil
}

func (s *Store) SaveResult(ctx context.Context, res monitor.Result) error {
	var certExp sql.NullInt64
	if res.CertExpiresAt != nil {
		certExp = sql.NullInt64{Int64: res.CertExpiresAt.UTC().UnixMilli(), Valid: true}
	}
	checkedAt := res.CheckedAt
	if checkedAt.IsZero() {
		checkedAt = s.now()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO check_results (
			monitor_id, checked_at, status, latency_ms, status_code, message, cert_expires_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		res.MonitorID,
		checkedAt.UTC().UnixMilli(),
		string(res.Status),
		res.Latency.Milliseconds(),
		res.StatusCode,
		res.Message,
		certExp,
	)
	if err != nil {
		return fmt.Errorf("save result for %q: %w", res.MonitorID, err)
	}
	return nil
}

func (s *Store) ListResults(ctx context.Context, monitorID string, from, to time.Time, limit int) ([]monitor.Result, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT monitor_id, checked_at, status, latency_ms, status_code, message, cert_expires_at
		FROM check_results
		WHERE monitor_id = $1 AND checked_at >= $2 AND checked_at <= $3
		ORDER BY checked_at DESC, id DESC
		LIMIT $4`,
		monitorID, from.UTC().UnixMilli(), to.UTC().UnixMilli(), limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list results for %q: %w", monitorID, err)
	}
	defer rows.Close()

	var out []monitor.Result
	for rows.Next() {
		var (
			r          monitor.Result
			checkedMs  int64
			statusStr  string
			latencyMs  int64
			certExpRaw sql.NullInt64
		)
		if err := rows.Scan(&r.MonitorID, &checkedMs, &statusStr, &latencyMs, &r.StatusCode, &r.Message, &certExpRaw); err != nil {
			return nil, fmt.Errorf("scan check result: %w", err)
		}
		r.CheckedAt = time.UnixMilli(checkedMs).UTC()
		r.Status = monitor.Status(statusStr)
		r.Latency = time.Duration(latencyMs) * time.Millisecond
		if certExpRaw.Valid {
			t := time.UnixMilli(certExpRaw.Int64).UTC()
			r.CertExpiresAt = &t
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate check results: %w", err)
	}
	return out, nil
}

func (s *Store) Stats(ctx context.Context, monitorID string, from, to time.Time) (storage.Stats, error) {
	var st storage.Stats
	var avgMs float64
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'up' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'degraded' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'down' THEN 1 ELSE 0 END), 0),
			COALESCE(AVG(latency_ms), 0)
		FROM check_results
		WHERE monitor_id = $1 AND checked_at >= $2 AND checked_at <= $3`,
		monitorID, from.UTC().UnixMilli(), to.UTC().UnixMilli(),
	).Scan(&st.Total, &st.Up, &st.Degraded, &st.Down, &avgMs)
	if err != nil {
		return storage.Stats{}, fmt.Errorf("stats for %q: %w", monitorID, err)
	}
	st.AvgLatency = time.Duration(math.Round(avgMs)) * time.Millisecond
	return st, nil
}

func (s *Store) DailyStats(ctx context.Context, monitorID string, from, to time.Time) ([]storage.DayStats, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			(checked_at / 86400000) AS day_bucket,
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'up' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'degraded' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'down' THEN 1 ELSE 0 END), 0),
			COALESCE(AVG(latency_ms), 0)
		FROM check_results
		WHERE monitor_id = $1 AND checked_at >= $2 AND checked_at <= $3
		GROUP BY (checked_at / 86400000)
		ORDER BY (checked_at / 86400000) ASC`,
		monitorID, from.UTC().UnixMilli(), to.UTC().UnixMilli(),
	)
	if err != nil {
		return nil, fmt.Errorf("daily stats for %q: %w", monitorID, err)
	}
	defer rows.Close()

	var out []storage.DayStats
	for rows.Next() {
		var (
			dayBucket int64
			d         storage.DayStats
			avgMs     float64
		)
		if err := rows.Scan(&dayBucket, &d.Total, &d.Up, &d.Degraded, &d.Down, &avgMs); err != nil {
			return nil, fmt.Errorf("scan daily stats: %w", err)
		}
		d.Day = time.UnixMilli(dayBucket * millisPerDay).UTC()
		d.AvgLatency = time.Duration(math.Round(avgMs)) * time.Millisecond
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate daily stats: %w", err)
	}
	return out, nil
}

func (s *Store) CreateIncident(ctx context.Context, inc monitor.Incident) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO incidents (
			id, monitor_id, started_at, resolved_at, cause, acknowledged_at, acknowledged_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		inc.ID,
		inc.MonitorID,
		inc.StartedAt.UTC().UnixMilli(),
		nullableUnixMilli(inc.ResolvedAt),
		inc.Cause,
		nullableUnixMilli(inc.AcknowledgedAt),
		inc.AcknowledgedBy,
	)
	if err != nil {
		return fmt.Errorf("create incident %q: %w", inc.ID, err)
	}
	return nil
}

func (s *Store) ResolveIncident(ctx context.Context, id string, at time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET resolved_at = $1 WHERE id = $2 AND resolved_at IS NULL`,
		at.UTC().UnixMilli(), id,
	)
	if err != nil {
		return fmt.Errorf("resolve incident %q: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("resolve rows affected %q: %w", id, err)
	}
	if affected > 0 {
		return nil
	}

	var exists int
	err = s.db.QueryRowContext(ctx, `SELECT 1 FROM incidents WHERE id = $1`, id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check incident %q: %w", id, err)
	}
	return nil
}

func (s *Store) AcknowledgeIncident(ctx context.Context, id, by string, at time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET acknowledged_at = $1, acknowledged_by = $2 WHERE id = $3 AND acknowledged_at IS NULL`,
		at.UTC().UnixMilli(), by, id,
	)
	if err != nil {
		return fmt.Errorf("acknowledge incident %q: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("acknowledge rows affected %q: %w", id, err)
	}
	if affected > 0 {
		return nil
	}

	var exists int
	err = s.db.QueryRowContext(ctx, `SELECT 1 FROM incidents WHERE id = $1`, id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check incident %q: %w", id, err)
	}
	return storage.ErrConflict
}

func (s *Store) GetIncident(ctx context.Context, id string) (monitor.Incident, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, monitor_id, started_at, resolved_at, cause, acknowledged_at, acknowledged_by
		FROM incidents
		WHERE id = $1`, id,
	)
	inc, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return monitor.Incident{}, storage.ErrNotFound
	}
	if err != nil {
		return monitor.Incident{}, fmt.Errorf("get incident %q: %w", id, err)
	}
	return inc, nil
}

func (s *Store) ListIncidents(ctx context.Context, filter storage.IncidentFilter) ([]monitor.Incident, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}

	var clauses []string
	var args []any
	nextArg := 1

	if filter.MonitorID != "" {
		clauses = append(clauses, fmt.Sprintf("monitor_id = $%d", nextArg))
		args = append(args, filter.MonitorID)
		nextArg++
	}
	switch filter.State {
	case "open":
		clauses = append(clauses, "resolved_at IS NULL")
	case "resolved":
		clauses = append(clauses, "resolved_at IS NOT NULL")
	}

	query := `
		SELECT id, monitor_id, started_at, resolved_at, cause, acknowledged_at, acknowledged_by
		FROM incidents`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY started_at DESC LIMIT $%d", nextArg)
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	defer rows.Close()

	var out []monitor.Incident
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, fmt.Errorf("scan incident: %w", err)
		}
		out = append(out, inc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate incidents: %w", err)
	}
	return out, nil
}

func (s *Store) DeleteResultsBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM check_results WHERE checked_at < $1`,
		t.UTC().UnixMilli(),
	)
	if err != nil {
		return 0, fmt.Errorf("delete results before %s: %w", t.UTC().Format(time.RFC3339), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete results rows affected: %w", err)
	}
	return n, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanIncident(row scanner) (monitor.Incident, error) {
	var (
		inc        monitor.Incident
		startedMs  int64
		resolvedMs sql.NullInt64
		ackMs      sql.NullInt64
	)
	if err := row.Scan(
		&inc.ID,
		&inc.MonitorID,
		&startedMs,
		&resolvedMs,
		&inc.Cause,
		&ackMs,
		&inc.AcknowledgedBy,
	); err != nil {
		return monitor.Incident{}, err
	}
	inc.StartedAt = time.UnixMilli(startedMs).UTC()
	if resolvedMs.Valid {
		t := time.UnixMilli(resolvedMs.Int64).UTC()
		inc.ResolvedAt = &t
	}
	if ackMs.Valid {
		t := time.UnixMilli(ackMs.Int64).UTC()
		inc.AcknowledgedAt = &t
	}
	return inc, nil
}

func nullableUnixMilli(t *time.Time) sql.NullInt64 {
	if t == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UTC().UnixMilli(), Valid: true}
}
