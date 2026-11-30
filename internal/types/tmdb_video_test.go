package types

import (
	"testing"
	"time"
)

func Test_IsPublishedToday(t *testing.T) {
	now := time.Now().Local()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")
	lastYear := now.AddDate(-1, 0, 0).Format("2006-01-02")

	cases := []struct {
		name string
		date string
		want bool
	}{
		{"今天上映", today, true},
		{"昨天上映(已上映但不是今天)", yesterday, false},
		{"明天上映(未上映)", tomorrow, false},
		{"去年上映(已上映但不是今天)", lastYear, false},
		{"空上映时间", "", false},
		{"脏数据", "2026/01/01", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &TMDBVideo{DatePublished: c.date}
			if got := v.IsPublishedToday(); got != c.want {
				t.Errorf("IsPublishedToday(%q) = %v, want %v", c.date, got, c.want)
			}
		})
	}
}
