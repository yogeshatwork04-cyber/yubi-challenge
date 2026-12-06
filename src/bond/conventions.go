package bond

import (
	"fmt"
	"math"
	"time"
)

type BusinessDayConvention string

const (
	Unadjusted        BusinessDayConvention = "UNADJUSTED"
	Following         BusinessDayConvention = "FOLLOWING"
	ModifiedFollowing BusinessDayConvention = "MODIFIED_FOLLOWING"
	Preceding         BusinessDayConvention = "PRECEDING"
	ModifiedPreceding BusinessDayConvention = "MODIFIED_PRECEDING"
)

// Calendar is immutable after construction. Its zero value excludes weekends.
type Calendar struct {
	holidays map[Date]struct{}
}

func NewCalendar(holidays []Date) (Calendar, error) {
	if len(holidays) > 10000 {
		return Calendar{}, fmt.Errorf("calendar accepts at most 10000 holidays")
	}
	calendar := Calendar{holidays: make(map[Date]struct{}, len(holidays))}
	for _, holiday := range holidays {
		if !holiday.valid() {
			return Calendar{}, fmt.Errorf("calendar contains an invalid holiday")
		}
		calendar.holidays[holiday] = struct{}{}
	}
	return calendar, nil
}

func (c Calendar) IsBusinessDay(date Date) bool {
	if !date.valid() {
		return false
	}
	// Gregorian serial day 1 is a Monday, with Sunday at remainder 0.
	weekday := date % 7
	if weekday == 0 || weekday == 6 {
		return false
	}
	_, holiday := c.holidays[date]
	return !holiday
}

// Shift moves by business days, excluding the starting date from the count.
func (c Calendar) Shift(date Date, businessDays int) (Date, error) {
	if !date.valid() || businessDays < -366 || businessDays > 366 {
		return 0, fmt.Errorf("invalid date or business-day shift")
	}
	direction := Date(1)
	if businessDays < 0 {
		direction = -1
		businessDays = -businessDays
	}
	// Bound pathological calendars so a large holiday set cannot stall processing.
	for elapsed := 0; businessDays > 0; elapsed++ {
		if elapsed >= 366 {
			return 0, fmt.Errorf("calendar shift exceeds 366 calendar days")
		}
		date += direction
		if !date.valid() {
			return 0, fmt.Errorf("calendar shift exceeds the supported date range")
		}
		if c.IsBusinessDay(date) {
			businessDays--
		}
	}
	return date, nil
}

func (c Calendar) Adjust(date Date, convention BusinessDayConvention) (Date, error) {
	if !date.valid() {
		return 0, fmt.Errorf("invalid payment date")
	}
	switch convention {
	case "", Unadjusted:
		return date, nil
	case Following, ModifiedFollowing, Preceding, ModifiedPreceding:
	default:
		return 0, fmt.Errorf("unknown business-day convention %q", convention)
	}
	if c.IsBusinessDay(date) {
		return date, nil
	}
	direction := 1
	if convention == Preceding || convention == ModifiedPreceding {
		direction = -1
	}
	adjusted, err := c.Shift(date, direction)
	if err != nil {
		return 0, err
	}
	modified := convention == ModifiedFollowing || convention == ModifiedPreceding
	if modified && crossesMonth(date, adjusted) {
		adjusted, err = c.Shift(date, -direction)
	}
	return adjusted, err
}

func crossesMonth(from, to Date) bool {
	startYear, startMonth, _ := from.time().Date()
	endYear, endMonth, _ := to.time().Date()
	return startYear != endYear || startMonth != endMonth
}

type DayCount string

const (
	Actual365Fixed DayCount = "ACT/365F"
	Actual360      DayCount = "ACT/360"
	ActualISDA     DayCount = "ACT/ACT-ISDA"
	ActualICMA     DayCount = "ACT/ACT-ICMA"
	ThirtyEuropean DayCount = "30E/360"
	ThirtyUS       DayCount = "30U/360"
)

func (dayCount DayCount) supported() bool {
	switch dayCount {
	case Actual365Fixed, Actual360, ActualISDA, ActualICMA, ThirtyEuropean, ThirtyUS:
		return true
	}
	return false
}

// Both dates are unadjusted contractual dates; the end date is excluded.
func (dayCount DayCount) fraction(start, end Date, grid couponGrid) float64 {
	if end <= start {
		return 0
	}
	switch dayCount {
	case Actual365Fixed:
		return float64(end-start) / 365
	case Actual360:
		return float64(end-start) / 360
	case ActualISDA:
		return actualISDA(start, end)
	case ActualICMA:
		return grid.periods(start, end) / float64(grid.frequency)
	case ThirtyEuropean, ThirtyUS:
		return thirty360(start, end, dayCount == ThirtyUS, grid.endOfMonth)
	}
	panic("day count must be validated during preparation")
}

func actualISDA(start, end Date) float64 {
	var fraction float64
	for year := start.time().Year(); start < end; year++ {
		yearStart := civilDate(year, time.January, 1)
		nextYear := civilDate(year+1, time.January, 1)
		partEnd := min(end, nextYear)
		fraction += float64(partEnd-start) / float64(nextYear-yearStart)
		start = partEnd
	}
	return fraction
}

func thirty360(start, end Date, us, endOfMonth bool) float64 {
	y1, m1, d1 := start.time().Date()
	y2, m2, d2 := end.time().Date()
	if us {
		firstFebEnd := endOfMonth && m1 == time.February && d1 == monthEnd(y1, m1)
		secondFebEnd := endOfMonth && m2 == time.February && d2 == monthEnd(y2, m2)
		if firstFebEnd && secondFebEnd {
			d2 = 30
		}
		if firstFebEnd || d1 == 31 {
			d1 = 30
		}
		if d2 == 31 && d1 == 30 {
			d2 = 30
		}
	} else {
		d1, d2 = min(d1, 30), min(d2, 30)
	}
	return float64(360*(y2-y1)+30*int(m2-m1)+d2-d1) / 360
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
