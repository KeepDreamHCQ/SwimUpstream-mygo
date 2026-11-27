package market

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const hkexCalendarURL = "https://www.hkex.com.hk/News/HKEX-Calendar/Subscribe-Calendar?sc_lang=en"

type HongKongCalendar struct {
	closed   map[string]bool
	halfDays map[string]bool
}

// Sessions reports whether the published calendar covers the date and which sessions are open.
func (c HongKongCalendar) Sessions(day time.Time) (sessions [2]bool, known bool) {
	day = day.In(Beijing)
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return sessions, true
	}
	if !c.covers(day.Year()) {
		return sessions, false
	}
	date := day.Format(time.DateOnly)
	if !c.closed[date] {
		sessions = [2]bool{true, !c.halfDays[date]}
	}
	return sessions, true
}

func (c HongKongCalendar) covers(year int) bool {
	if !c.closed[fmt.Sprintf("%04d-01-01", year)] || !c.closed[fmt.Sprintf("%04d-12-25", year)] {
		return false
	}
	// Check both fixed half-day dates so that a holidays-only feed cannot imply full trading.
	for _, day := range []int{24, 31} {
		date := time.Date(year, time.December, day, 0, 0, 0, 0, Beijing)
		key := date.Format(time.DateOnly)
		if date.Weekday() != time.Saturday && date.Weekday() != time.Sunday && !c.closed[key] && !c.halfDays[key] {
			return false
		}
	}
	return true
}

func (d Data) HongKongCalendar(ctx context.Context) (HongKongCalendar, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := d.readPublicResponse(ctx, "港交所交易日历", hkexCalendarURL, "")
	if err != nil {
		return HongKongCalendar{}, err
	}
	return parseHongKongCalendar(string(body))
}

func parseHongKongCalendar(body string) (HongKongCalendar, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.NewReplacer("\n ", "", "\n\t", "").Replace(body)
	body = strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	if !strings.HasPrefix(body, "BEGIN:VCALENDAR\n") || !strings.HasSuffix(body, "\nEND:VCALENDAR") {
		return HongKongCalendar{}, errors.New("港交所未返回有效日历")
	}
	calendar := HongKongCalendar{closed: make(map[string]bool), halfDays: make(map[string]bool)}
	years := make(map[int]bool)
	for event := range strings.SplitSeq(body, "BEGIN:VEVENT\n") {
		content, _, ok := strings.Cut(event, "\nEND:VEVENT")
		if !ok {
			continue
		}
		var startProperty, start, summary string
		for line := range strings.SplitSeq(content, "\n") {
			property, value, _ := strings.Cut(line, ":")
			switch {
			case property == "DTSTART" || strings.HasPrefix(property, "DTSTART;"):
				startProperty, start = property, value
			case property == "SUMMARY":
				summary = value
			}
		}
		closed := strings.HasPrefix(summary, "Hong Kong Public Holidays - ")
		halfDay := strings.HasPrefix(summary, "Trading Information: Securities & Derivatives - Half-Day Trading Day - ")
		if !closed && !halfDay {
			continue
		}
		var date time.Time
		var err error
		switch {
		case len(start) == 8:
			date, err = time.ParseInLocation("20060102", start, Beijing)
		case strings.HasSuffix(start, "Z"):
			date, err = time.Parse("20060102T150405Z", start)
			date = date.In(Beijing)
		case startProperty == "DTSTART" || startProperty == "DTSTART;TZID=Asia/Hong_Kong":
			date, err = time.ParseInLocation("20060102T150405", start, Beijing)
		default:
			err = errors.New("未知日历日期格式")
		}
		if err != nil {
			return HongKongCalendar{}, fmt.Errorf("港交所日历日期无效 · %w", err)
		}
		key := date.Format(time.DateOnly)
		if closed {
			calendar.closed[key] = true
		} else {
			calendar.halfDays[key] = true
		}
		years[date.Year()] = true
	}
	for year := range years {
		if calendar.covers(year) {
			return calendar, nil
		}
	}
	return HongKongCalendar{}, errors.New("港交所日历缺少完整年度的休市和半日市数据")
}
