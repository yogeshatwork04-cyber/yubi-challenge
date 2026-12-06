package bond

import (
	"encoding/json"
	"fmt"
	"time"
)

// Date is a civil Gregorian date without a time zone. The zero value is unset.
type Date int32

const unixEpochSerial = 719163

func ParseDate(text string) (Date, error) {
	if len(text) != len(time.DateOnly) {
		return 0, fmt.Errorf("expected an ISO date (YYYY-MM-DD)")
	}
	parsed, err := time.Parse(time.DateOnly, text)
	if err != nil || parsed.Year() < 1 {
		return 0, fmt.Errorf("invalid Gregorian date %q", text)
	}
	return fromTime(parsed), nil
}

func fromTime(date time.Time) Date {
	return Date(date.Unix()/86400 + unixEpochSerial)
}

func civilDate(year int, month time.Month, day int) Date {
	return fromTime(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
}

func (d Date) time() time.Time {
	return time.Unix((int64(d)-unixEpochSerial)*86400, 0).UTC()
}

func (d Date) valid() bool {
	return d >= 1 && d <= 3652059
}

func (d Date) String() string {
	if d == 0 {
		return ""
	}
	return d.time().Format(time.DateOnly)
}

func (d Date) MarshalJSON() ([]byte, error) {
	if d == 0 {
		return []byte("null"), nil
	}
	if !d.valid() {
		return nil, fmt.Errorf("date lies outside year 0001–9999")
	}
	return json.Marshal(d.String())
}

func (d *Date) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("expected an ISO date (YYYY-MM-DD)")
	}
	parsed, err := ParseDate(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

func monthEnd(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
