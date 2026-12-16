package site

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/kradalby/asparges/db/dbsqlc"
)

const (
	indexNowKeySetting = "indexnow_key"
	listChangedSetting = "events_list_changed_at"
)

// IndexNowKey is the site's IndexNow key, made on first use and kept: search
// engines tie the site's pings to it, so it must survive restarts.
func (s *Store) IndexNowKey(ctx context.Context) (string, error) {
	// 32 hex characters, inside IndexNow's 8–128 and its hex-only reading.
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails

	q := s.db.Queries()

	err := q.InsertSettingIfMissing(ctx, dbsqlc.InsertSettingIfMissingParams{Name: indexNowKeySetting, Value: hex.EncodeToString(b)})
	if err != nil {
		return "", fmt.Errorf("making indexnow key: %w", err)
	}

	key, err := q.GetSetting(ctx, indexNowKeySetting)
	if err != nil {
		return "", fmt.Errorf("reading indexnow key: %w", err)
	}

	return key, nil
}

// EventListChangedAt is when a published event last left the event list
// (hidden or deleted); zero if none has. The list's lastmod needs it: the
// events left on it do not show that one went.
func (s *Store) EventListChangedAt(ctx context.Context) (time.Time, error) {
	v, err := s.db.Queries().GetSetting(ctx, listChangedSetting)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("reading %s: %w", listChangedSetting, err)
	}

	ts, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("reading %s %q: %w", listChangedSetting, v, err)
	}

	return fromUnix(ts), nil
}

// listChanged records, in the transaction that hid or deleted a published
// event, that the event list changed at now.
func listChanged(ctx context.Context, q *dbsqlc.Queries, now time.Time) error {
	err := q.SetSetting(ctx, dbsqlc.SetSettingParams{Name: listChangedSetting, Value: strconv.FormatInt(now.Unix(), 10)})
	if err != nil {
		return fmt.Errorf("recording event list change: %w", err)
	}

	return nil
}
