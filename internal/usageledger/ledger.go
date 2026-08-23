// Package usageledger stores immutable attempt-level accounting, not conversations.
package usageledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Ledger struct{ db *sql.DB }

// Event.ID is globally unique per attempt and stable across delivery retries.
// Repo, Model and Endpoint are caller-assigned safe identifiers, not URLs.
type Event struct {
	ID, Repo, Model, Endpoint           string
	At                                  time.Time
	Usage                               *Tokens
	ReportedMicroUSD, EstimatedMicroUSD *int64
}

// Input and Output include cache and reasoning tokens, respectively.
type Tokens struct {
	Input, Output                    int64
	CacheRead, CacheWrite, Reasoning *int64
	InputUnknown, OutputUnknown      bool
}

func Open(configDir string) (*Ledger, error) {
	if !filepath.IsAbs(configDir) {
		return nil, errors.New("usage ledger needs an absolute global config directory")
	}
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(configDir, "usage.sqlite")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Ledger{db}, nil
}
func initSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS attempts(id TEXT PRIMARY KEY NOT NULL, day TEXT NOT NULL, repo TEXT NOT NULL, model TEXT NOT NULL, endpoint TEXT NOT NULL, input INTEGER, output INTEGER, cache_read INTEGER, cache_write INTEGER, reasoning INTEGER, micro_usd INTEGER, reported_micro_usd INTEGER); CREATE INDEX IF NOT EXISTS attempts_day ON attempts(day)`); err != nil {
		return err
	}
	var hasReported int
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('attempts') WHERE name = 'reported_micro_usd'`).Scan(&hasReported); err != nil {
		return err
	}
	if hasReported == 0 {
		if _, err := tx.Exec(`ALTER TABLE attempts ADD COLUMN reported_micro_usd INTEGER`); err != nil {
			return err
		}
	}
	var hasPending int
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('attempts') WHERE name = 'pending'`).Scan(&hasPending); err != nil {
		return err
	}
	if hasPending == 0 {
		if _, err := tx.Exec(`ALTER TABLE attempts ADD COLUMN pending INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (l *Ledger) Close() error { return l.db.Close() }

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_./:+-]{1,512}$`)

func (l *Ledger) Record(ctx context.Context, e Event) (bool, error) {
	return l.write(ctx, e, false, false)
}

// Begin persists an unpriced attempt before the network request starts.
func (l *Ledger) Begin(ctx context.Context, e Event) (bool, error) {
	return l.write(ctx, e, true, false)
}

// Finish seals a pending attempt once, even if its usage is unknown.
func (l *Ledger) Finish(ctx context.Context, e Event) (bool, error) {
	return l.write(ctx, e, false, true)
}

func (l *Ledger) write(ctx context.Context, e Event, pending, finish bool) (bool, error) {
	for _, s := range []string{e.ID, e.Repo, e.Model, e.Endpoint} {
		if !identifier.MatchString(s) || strings.Contains(s, "://") {
			return false, errors.New("usage ledger requires safe identifiers, not URLs or free text")
		}
	}
	if e.At.IsZero() {
		return false, errors.New("missing attempt time")
	}
	if e.ReportedMicroUSD != nil && e.EstimatedMicroUSD != nil {
		return false, errors.New("attempt cost cannot be both reported and estimated")
	}
	for _, cost := range []*int64{e.ReportedMicroUSD, e.EstimatedMicroUSD} {
		if cost != nil && *cost < 0 {
			return false, errors.New("negative cost")
		}
	}
	var input, output, cr, cw, r *int64
	if t := e.Usage; t != nil {
		if !t.InputUnknown {
			input = &t.Input
		}
		if !t.OutputUnknown {
			output = &t.Output
		}
		cr, cw, r = t.CacheRead, t.CacheWrite, t.Reasoning
		for _, n := range []*int64{input, output, cr, cw, r} {
			if n != nil && *n < 0 {
				return false, errors.New("negative token count")
			}
		}
	}
	var res sql.Result
	var err error
	if finish {
		res, err = l.db.ExecContext(ctx, `UPDATE attempts SET pending=0,input=?,output=?,cache_read=?,cache_write=?,reasoning=?,micro_usd=?,reported_micro_usd=? WHERE id=? AND pending=1`, input, output, cr, cw, r, e.EstimatedMicroUSD, e.ReportedMicroUSD, e.ID)
	} else {
		res, err = l.db.ExecContext(ctx, `INSERT INTO attempts(id,day,repo,model,endpoint,input,output,cache_read,cache_write,reasoning,micro_usd,reported_micro_usd,pending) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, e.ID, e.At.UTC().Format(time.DateOnly), e.Repo, e.Model, e.Endpoint, input, output, cr, cw, r, e.EstimatedMicroUSD, e.ReportedMicroUSD, pending)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Query dates are inclusive UTC calendar dates. Empty filters are unbounded.
type Query struct{ From, To, Repo, Model, Endpoint, By string }
type Row struct {
	Group                                 string
	Attempts, MissingUsage, Input, Output int64
	CacheRead, CacheWrite, Reasoning      *int64
	ReportedMicroUSD, EstimatedMicroUSD   *int64
	UnknownCost                           int64
}

func (l *Ledger) Report(ctx context.Context, q Query) ([]Row, error) {
	for _, d := range []string{q.From, q.To} {
		if d != "" {
			if _, err := time.Parse(time.DateOnly, d); err != nil {
				return nil, fmt.Errorf("invalid UTC date: %w", err)
			}
		}
	}
	if q.From != "" && q.To != "" && q.From > q.To {
		return nil, errors.New("from date is after to date")
	}
	group := "'all'"
	switch q.By {
	case "", "all":
	case "repo", "model", "endpoint":
		group = q.By
	default:
		return nil, errors.New("by must be all, repo, model or endpoint")
	}
	stmt := "SELECT " + group + `,count(*),count(*)-count(CASE WHEN input IS NOT NULL AND output IS NOT NULL THEN 1 END),coalesce(sum(input),0),coalesce(sum(output),0),sum(cache_read),sum(cache_write),sum(reasoning),sum(reported_micro_usd),sum(micro_usd),count(*)-count(coalesce(reported_micro_usd,micro_usd)) FROM attempts WHERE 1=1`
	var args []any
	for _, f := range []struct{ predicate, value string }{{"day>=?", q.From}, {"day<=?", q.To}, {"repo=?", q.Repo}, {"model=?", q.Model}, {"endpoint=?", q.Endpoint}} {
		if f.value != "" {
			stmt += " AND " + f.predicate
			args = append(args, f.value)
		}
	}
	if group != "'all'" {
		stmt += " GROUP BY 1 ORDER BY 1"
	}
	rows, err := l.db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Group, &r.Attempts, &r.MissingUsage, &r.Input, &r.Output, &r.CacheRead, &r.CacheWrite, &r.Reasoning, &r.ReportedMicroUSD, &r.EstimatedMicroUSD, &r.UnknownCost); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
