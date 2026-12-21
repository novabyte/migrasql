// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/novabyte/migrasql/internal/parse"
)

// FuzzFormat checks that any input migrasql's parser accepts formats without
// error, which means the formatter's own check passed, and that formatting
// the output again changes nothing.
func FuzzFormat(f *testing.F) {
	seeds := []string{
		"select 1",
		"select a,b from t where x=1 and (y<>2 or z between 1 and 3) order by a desc",
		"insert into t values(1,'a'),(2,'b') on conflict (a) do update set b=excluded.b",
		"create table t (a int primary key, b text not null default '', check (a > 0))",
		"create table t (-- c\n a int not null, bb text, key k (a), [c] numeric(10, 2) default 0 /* d */, primary key (a))",
		"create unique index if not exists i on t using btree (a) include (b) where a > 0 and b is null",
		"select 'a'\n'b', $$x$$, E'\\'', 1.5e-3, x->>'k', a::int, -1, a=-1",
		"select a -- c\n, b /* d */ from t; -- e\n-- f\nselect 2",
		"create trigger t before insert on a for each row begin if new.x then set new.y = 1; end if; end",
		"select case when a then b else c end as x, (select max(y) from u) from t",
		"with r as (select 1) select * from r union all select 2",
		"-- +migrate Up\nselect 1;\n-- +migrate Down\nselect 2;",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	inputs, _ := filepath.Glob(filepath.Join("testdata", "*.sql"))
	for _, path := range inputs {
		if src, err := os.ReadFile(path); err == nil {
			f.Add(string(src))
		}
	}
	f.Fuzz(func(t *testing.T, src string) {
		if _, err := parse.Parse(src); err != nil {
			return
		}
		for _, opts := range []Options{{}, {Width: 30, River: true}, {Width: 1, Tabs: true}} {
			out, err := Format([]byte(src), opts)
			if err != nil {
				t.Fatalf("Format(%q, %+v) error = %v", src, opts, err)
			}
			again, err := Format(out, opts)
			if err != nil {
				t.Fatalf("Format(%q, %+v) of its own output %q error = %v", src, opts, out, err)
			}
			if !bytes.Equal(again, out) {
				t.Fatalf("Format(%q, %+v) is not idempotent:\nfirst:\n%s\nsecond:\n%s", src, opts, out, again)
			}
		}
	})
}
