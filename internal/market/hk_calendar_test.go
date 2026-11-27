package market

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const testHKCalendar = `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
DTSTART;VALUE=DATE:20260101
SUMMARY:Hong Kong Public Holidays - The first day of January
END:VEVENT
BEGIN:VEVENT
DTSTART:20260215T160000Z
SUMMARY:Trading Information: Securities & Derivatives - Half-Day
  Trading Day - Afternoon Session is Closed on Lunar New Year's Eve
END:VEVENT
BEGIN:VEVENT
DTSTART;VALUE=DATE:20261002
SUMMARY:Chinese Mainland Public Holidays - National Day holiday
END:VEVENT
BEGIN:VEVENT
DTSTART:20261223T160000Z
SUMMARY:Trading Information: Securities & Derivatives - Half-Day Trading Day - Afternoon Session is Closed on Christmas's Eve
END:VEVENT
BEGIN:VEVENT
DTSTART;VALUE=DATE:20261225
SUMMARY:Hong Kong Public Holidays - Christmas Day
END:VEVENT
BEGIN:VEVENT
DTSTART;TZID=Asia/Hong_Kong:20261231T000000
SUMMARY:Trading Information: Securities & Derivatives - Half-Day Trading Day - Afternoon Session is Closed on New Year's Eve
END:VEVENT
BEGIN:VEVENT
DTSTART;VALUE=DATE:20270101
SUMMARY:Hong Kong Public Holidays - The first day of January
END:VEVENT
END:VCALENDAR
`

func TestHongKongCalendarUsesHongKongDatesAndRequiresCoverage(t *testing.T) {
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != hkexCalendarURL {
			t.Fatalf("unexpected request: %s", req.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(strings.ReplaceAll(testHKCalendar, "\n", "\r\n"))),
		}, nil
	})
	calendar, err := feed.HongKongCalendar(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		date      string
		sessions  [2]bool
		available bool
	}{
		{"2026-02-16", [2]bool{true, false}, true},
		{"2026-10-02", [2]bool{true, true}, true},
		{"2026-12-23", [2]bool{true, true}, true},
		{"2026-12-24", [2]bool{true, false}, true},
		{"2026-12-25", [2]bool{}, true},
		{"2026-12-26", [2]bool{}, true},
		{"2026-12-31", [2]bool{true, false}, true},
		{"2027-01-04", [2]bool{}, false},
	} {
		t.Run(tc.date, func(t *testing.T) {
			date, err := time.ParseInLocation(time.DateOnly, tc.date, Beijing)
			if err != nil {
				t.Fatal(err)
			}
			if sessions, known := calendar.Sessions(date.UTC()); sessions != tc.sessions || known != tc.available {
				t.Fatalf("sessions = %v, known = %v", sessions, known)
			}
		})
	}
}

func TestHongKongCalendarRejectsMissingHalfDaysAndMalformedDates(t *testing.T) {
	for _, body := range []string{
		"<html>offline</html>",
		strings.ReplaceAll(testHKCalendar, "Half-Day Trading Day", "Other Event"),
		strings.ReplaceAll(testHKCalendar, "20260215T160000Z", "not-a-date"),
	} {
		if _, err := parseHongKongCalendar(body); err == nil {
			t.Fatal("accepted an invalid Hong Kong trading calendar")
		}
	}
}
