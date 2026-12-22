package docsbot_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// almaty stands for the service zone: UTC+5, ahead of UTC, so "today" there
// differs from UTC's in the evening.
func almaty() *time.Location { return time.FixedZone("UTC+5", 5*60*60) }

func day(y int, m time.Month, d int) docsbot.Date { return docsbot.Date{Year: y, Month: m, Day: d} }

// An expiry is a real calendar date written Д.М.ГГГГ, at least tomorrow in the
// service zone and at most MaxExpiryYears ahead.
func TestParseExpiry(t *testing.T) {
	// 22.12.2026 20:30 UTC is already 23.12.2026 01:30 in the service zone.
	nearMidnight := time.Date(2026, 12, 22, 20, 30, 0, 0, time.UTC)
	midday := time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		text    string
		now     time.Time
		want    docsbot.Date
		wantErr error
	}{
		{"two-digit day and month", "31.12.2027", midday, day(2027, 12, 31), nil},
		{"single digits, spaces around", "  1.2.2027 ", midday, day(2027, 2, 1), nil},
		{"29 February of a leap year", "29.02.2028", midday, day(2028, 2, 29), nil},
		{"29 February of a common year", "29.02.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"31 February", "31.02.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"month 13", "01.13.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"day zero", "00.12.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"two-digit year", "31.12.27", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"other separator", "31/12/2027", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"garbage", "завтра", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"empty", "", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"three-digit day", "031.12.2027", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"sign", "+1.12.2027", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"day zero of a single digit", "0.1.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"month zero", "01.00.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"31 April", "31.04.2027", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"29 February 2100 is not a date, before it is too far", "29.02.2100", midday, docsbot.Date{}, docsbot.ErrExpiryNoSuchDate},
		{"1.1.2030", "1.1.2030", midday, day(2030, 1, 1), nil},
		{"year zero", "01.01.0000", midday, docsbot.Date{}, docsbot.ErrExpiryPast},
		{"year beyond the horizon", "01.01.9999", midday, docsbot.Date{}, docsbot.ErrExpiryTooFar},
		{"spaces inside", "1. 1. 2030", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"newline and tab around", "\t31.12.2027\n", midday, day(2027, 12, 31), nil},
		{"a second line", "31.12.2027\n1.1.2028", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"html", "<b>31.12.2027</b>", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"control characters", "31.12.2027\x00", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"non-ASCII digits", "٣١.12.2027", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"full-width digits", "３１.１２.２０２７", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"dot only", "..", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"four parts", "1.1.2030.", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"very long input", strings.Repeat("1.", 50000) + "2030", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"very long digits", strings.Repeat("1", 100000) + ".1.2030", midday, docsbot.Date{}, docsbot.ErrExpiryFormat},
		{"the first moment of the zone's tomorrow", "23.12.2026", time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC), docsbot.Date{}, docsbot.ErrExpiryPast},
		{"yesterday", "21.12.2026", midday, docsbot.Date{}, docsbot.ErrExpiryPast},
		{"today", "22.12.2026", midday, docsbot.Date{}, docsbot.ErrExpiryPast},
		{"tomorrow", "23.12.2026", midday, day(2026, 12, 23), nil},
		{"tomorrow in UTC is today in the zone", "23.12.2026", nearMidnight, docsbot.Date{}, docsbot.ErrExpiryPast},
		{"the day after in the zone", "24.12.2026", nearMidnight, day(2026, 12, 24), nil},
		{"exactly 30 years ahead", "22.12.2056", midday, day(2056, 12, 22), nil},
		{"over 30 years ahead", "23.12.2056", midday, docsbot.Date{}, docsbot.ErrExpiryTooFar},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := docsbot.ParseExpiry(tt.text, tt.now, almaty())

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDate(t *testing.T) {
	_, ok := docsbot.NewDate(2028, time.February, 29)
	require.True(t, ok, "leap day")
	_, ok = docsbot.NewDate(2100, time.February, 29)
	require.False(t, ok, "2100 is not a leap year")
	require.Equal(t, day(2028, 3, 1), day(2028, 2, 29).AddDays(1))
	require.Equal(t, day(2027, 1, 1), day(2026, 12, 31).AddDays(1))
	require.Equal(t, day(2027, 11, 30), day(2027, 12, 30).AddDays(-30))
	require.True(t, day(2027, 1, 1).After(day(2026, 12, 31)))
	require.False(t, day(2026, 12, 31).After(day(2026, 12, 31)))
	require.Equal(t, day(2026, 12, 23), docsbot.DateOf(time.Date(2026, 12, 22, 20, 30, 0, 0, time.UTC).In(almaty())))
}
