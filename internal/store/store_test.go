package store

import (
	"github.com/s0okiym/vps_looking_glass/internal/record"
	"path/filepath"
	"testing"
)

func TestRollupsAndRestart(t *testing.T) {
	f := filepath.Join(t.TempDir(), "history.db")
	db, err := Open(f)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	const start = 1700000100
	for i := int64(0); i < 1900; i += 5 {
		if i == 885 {
			db.Close()
			db, err = Open(f)
			if err != nil {
				t.Fatal(err)
			}
		}
		p := record.New(start + i)
		p.M["interval"] = 5
		p.M["cpu.busy"] = float64(i)
		if err = db.Append(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []int64{5, 60, 900} {
		points, err := db.History(start, start+1900, step)
		if err != nil {
			t.Fatal(err)
		}
		var sum, n float64
		for _, p := range points {
			sum += p.M["cpu.busy"] * p.M["interval"]
			n += p.M["interval"]
		}
		if n != 1900 || sum/n != 947.5 {
			t.Fatalf("step %d, coverage %v, mean %v", step, n, sum/n)
		}
	}
}
