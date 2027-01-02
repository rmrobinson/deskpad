package main

import (
	"fmt"
	"time"
)

// soloistKeyLifetime is how long a Spotify Soloist API key and build remain valid after generation,
// per Spotify's Soloist documentation. There is no API or automation for renewal - only a human,
// logged into the Spotify for Developers dashboard, can generate a new key and download a fresh
// build - so the only thing deskpad can do is surface the deadline well before it becomes an outage.
const soloistKeyLifetime = 90 * 24 * time.Hour

// soloistExpiryWarnWindow is how far ahead of expiry the warning starts appearing.
const soloistExpiryWarnWindow = 14 * 24 * time.Hour

// soloistKeyExpiryWarning returns when a Soloist key issued on issuedOn expires, and - once within
// soloistExpiryWarnWindow of that date, or past it - a human-readable warning naming the next action.
// now is passed explicitly rather than read internally so this is trivially testable.
func soloistKeyExpiryWarning(issuedOn, now time.Time) (expiresAt time.Time, warning string) {
	expiresAt = issuedOn.Add(soloistKeyLifetime)
	remaining := expiresAt.Sub(now)

	switch {
	case remaining <= 0:
		warning = fmt.Sprintf(
			"Soloist API key EXPIRED on %s - generate a new key at developer.spotify.com/dashboard, re-download soloist, and update soloist.key-issued-on",
			expiresAt.Format("2006-01-02"),
		)
	case remaining <= soloistExpiryWarnWindow:
		warning = fmt.Sprintf(
			"Soloist API key expires in %d day(s) (%s) - generate a new key soon at developer.spotify.com/dashboard",
			int(remaining.Hours()/24),
			expiresAt.Format("2006-01-02"),
		)
	}

	return expiresAt, warning
}
