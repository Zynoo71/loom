package store

import (
	"context"
	"time"
)

// Only upstream-side trouble counts as a failure; a 400 is the caller's request.
const upstreamFailedSQL = `(status >= 500 OR status IN (401, 403, 408, 429))`

const (
	healthWindow    = 24 * time.Hour
	millisPerSecond = 1000
)

type ProviderHealth struct {
	Provider  string    `json:"provider"`
	LastOK    time.Time `json:"last_ok,omitzero"`
	LastFail  time.Time `json:"last_fail,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	Calls24h  int64     `json:"calls_24h"`
	Errors24h int64     `json:"errors_24h"`
	// Over its successful streamed calls of 24 hours, the speed counted after the first byte. How fast it answers
	// belongs with how well.
	MedianTTFBMS                int64   `json:"ttfb_ms,omitempty"`
	MedianOutputTokensPerSecond float64 `json:"out_per_s,omitempty"`
}

func (s *Store) Health(ctx context.Context, now time.Time) (map[string]ProviderHealth, error) {
	windowStartMillis := now.Add(-healthWindow).UnixMilli()
	rows, err := s.db.QueryContext(ctx, `SELECT provider,
		COALESCE(MAX(CASE WHEN status < 300 THEN ts END), 0),
		COALESCE(MAX(CASE WHEN `+upstreamFailedSQL+` THEN ts END), 0),
		SUM(CASE WHEN ts >= ? THEN 1 ELSE 0 END),
		SUM(CASE WHEN ts >= ? AND `+upstreamFailedSQL+` THEN 1 ELSE 0 END)
		FROM calls WHERE provider != '' GROUP BY provider`, windowStartMillis, windowStartMillis)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	healthByProvider := map[string]ProviderHealth{}
	for rows.Next() {
		var health ProviderHealth
		var lastOKMillis, lastFailMillis int64
		if err := rows.Scan(&health.Provider, &lastOKMillis, &lastFailMillis, &health.Calls24h, &health.Errors24h); err != nil {
			return nil, err
		}
		if lastOKMillis > 0 {
			health.LastOK = time.UnixMilli(lastOKMillis)
		}
		if lastFailMillis > 0 {
			health.LastFail = time.UnixMilli(lastFailMillis)
		}
		healthByProvider[health.Provider] = health
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.setSpeeds(ctx, windowStartMillis, healthByProvider); err != nil {
		return nil, err
	}
	for provider, health := range healthByProvider {
		if health.LastFail.IsZero() {
			continue
		}
		// Ignored: the failure is still reported, only without its message.
		_ = s.db.QueryRowContext(ctx, `SELECT error FROM calls WHERE provider = ? AND ts = ? AND `+upstreamFailedSQL+` LIMIT 1`,
			provider, health.LastFail.UnixMilli()).Scan(&health.LastError)
		healthByProvider[provider] = health
	}
	return healthByProvider, nil
}

func (s *Store) setSpeeds(ctx context.Context, windowStartMillis int64, healthByProvider map[string]ProviderHealth) error {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, ms, ttfb_ms, out_tokens FROM calls
		WHERE ts >= ? AND provider != '' AND stream = 1 AND status < 400 AND ttfb_ms > 0`, windowStartMillis)
	if err != nil {
		return err
	}
	defer rows.Close()
	ttfbMillisByProvider, outPerSecondByProvider := map[string][]int64{}, map[string][]float64{}
	for rows.Next() {
		var provider string
		var durationMillis, ttfbMillis, outTokens int64
		if err := rows.Scan(&provider, &durationMillis, &ttfbMillis, &outTokens); err != nil {
			return err
		}
		ttfbMillisByProvider[provider] = append(ttfbMillisByProvider[provider], ttfbMillis)
		if outTokens > 0 && durationMillis > ttfbMillis {
			outPerSecond := float64(outTokens) * millisPerSecond / float64(durationMillis-ttfbMillis)
			outPerSecondByProvider[provider] = append(outPerSecondByProvider[provider], outPerSecond)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for provider, health := range healthByProvider {
		health.MedianTTFBMS, health.MedianOutputTokensPerSecond = median(ttfbMillisByProvider[provider]), median(outPerSecondByProvider[provider])
		healthByProvider[provider] = health
	}
	return nil
}
