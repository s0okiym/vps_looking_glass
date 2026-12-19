// Package store owns local history. Only the unprivileged web service opens SQLite.
package store

import (
	"bytes"
	"compress/zlib"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	_ "github.com/mattn/go-sqlite3"
	"github.com/s0okiym/vps_looking_glass/internal/record"
)

const day int64 = 86400

type tier struct{ width, keep int64 }

// Extra 15-minute rollups keep 7- and 14-day queries inexpensive.
var tiers = []tier{{1, day}, {60, 14 * day}, {900, 14 * day}}

type DB struct {
	db *sql.DB
	// A single writer advances the two rollups when a time boundary is crossed.
	folded [3]int64
}

func Open(name string) (*DB, error) {
	db, err := sql.Open("sqlite3", "file:"+name+"?_journal_mode=WAL&_busy_timeout=3000&_synchronous=NORMAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// Keep room for WAL files and housekeeping below the 512 MiB budget.
	_, err = db.Exec(`
 PRAGMA page_size=4096;
 PRAGMA max_page_count=98304;
 PRAGMA wal_autocheckpoint=256;
 PRAGMA journal_size_limit=8388608;
 CREATE TABLE IF NOT EXISTS samples (
   width INTEGER NOT NULL, stamp INTEGER NOT NULL, data BLOB NOT NULL,
   PRIMARY KEY(width,stamp)
 ) WITHOUT ROWID;`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db: db}, nil
}

func (s *DB) Close() error { return s.db.Close() }

var encoders = sync.Pool{New: func() any { w, _ := zlib.NewWriterLevel(io.Discard, zlib.BestSpeed); return w }}

func encode(p record.Point) ([]byte, error) {
	var b bytes.Buffer
	zw := encoders.Get().(*zlib.Writer)
	defer encoders.Put(zw)
	zw.Reset(&b)
	if err := json.NewEncoder(zw).Encode(p); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type reader interface {
	Query(string, ...any) (*sql.Rows, error)
}

func scan(db reader, width, from, to int64, fn func(record.Point)) error {
	rows, err := db.Query("SELECT data FROM samples WHERE width=? AND stamp>=? AND stamp<? ORDER BY stamp", width, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	var zr io.ReadCloser
	defer func() {
		if zr != nil {
			zr.Close()
		}
	}()
	for rows.Next() {
		var buf sql.RawBytes
		if err := rows.Scan(&buf); err != nil {
			return err
		}
		if zr == nil {
			zr, err = zlib.NewReader(bytes.NewReader(buf))
		} else {
			err = zr.(zlib.Resetter).Reset(bytes.NewReader(buf), nil)
		}
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(zr, 128<<10))
		if err != nil {
			return err
		}
		var p record.Point
		if err = json.Unmarshal(raw, &p); err != nil {
			return err
		}
		fn(p)
	}
	return rows.Err()
}

func put(tx *sql.Tx, w int64, p record.Point) error {
	data, err := encode(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT OR REPLACE INTO samples VALUES(?,?,?)", w, p.T, data)
	return err
}

func (s *DB) Append(p record.Point) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	next := s.folded
	if next[1] != p.T/60*60 {
		// Free old pages even if the previous write hit SQLITE_FULL.
		for _, t := range tiers {
			if _, err = tx.Exec("DELETE FROM samples WHERE width=? AND stamp<?", t.width, p.T-t.keep); err != nil {
				return err
			}
		}
	}
	for i := 1; i < len(tiers); i++ {
		width := tiers[i].width
		boundary := p.T / width * width
		if next[i] == boundary {
			continue
		}
		start := next[i]
		if start == 0 {
			// After restart roll up any complete time buckets not yet folded.
			if err = tx.QueryRow("SELECT COALESCE(MAX(stamp)+?,0) FROM samples WHERE width=?", width, width).Scan(&start); err != nil {
				return err
			}
		}
		var b record.Bucket
		var stamp int64
		var pending []record.Point
		err = scan(tx, tiers[i-1].width, start, boundary, func(p record.Point) {
			k := p.T / width * width
			if stamp != 0 && stamp != k {
				pending = append(pending, b.Finish())
			}
			b.Add(p, k)
			stamp = k
		})
		if err != nil {
			return err
		}
		if stamp != 0 {
			pending = append(pending, b.Finish())
		}
		for _, row := range pending {
			if err = put(tx, width, row); err != nil {
				return err
			}
		}
		next[i] = boundary
	}
	if err = put(tx, 1, p); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.folded = next
	return nil
}

// History reads the coarsest available tier and adds the open, unrolled tail.
// Use the last persisted timestamp instead of wall time for the tier cutoffs
// so partially filled buckets are visible even after an agent outage.
func (s *DB) History(from, to, step int64) ([]record.Point, error) {
	if step < 1 || from > to {
		return nil, fmt.Errorf("invalid history window")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var last int64
	if err = tx.QueryRow("SELECT COALESCE(MAX(stamp),0) FROM samples WHERE width=1").Scan(&last); err != nil {
		return nil, err
	}
	out := []record.Point{}
	var b record.Bucket
	var stamp int64
	add := func(p record.Point) {
		k := p.T / step * step
		if stamp != 0 && k != stamp {
			out = append(out, b.Finish())
		}
		b.Add(p, k)
		stamp = k
	}
	for i := len(tiers) - 1; i >= 0; i-- {
		w := tiers[i].width
		if step%w != 0 {
			continue
		}
		end := min(to+1, last/w*w)
		if i == 0 {
			end = to + 1
		}
		if from >= end {
			continue
		}
		if err := scan(tx, w, from, end, add); err != nil {
			return nil, err
		}
		from = end
	}
	if stamp != 0 {
		out = append(out, b.Finish())
	}
	return out, nil
}
