package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	"github.com/tailscale/squibble"

	"github.com/kradalby/asparges/db/dbsqlc"
)

func openTest(t *testing.T) *DB {
	t.Helper()

	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })

	return d
}

func draft(year int64, slug string) dbsqlc.CreateEventParams {
	return dbsqlc.CreateEventParams{
		Year:      sql.NullInt64{Int64: year, Valid: year != 0},
		Slug:      slug,
		Title:     "Julemarked",
		Status:    "draft",
		CreatedAt: 1,
		UpdatedAt: 1,
	}
}

func photo(sha byte) dbsqlc.CreatePhotoParams {
	return dbsqlc.CreatePhotoParams{
		Sha256: strings.Repeat(string("0123456789abcdef"[sha%16]), 64),
		Mime:   "image/jpeg",
		Width:  4000,
		Height: 3000,
	}
}

func TestOpenTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	d, err := Open(t.Context(), path)
	require.NoError(t, err)
	require.NoError(t, d.Close())

	d, err = Open(t.Context(), path)
	require.NoError(t, err, "reopening an up-to-date database must not migrate")
	require.NoError(t, d.Close())
}

// A commit is on disk when it returns: the photo store removes and places
// files on its word.
func TestCommitsAreDurable(t *testing.T) {
	d := openTest(t)

	var sync int
	// The pragma is outside sqlc; raw SQL in a test is the exception.
	require.NoError(t, d.sql.QueryRowContext(t.Context(), "PRAGMA synchronous").Scan(&sync))
	require.Equal(t, 2, sync, "FULL")
}

func TestSettingKeepsFirstValue(t *testing.T) {
	q := openTest(t).Queries()

	require.NoError(t, q.InsertSettingIfMissing(t.Context(), dbsqlc.InsertSettingIfMissingParams{Name: "k", Value: "first"}))
	require.NoError(t, q.InsertSettingIfMissing(t.Context(), dbsqlc.InsertSettingIfMissingParams{Name: "k", Value: "second"}))

	v, err := q.GetSetting(t.Context(), "k")
	require.NoError(t, err)
	require.Equal(t, "first", v)
}

// A probe that meets another connection's lock (litestream's, a backup's)
// waits for it, rather than calling the database not this site's.
func TestMadeWaitsForALock(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "test.db")

	d, err := Open(ctx, path)
	require.NoError(t, err)
	require.NoError(t, d.Close())

	w, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = w.Close() })
	conn, err := w.Conn(ctx)
	require.NoError(t, err)
	// In rollback mode an exclusive lock keeps every reader out.
	_, err = conn.ExecContext(ctx, "PRAGMA journal_mode=DELETE; BEGIN EXCLUSIVE")
	require.NoError(t, err)
	time.AfterFunc(200*time.Millisecond, func() {
		_, _ = conn.ExecContext(ctx, "COMMIT")
		_ = conn.Close()
	})

	require.NoError(t, Made(ctx, path))
}

// The litestream tables appear in a replicated database at runtime; squibble
// must not treat them as drift.
func TestOpenIgnoresLitestreamTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	d, err := Open(t.Context(), path)
	require.NoError(t, err)
	// The schema catalog is outside sqlc; raw SQL in a test is the exception.
	_, err = d.sql.ExecContext(t.Context(), "CREATE TABLE _litestream_seq (id INTEGER PRIMARY KEY, seq INTEGER)")
	require.NoError(t, err)
	require.NoError(t, d.Close())

	d, err = Open(t.Context(), path)
	require.NoError(t, err)
	require.NoError(t, d.Close())
}

func TestSlugUniquePerYear(t *testing.T) {
	d := openTest(t)
	q := d.Queries()
	ctx := t.Context()

	_, err := q.CreateEvent(ctx, draft(2026, "julemarked"))
	require.NoError(t, err)

	_, err = q.CreateEvent(ctx, draft(2027, "julemarked"))
	require.NoError(t, err, "same slug in another year")

	_, err = q.CreateEvent(ctx, draft(0, "julemarked"))
	require.NoError(t, err, "undated draft")
	_, err = q.CreateEvent(ctx, draft(0, "julemarked"))
	require.NoError(t, err, "two undated drafts")

	_, err = q.CreateEvent(ctx, draft(2026, ""))
	require.NoError(t, err)
	_, err = q.CreateEvent(ctx, draft(2026, ""))
	require.NoError(t, err, "two untitled drafts")

	_, err = q.CreateEvent(ctx, draft(2026, "julemarked"))
	require.True(t, IsUniqueViolation(err), "got %v", err)
}

func TestEventChecks(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*dbsqlc.CreateEventParams)
	}{
		{"uppercase slug", func(p *dbsqlc.CreateEventParams) { p.Slug = "Julemarked" }},
		{"non-ascii slug", func(p *dbsqlc.CreateEventParams) { p.Slug = "vårkonsert" }},
		{"bad date", func(p *dbsqlc.CreateEventParams) { p.StartDate = "2026-02-30" }},
		{"loose date", func(p *dbsqlc.CreateEventParams) { p.StartDate = "2026-2-3" }},
		{"loose time", func(p *dbsqlc.CreateEventParams) { p.StartTime = "ca. 15:00" }},
		{"hour 24", func(p *dbsqlc.CreateEventParams) { p.StartTime = "24:00" }},
		{"end before start", func(p *dbsqlc.CreateEventParams) {
			p.StartDate, p.EndDate = "2026-11-14", "2026-11-13"
		}},
		{"unknown status", func(p *dbsqlc.CreateEventParams) { p.Status = "hidden" }},
		{"published without date", func(p *dbsqlc.CreateEventParams) {
			p.Status = "published"
			p.PublishedAt = sql.NullInt64{Int64: 1, Valid: true}
		}},
		{"published without published_at", func(p *dbsqlc.CreateEventParams) {
			p.Status = "published"
			p.StartDate = "2026-11-14"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := openTest(t)
			p := draft(2026, "julemarked")
			tt.mod(&p)
			_, err := d.Queries().CreateEvent(t.Context(), p)
			require.ErrorContains(t, err, "CHECK constraint failed")
		})
	}
}

func TestPhotoInUseCannotBeDeleted(t *testing.T) {
	d := openTest(t)
	q := d.Queries()
	ctx := t.Context()

	eventID, err := q.CreateEvent(ctx, draft(2026, "julemarked"))
	require.NoError(t, err)
	used, err := q.CreatePhoto(ctx, photo(1))
	require.NoError(t, err)
	inGallery, err := q.CreatePhoto(ctx, photo(2))
	require.NoError(t, err)
	free, err := q.CreatePhoto(ctx, photo(3))
	require.NoError(t, err)

	require.NoError(t, q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: used, Role: "main"}))
	require.NoError(t, q.InsertGalleryPhoto(ctx, dbsqlc.InsertGalleryPhotoParams{PhotoID: inGallery}))

	_, err = q.DeletePhoto(ctx, used)
	require.True(t, IsForeignKeyViolation(err), "event photo: got %v", err)
	_, err = q.DeletePhoto(ctx, inGallery)
	require.True(t, IsForeignKeyViolation(err), "gallery photo: got %v", err)

	n, err := q.DeletePhoto(ctx, free)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	// Deleting the event releases its photo.
	_, err = q.DeleteEvent(ctx, eventID)
	require.NoError(t, err)
	_, err = q.DeletePhoto(ctx, used)
	require.NoError(t, err)
}

func TestEventPhotoInvariants(t *testing.T) {
	d := openTest(t)
	q := d.Queries()
	ctx := t.Context()

	eventID, err := q.CreateEvent(ctx, draft(2026, "julemarked"))
	require.NoError(t, err)
	a, err := q.CreatePhoto(ctx, photo(1))
	require.NoError(t, err)
	b, err := q.CreatePhoto(ctx, photo(2))
	require.NoError(t, err)

	require.NoError(t, q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: a, Role: "main"}))

	err = q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: b, Role: "main", Position: 1})
	require.True(t, IsUniqueViolation(err), "second main photo: got %v", err)

	err = q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: b, Role: "extra", Position: 0})
	require.True(t, IsUniqueViolation(err), "duplicate position: got %v", err)

	err = q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: 999, Role: "extra", Position: 1})
	require.True(t, IsForeignKeyViolation(err), "missing photo: got %v", err)

	require.NoError(t, q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: b, Role: "poster", Position: 1}))

	c, err := q.CreatePhoto(ctx, photo(3))
	require.NoError(t, err)
	err = q.InsertEventPhoto(ctx, dbsqlc.InsertEventPhotoParams{EventID: eventID, PhotoID: c, Role: "poster", Position: 2})
	require.True(t, IsUniqueViolation(err), "second poster: got %v", err)
}

func TestCreatePhotoIsOnePerSha(t *testing.T) {
	d := openTest(t)
	q := d.Queries()

	_, err := q.CreatePhoto(t.Context(), photo(1))
	require.NoError(t, err)

	_, err = q.CreatePhoto(t.Context(), photo(1))
	require.True(t, IsUniqueViolation(err), "same sha256 twice: got %v", err)
}

func TestCropKinds(t *testing.T) {
	d := openTest(t)
	q := d.Queries()

	id, err := q.CreatePhoto(t.Context(), photo(1))
	require.NoError(t, err)

	for _, kind := range []string{"card", "banner", "share"} {
		require.NoError(t, q.UpsertPhotoCrop(t.Context(), dbsqlc.UpsertPhotoCropParams{PhotoID: id, Kind: kind, W: 10, H: 10}))
	}

	err = q.UpsertPhotoCrop(t.Context(), dbsqlc.UpsertPhotoCropParams{PhotoID: id, Kind: "full", W: 10, H: 10})
	require.ErrorContains(t, err, "CHECK constraint failed")

	require.NoError(t, q.UpsertPhotoCrop(t.Context(), dbsqlc.UpsertPhotoCropParams{PhotoID: id, Kind: "card", X: 5, W: 20, H: 25}))
	crops, err := q.ListPhotoCrops(t.Context(), id)
	require.NoError(t, err)
	require.Len(t, crops, 3)
	require.Equal(t, dbsqlc.PhotoCrop{PhotoID: id, Kind: "card", X: 5, W: 20, H: 25}, crops[1])
}

func TestPhotographers(t *testing.T) {
	d := openTest(t)
	q := d.Queries()
	ctx := t.Context()

	anita := dbsqlc.CreatePhotographerParams{Name: "Anita Saga", NameKey: "anita saga"}
	id, err := q.CreatePhotographer(ctx, anita)
	require.NoError(t, err)

	_, err = q.CreatePhotographer(ctx, dbsqlc.CreatePhotographerParams{Name: "ANITA SAGA", NameKey: "anita saga"})
	require.True(t, IsUniqueViolation(err), "same key: got %v", err)

	again, err := q.EnsurePhotographer(ctx, dbsqlc.EnsurePhotographerParams{
		Name: "Anita Saga", NameKey: "anita saga", Url: "https://ignored.example",
	})
	require.NoError(t, err)
	require.Equal(t, id, again)
	got, err := q.GetPhotographer(ctx, id)
	require.NoError(t, err)
	require.Empty(t, got.Url, "ensuring a known name must not overwrite it")

	for _, p := range []dbsqlc.CreatePhotographerParams{
		{Name: "", NameKey: "x"},
		{Name: " Lucky", NameKey: "lucky"},
		{Name: "Lucky", NameKey: ""},
		{Name: "Lucky", NameKey: "lucky", Url: "javascript:alert(1)"},
		{Name: "Lucky", NameKey: "lucky", Url: "https://"},
	} {
		_, err := q.CreatePhotographer(ctx, p)
		require.ErrorContains(t, err, "CHECK constraint failed", "%+v", p)
	}

	_, err = q.CreatePhotographer(ctx, dbsqlc.CreatePhotographerParams{Name: "Lucky", NameKey: "lucky", Url: "HTTPS://lucky.example"})
	require.NoError(t, err, "scheme case does not matter")

	p := photo(1)
	p.PhotographerID = sql.NullInt64{Int64: id, Valid: true}
	photoID, err := q.CreatePhoto(ctx, p)
	require.NoError(t, err)

	_, err = q.DeletePhotographer(ctx, id)
	require.True(t, IsForeignKeyViolation(err), "credited photographer: got %v", err)

	p = photo(2)
	p.PhotographerID = sql.NullInt64{Int64: 999, Valid: true}
	_, err = q.CreatePhoto(ctx, p)
	require.True(t, IsForeignKeyViolation(err), "missing photographer: got %v", err)

	_, err = q.DeletePhoto(ctx, photoID)
	require.NoError(t, err)
	n, err := q.DeletePhotographer(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

// A stale screen that names a deleted row must not reach a newer one.
func TestIDsAreNotReused(t *testing.T) {
	q := openTest(t).Queries()
	ctx := t.Context()

	e, err := q.CreateEvent(ctx, draft(0, ""))
	require.NoError(t, err)
	_, err = q.DeleteEvent(ctx, e)
	require.NoError(t, err)
	again, err := q.CreateEvent(ctx, draft(0, ""))
	require.NoError(t, err)
	require.Greater(t, again, e)

	p, err := q.CreatePhoto(ctx, photo(1))
	require.NoError(t, err)
	_, err = q.DeletePhoto(ctx, p)
	require.NoError(t, err)
	p2, err := q.CreatePhoto(ctx, photo(2))
	require.NoError(t, err)
	require.Greater(t, p2, p)
}

// Every way a photo row goes records it, in the same transaction, until
// the photo store has removed its files; uploaded again, it is no longer
// deleted.
func TestDeletedPhotosAreRecorded(t *testing.T) {
	d := openTest(t)
	q := d.Queries()
	ctx := t.Context()

	removed, err := q.CreatePhoto(ctx, photo(1))
	require.NoError(t, err)
	inGallery, err := q.CreatePhoto(ctx, photo(2))
	require.NoError(t, err)
	require.NoError(t, q.InsertGalleryPhoto(ctx, dbsqlc.InsertGalleryPhotoParams{PhotoID: inGallery}))
	_, err = q.CreatePhoto(ctx, photo(3))
	require.NoError(t, err)

	_, err = q.DeletePhoto(ctx, removed)
	require.NoError(t, err)

	gone, err := q.DeleteUnusedPhotos(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, []string{photo(3).Sha256}, gone)

	deleted, err := q.ListDeletedPhotos(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{photo(1).Sha256, photo(3).Sha256}, deleted)

	// A delete that rolls back records nothing.
	boom := errors.New("boom")
	require.ErrorIs(t, d.InTx(ctx, func(q *dbsqlc.Queries) error {
		_, err := q.DeleteGalleryPhoto(ctx, inGallery)
		require.NoError(t, err)
		_, err = q.DeletePhoto(ctx, inGallery)
		require.NoError(t, err)
		return boom
	}), boom)

	_, err = q.CreatePhoto(ctx, photo(1))
	require.NoError(t, err)
	require.NoError(t, q.ForgetDeletedPhoto(ctx, photo(3).Sha256))

	deleted, err = q.ListDeletedPhotos(ctx)
	require.NoError(t, err)
	require.Empty(t, deleted)

	// An upload about to store its files is recorded, unless a row owns
	// them already, until its row is written.
	require.NoError(t, q.RecordStoringPhoto(ctx, photo(1).Sha256))
	require.NoError(t, q.RecordStoringPhoto(ctx, photo(4).Sha256))
	deleted, err = q.ListDeletedPhotos(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{photo(4).Sha256}, deleted)

	_, err = q.CreatePhoto(ctx, photo(4))
	require.NoError(t, err)
	deleted, err = q.ListDeletedPhotos(ctx)
	require.NoError(t, err)
	require.Empty(t, deleted)
}

func TestInTxRollsBack(t *testing.T) {
	d := openTest(t)
	boom := errors.New("boom")

	err := d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := q.CreateEvent(t.Context(), draft(2026, "julemarked"))
		require.NoError(t, err)
		return boom
	})
	require.ErrorIs(t, err, boom)

	events, err := d.Queries().ListEvents(t.Context())
	require.NoError(t, err)
	require.Empty(t, events)
}

// Squibble compares column lists only, so a constraint changed in
// schema.sql without an update rule would never reach a production database.
// A database made with each schema an update rule starts from
// (testdata/schema-<digest>.sql), once opened, must hold exactly what a fresh
// one does: tables, columns, checks, keys and indexes; and every value it
// held.
func TestMigratedEqualsFresh(t *testing.T) {
	fresh := schemaOf(t, openTest(t).sql)

	require.NotEmpty(t, schema.Updates)

	for _, rule := range schema.Updates {
		file := "testdata/schema-" + rule.Source[:8] + ".sql"
		t.Run(filepath.Base(file), func(t *testing.T) {
			src, err := os.ReadFile(file)
			require.NoError(t, err, "keep the schema this rule migrates from")

			digest, err := squibble.SQLDigest(string(src))
			require.NoError(t, err)
			require.Equal(t, rule.Source, digest, "%s is not the schema this rule migrates from", file)

			path := filepath.Join(t.TempDir(), "old.db")
			raw, err := sql.Open("sqlite", path)
			require.NoError(t, err)
			require.NoError(t, (&squibble.Schema{Current: string(src)}).Apply(t.Context(), raw))
			// The old schema is outside sqlc, which knows only today's.
			_, err = raw.ExecContext(t.Context(), seedSQL)
			require.NoError(t, err)

			for _, stmt := range laterSQL {
				if _, err := raw.ExecContext(t.Context(), stmt); err != nil && !strings.Contains(err.Error(), "no such") {
					require.NoError(t, err, stmt)
				}
			}

			require.Empty(t, unseeded(t, raw), "give each column a value other than its default in seedSQL or laterSQL, so a rule that drops it fails here")

			seeded := rowsOf(t, raw)
			require.NoError(t, raw.Close())

			d, err := Open(t.Context(), path)
			require.NoError(t, err)
			t.Cleanup(func() { _ = d.Close() })

			if diff := cmp.Diff(fresh, schemaOf(t, d.sql)); diff != "" {
				t.Errorf("migrated schema differs from a fresh one (-fresh +migrated):\n%s", diff)
			}

			if diff := cmp.Diff(seeded, kept(seeded, rowsOf(t, d.sql))); diff != "" {
				t.Errorf("migration changed rows (-seeded +migrated):\n%s", diff)
			}

			// The schema catalog is outside sqlc; raw SQL in a test is the exception.
			rows, err := d.sql.QueryContext(t.Context(), "PRAGMA foreign_key_check")
			require.NoError(t, err)
			defer rows.Close()
			require.False(t, rows.Next(), "a migrated row points at a missing one")
			require.NoError(t, rows.Err())

			// Ids continue after the largest carried across.
			_, err = d.Queries().DeleteEvent(t.Context(), 9)
			require.NoError(t, err)
			id, err := d.Queries().CreateEvent(t.Context(), draft(0, ""))
			require.NoError(t, err)
			require.EqualValues(t, 10, id)
		})
	}
}

// seedSQL is rows linked as the site links them, in the columns every
// schema in testdata has, each column off its default in some row; a
// migration must carry each across.
const seedSQL = `
INSERT INTO events (id, year, slug, title, summary, body_md, start_date, start_time, end_date, end_time,
        price_text, ticket_url, show_in_menu, menu_label, status, cancelled, published_at, created_at, updated_at) VALUES
    (7, 2026, 'julemarked', 'Julemarked', 'Jul på gården', 'Boder og **gløgg**', '2026-11-14', '11:00', '2026-11-15', '16:00',
        'Gratis inngang', 'https://fabnite.example/jul', 1, 'Jul', 'published', 1, 100, 50, 100),
    (9, NULL, '', '', '', '', '', '', '', '', '', '', 0, '', 'draft', 0, NULL, 60, 61);
INSERT INTO event_dates (event_id, date) VALUES (7, '2026-11-21');
INSERT INTO photographers (id, name, name_key, url) VALUES (3, 'Ola', 'ola', 'https://ola.example');
INSERT INTO photos (id, sha256, mime, width, height, alt, photographer_id, created_at, updated_at) VALUES
    (12, '1111111111111111111111111111111111111111111111111111111111111111', 'image/jpeg', 4000, 3000, 'Låven', 3, 10, 20),
    (13, '2222222222222222222222222222222222222222222222222222222222222222', 'image/png', 800, 600, '', NULL, 11, 21);
INSERT INTO photo_crops (photo_id, kind, x, y, w, h) VALUES (12, 'card', 1, 2, 2400, 3000);
INSERT INTO event_photos (event_id, photo_id, role, position) VALUES (7, 12, 'main', 0), (7, 13, 'extra', 1);
INSERT INTO gallery_photos (photo_id, position, updated_at) VALUES (13, 0, 30);`

// laterSQL fills what later schemas added; on a schema without the table
// or column, a statement is skipped.
var laterSQL = []string{
	`INSERT INTO settings (name, value) VALUES ('indexnow_key', 'abc')`,
	`UPDATE events SET slug_from_title = 1 WHERE id = 9`,
	`UPDATE photos SET caption = 'Låven i snø' WHERE id = 12`,
}

// columns maps each of the database's own tables to its columns' defaults,
// as SQL. The schema catalog is outside sqlc; raw SQL in a test is the
// exception, and so are the old schemas sqlc does not know.
func columns(t *testing.T, db *sql.DB) map[string]map[string]string {
	t.Helper()

	rows, err := db.QueryContext(t.Context(), `SELECT m.name, p.name, coalesce(p.dflt_value, 'NULL')
FROM sqlite_schema AS m, pragma_table_info(m.name) AS p
WHERE m.type = 'table' AND m.name NOT LIKE '\_%' ESCAPE '\' AND m.name NOT LIKE 'sqlite\_%' ESCAPE '\'`)
	require.NoError(t, err)
	defer rows.Close()

	out := map[string]map[string]string{}
	for rows.Next() {
		var table, col, dflt string
		require.NoError(t, rows.Scan(&table, &col, &dflt))

		if out[table] == nil {
			out[table] = map[string]string{}
		}

		out[table][col] = dflt
	}
	require.NoError(t, rows.Err())

	return out
}

// rowsOf is every row of every table, a row as column → value, rows in a
// fixed order.
func rowsOf(t *testing.T, db *sql.DB) map[string][]map[string]any {
	t.Helper()

	out := map[string][]map[string]any{}

	for table, defaults := range columns(t, db) {
		cols := slices.Sorted(maps.Keys(defaults))
		out[table] = []map[string]any{}

		func() {
			rows, err := db.QueryContext(t.Context(), `SELECT "`+strings.Join(cols, `", "`)+`" FROM "`+table+`"`)
			require.NoError(t, err)
			defer rows.Close()

			for rows.Next() {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}

				require.NoError(t, rows.Scan(ptrs...))

				row := map[string]any{}
				for i, c := range cols {
					row[c] = vals[i]
				}

				out[table] = append(out[table], row)
			}
			require.NoError(t, rows.Err())
		}()

		slices.SortFunc(out[table], func(a, b map[string]any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	}

	return out
}

// kept is got's rows in the tables and columns of want: what a migration
// had to carry across, without what it added.
func kept(want, got map[string][]map[string]any) map[string][]map[string]any {
	out := map[string][]map[string]any{}

	for table, rows := range want {
		out[table] = []map[string]any{}

		for _, row := range got[table] {
			r := map[string]any{}
			for c := range rows[0] {
				r[c] = row[c]
			}

			out[table] = append(out[table], r)
		}

		slices.SortFunc(out[table], func(a, b map[string]any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	}

	return out
}

// unseeded names each column that holds its default in every row: a rule
// that dropped it would go unseen.
func unseeded(t *testing.T, db *sql.DB) []string {
	t.Helper()

	var out []string

	for table, defaults := range columns(t, db) {
		for col, dflt := range defaults {
			var n int
			require.NoError(t, db.QueryRowContext(t.Context(),
				`SELECT count(*) FROM "`+table+`" WHERE "`+col+`" IS NOT `+dflt).Scan(&n))

			if n == 0 {
				out = append(out, table+"."+col)
			}
		}
	}

	return out
}

// schemaOf is every table and index in sqlite_schema with its statement in
// a canonical form; see canonical.
func schemaOf(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()

	// The schema catalog is outside sqlc; raw SQL in a test is the exception.
	rows, err := db.QueryContext(t.Context(),
		"SELECT type || ' ' || name, coalesce(sql, '') FROM sqlite_schema WHERE name NOT LIKE '\\_%' ESCAPE '\\'")
	require.NoError(t, err)
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var name, stmt string
		require.NoError(t, rows.Scan(&name, &stmt))
		out[name] = canonical(stmt)
	}
	require.NoError(t, rows.Err())

	return out
}

var sqlComment = regexp.MustCompile(`--[^\n]*`)

// canonical makes two statements that define the same thing equal. SQLite
// keeps each as it was typed, and ALTER TABLE ADD COLUMN appends the column
// after any table constraint, where CREATE TABLE cannot have it, so a
// table's columns and constraints are compared as a set.
func canonical(stmt string) string {
	s := strings.Join(strings.Fields(sqlComment.ReplaceAllString(stmt, "")), " ")

	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if !strings.HasPrefix(s, "CREATE TABLE") || open < 0 || end < open {
		return s
	}

	var (
		items []string
		depth int
		start = open + 1
	)

	for i := open + 1; i < end; i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				items = append(items, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}

	items = append(items, strings.TrimSpace(s[start:end]))
	slices.Sort(items)

	return s[:open] + "(" + strings.Join(items, ", ") + ")" + s[end+1:]
}

// A connection the pool opens while a write is under way must not wait for
// it: reads in WAL mode never need the write lock.
func TestNewConnectionDoesNotWaitForAWrite(t *testing.T) {
	d := openTest(t)

	write, err := d.sql.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = write.Rollback() })

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	// Every idle connection is busy, so this read opens a new one.
	require.NoError(t, d.ReadTx(ctx, func(q *dbsqlc.Queries) error {
		_, err := q.ListEvents(ctx)
		return err
	}))
}
