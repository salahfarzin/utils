// Package jalali converts Gregorian dates to the Jalali (Persian) calendar and
// finds the start of a Jalali month on Tehran's clock.
//
// It ports the arithmetic of jalaali-js (the 33-year leap cycle, with the
// breaks below), the library the dashboard and psychometrist use, so the three
// agree on where a month starts. Iranian banks apply card limits per Jalali
// month in Tehran, which is what MonthStart is for.
package jalali

import (
	"errors"
	"time"
)

const (
	tehranZoneName = "Asia/Tehran"
	// Iran has observed no daylight saving since 2022, so a fixed +03:30 is
	// correct if the zone database is missing from the host.
	tehranFallbackOffset = 3*3600 + 30*60

	epochOffset = 621
	firstDay    = 186
)

// leapBreaks are the Jalali years where the 33-year leap cycle restarts.
var leapBreaks = []int{
	-61, 9, 38, 199, 426, 686, 756, 818, 1111, 1181, 1210,
	1635, 2060, 2097, 2192, 2262, 2324, 2394, 2456, 3178,
}

// ErrYearOutOfRange is returned for a year the leap table doesn't cover.
var ErrYearOutOfRange = errors.New("jalali year out of range")

// Tehran is Iran's clock. The zone is loaded once; the fallback keeps callers
// working on hosts without zone data.
var Tehran = loadTehran()

func loadTehran() *time.Location {
	loc, err := time.LoadLocation(tehranZoneName)
	if err != nil {
		return time.FixedZone("IRST", tehranFallbackOffset)
	}
	return loc
}

// Date is a Jalali date: Month 1 is Farvardin, 12 is Esfand.
type Date struct {
	Year, Month, Day int
}

// FromGregorian returns the Jalali date of a Gregorian date.
func FromGregorian(gy int, gm time.Month, gd int) (Date, error) {
	jdn := gregorianToJDN(gy, int(gm), gd)
	year := jdnToGregorianYear(jdn)
	jy := year - epochOffset
	leap, march, err := yearCycle(jy)
	if err != nil {
		return Date{}, err
	}
	k := jdn - gregorianToJDN(year, 3, march)
	if k >= 0 {
		if k <= 185 {
			return Date{jy, 1 + div(k, 31), mod(k, 31) + 1}, nil
		}
		k -= firstDay
	} else {
		jy--
		k += 179
		if leap == 1 {
			k++
		}
	}
	return Date{jy, 7 + div(k, 30), mod(k, 30) + 1}, nil
}

// Of returns the Jalali date of t on its own clock (t's location).
func Of(t time.Time) (Date, error) {
	y, m, d := t.Date()
	return FromGregorian(y, m, d)
}

// MonthStart is the first instant of t's Jalali month, midnight in Tehran.
// The Jalali day of month is jd, so stepping back jd-1 Gregorian days from
// t's day in Tehran lands on the month's first day.
func MonthStart(t time.Time) (time.Time, error) {
	local := t.In(Tehran)
	d, err := Of(local)
	if err != nil {
		return time.Time{}, err
	}
	year, month, day := local.Date()
	return time.Date(year, month, day-(d.Day-1), 0, 0, 0, 0, Tehran), nil
}

// div and mod are jalaali-js's: division truncates toward zero and mod takes
// the dividend's sign. The conversion's constants depend on exactly that, so
// don't swap in floor division.
func div(a, b int) int {
	return a / b
}

func mod(a, b int) int {
	return a % b
}

// gregorianToJDN is the Julian Day Number of a Gregorian date.
func gregorianToJDN(gy, gm, gd int) int {
	d := div((gy+div(gm-8, 6)+100100)*1461, 4) +
		div(153*mod(gm+9, 12)+2, 5) + gd - 34840408
	return d - div(div(gy+100100+div(gm-8, 6), 100)*3, 4) + 752
}

// jdnToGregorianYear is the Gregorian year of a Julian Day Number.
func jdnToGregorianYear(jdn int) int {
	j := 4*jdn + 139361631
	j += div(div(4*jdn+183187720, 146097)*3, 4)*4 - 3908
	i := div(mod(j, 1461), 4)*5 + 308
	month := mod(div(i, 153), 12) + 1
	return div(j, 1461) - 100100 + div(8-month, 6)
}

// yearCycle returns the number of years since the last leap year (0 to 4, 0
// meaning jy is leap) and the March day of Farvardin 1 in the Gregorian year
// gy = jy + 621.
func yearCycle(jy int) (leap, march int, err error) {
	bl := len(leapBreaks)
	if jy < leapBreaks[0] || jy >= leapBreaks[bl-1] {
		return 0, 0, ErrYearOutOfRange
	}
	gy := jy + epochOffset
	leapJ := -14
	jp := leapBreaks[0]
	jump := 0
	for i := 1; i < bl; i++ {
		jm := leapBreaks[i]
		jump = jm - jp
		if jy < jm {
			break
		}
		leapJ += div(jump, 33)*8 + div(mod(jump, 33), 4)
		jp = jm
	}
	n := jy - jp
	leapJ += div(n, 33)*8 + div(mod(n, 33)+3, 4)
	if mod(jump, 33) == 4 && jump-n == 4 {
		leapJ++
	}
	leapG := div(gy, 4) - div((div(gy, 100)+1)*3, 4) - 150
	march = 20 + leapJ - leapG

	if jump-n < 6 {
		n = n - jump + div(jump+4, 33)*33
	}
	leap = mod(mod(n+1, 33)-1, 4)
	if leap == -1 {
		leap = 4
	}
	return leap, march, nil
}
