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
	ID, Repo, Model, Endpoint string
	At                        time.Time
	Usage                     *Tokens
	EstimatedMicroUSD         *int64
}

// Input and Output include cache and reasoning tokens, respectively.
type Tokens struct {
	Input, Output                    int64
	CacheRead, CacheWrite, Reasoning *int64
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
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS attempts(id TEXT PRIMARY KEY NOT NULL, day TEXT NOT NULL, repo TEXT NOT NULL, model TEXT NOT NULL, endpoint TEXT NOT NULL, input INTEGER, output INTEGER, cache_read INTEGER, cache_write INTEGER, reasoning INTEGER, micro_usd INTEGER); CREATE INDEX IF NOT EXISTS attempts_day ON attempts(day)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Ledger{db}, nil
}
func (l *Ledger) Close() error { return l.db.Close() }

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_./:+-]{1,512}$`)

func (l *Ledger) Record(ctx context.Context, e Event) (bool, error) {
	for _, s := range []string{e.ID, e.Repo, e.Model, e.Endpoint} {
		if !identifier.MatchString(s) || strings.Contains(s, "://") {
			return false, errors.New("usage ledger requires safe identifiers, not URLs or free text")
		}
	}
	if e.At.IsZero() {
		return false, errors.New("missing attempt time")
	}
	if e.EstimatedMicroUSD != nil && *e.EstimatedMicroUSD < 0 {
		return false, errors.New("negative estimated cost")
	}
	var input, output, cr, cw, r *int64
	if t := e.Usage; t != nil {
		input, output, cr, cw, r = &t.Input, &t.Output, t.CacheRead, t.CacheWrite, t.Reasoning
		for _, n := range []*int64{input, output, cr, cw, r} {
			if n != nil && *n < 0 {
				return false, errors.New("negative token count")
			}
		}
	}
	res, err := l.db.ExecContext(ctx, `INSERT INTO attempts(id,day,repo,model,endpoint,input,output,cache_read,cache_write,reasoning,micro_usd) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, e.ID, e.At.UTC().Format(time.DateOnly), e.Repo, e.Model, e.Endpoint, input, output, cr, cw, r, e.EstimatedMicroUSD)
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
	EstimatedMicroUSD                     *int64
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
	stmt := "SELECT " + group + `,count(*),count(*)-count(input),coalesce(sum(input),0),coalesce(sum(output),0),sum(cache_read),sum(cache_write),sum(reasoning),sum(micro_usd),count(*)-count(micro_usd) FROM attempts WHERE 1=1`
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
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Group, &r.Attempts, &r.MissingUsage, &r.Input, &r.Output, &r.CacheRead, &r.CacheWrite, &r.Reasoning, &r.EstimatedMicroUSD, &r.UnknownCost); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
