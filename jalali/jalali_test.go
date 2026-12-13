package jalali

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// tehranAt is a wall-clock instant in Tehran.
func tehranAt(year int, month time.Month, day, hour, minute, second int) time.Time {
	return time.Date(year, month, day, hour, minute, second, 0, Tehran)
}

func TestFromGregorianAnchors(t *testing.T) {
	// Reference: jalaali-js over the same Gregorian dates.
	cases := []struct {
		name       string
		gy         int
		gm         time.Month
		gd         int
		jy, jm, jd int
	}{
		{"1403 Esfand 30 (leap year's last day)", 2025, time.March, 20, 1403, 12, 30},
		{"1403 Esfand 1", 2025, time.February, 19, 1403, 12, 1},
		{"Nowruz 1404", 2025, time.March, 21, 1404, 1, 1},
		{"1404 Esfand 29 (non-leap year's last day)", 2026, time.March, 20, 1404, 12, 29},
		{"Nowruz 1405", 2026, time.March, 21, 1405, 1, 1},
		{"Azar 1405 first day", 2026, time.November, 22, 1405, 9, 1},
		{"Azar 1405 last day", 2026, time.December, 21, 1405, 9, 30},
		{"Dey 1405 first day", 2026, time.December, 22, 1405, 10, 1},
		{"Dey 1405 last day", 2027, time.January, 20, 1405, 10, 30},
		{"Bahman 1405 first day", 2027, time.January, 21, 1405, 11, 1},
		{"Bahman 1405 last day", 2027, time.February, 19, 1405, 11, 30},
		{"Esfand 1405 first day", 2027, time.February, 20, 1405, 12, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := FromGregorian(c.gy, c.gm, c.gd)
			require.NoError(t, err)
			require.Equal(t, [3]int{c.jy, c.jm, c.jd}, [3]int{d.Year, d.Month, d.Day})
		})
	}
}

func TestFromGregorianRejectsYearsOutsideTheLeapTable(t *testing.T) {
	_, err := FromGregorian(4000, time.January, 1)
	require.ErrorIs(t, err, ErrYearOutOfRange)
}

func TestMonthStartBoundaries(t *testing.T) {
	cases := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			"last second of Dey 1405 is still Dey",
			tehranAt(2027, time.January, 20, 23, 59, 59),
			tehranAt(2026, time.December, 22, 0, 0, 0),
		},
		{
			"first second of Bahman 1405 starts Bahman",
			tehranAt(2027, time.January, 21, 0, 0, 0),
			tehranAt(2027, time.January, 21, 0, 0, 0),
		},
		{
			"first day of Dey 1405",
			tehranAt(2026, time.December, 22, 12, 0, 0),
			tehranAt(2026, time.December, 22, 0, 0, 0),
		},
		{
			"last second of Azar 1405 is still Azar",
			tehranAt(2026, time.December, 21, 23, 59, 59),
			tehranAt(2026, time.November, 22, 0, 0, 0),
		},
		{
			"last second of Esfand 1403 (leap year) is still Esfand",
			tehranAt(2025, time.March, 20, 23, 59, 59),
			tehranAt(2025, time.February, 19, 0, 0, 0),
		},
		{
			"Nowruz 1404 starts Farvardin",
			tehranAt(2025, time.March, 21, 0, 0, 0),
			tehranAt(2025, time.March, 21, 0, 0, 0),
		},
		{
			"last second of Esfand 1404 (non-leap year) is still Esfand",
			tehranAt(2026, time.March, 20, 23, 59, 59),
			tehranAt(2026, time.February, 20, 0, 0, 0),
		},
		{
			"Nowruz 1405 starts Farvardin",
			tehranAt(2026, time.March, 21, 0, 0, 0),
			tehranAt(2026, time.March, 21, 0, 0, 0),
		},
		{
			"second-last day of Esfand 1403 (leap year) is still Esfand",
			tehranAt(2025, time.March, 19, 12, 0, 0),
			tehranAt(2025, time.February, 19, 0, 0, 0),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := MonthStart(c.now)
			require.NoError(t, err)
			require.True(t, c.want.Equal(got), "want %s, got %s", c.want, got)
		})
	}
}

// The Jalali month follows Tehran's clock (UTC+3:30), not UTC's: the instant
// 20:30 UTC on 20 January 2027 is already Bahman in Tehran.
func TestMonthStartIsTehranNotUTC(t *testing.T) {
	// 2027-01-20 20:29:59 UTC is 23:59:59 in Tehran: still Dey.
	beforeBoundary := time.Date(2027, time.January, 20, 20, 29, 59, 0, time.UTC)
	got, err := MonthStart(beforeBoundary)
	require.NoError(t, err)
	require.True(t, tehranAt(2026, time.December, 22, 0, 0, 0).Equal(got), "got %s", got)

	// 2027-01-20 20:30:00 UTC is 00:00 in Tehran: Bahman has started.
	atBoundary := time.Date(2027, time.January, 20, 20, 30, 0, 0, time.UTC)
	got, err = MonthStart(atBoundary)
	require.NoError(t, err)
	require.True(t, tehranAt(2027, time.January, 21, 0, 0, 0).Equal(got), "got %s", got)
}
