package web

type CalendarEpisode struct {
	ID         int64  `db:"id"`
	ShowID     int64  `db:"show_id"`
	ShowName   string `db:"show_name"`
	ShowImage  string `db:"show_image"`
	ShowStatus string `db:"show_status"`
	Name       string `db:"name"`
	Number     int    `db:"number"`
	Season     int    `db:"season"`
	AirStamp   int64  `db:"airstamp"`
	Tracking   string `db:"tracking"`
	// Aired is true once the airstamp is in the past (computed, not stored).
	Aired bool `db:"-"`
}

type CalendarDay struct {
	Date        string
	DayName     string
	DisplayDate string
	// IsPast marks days before today, rendered quieter.
	IsPast bool
	// NowIndex is where today's "now" line goes: the first upcoming episode, but only
	// when the day has aired episodes on both sides of it. -1 means no line.
	NowIndex int
	Episodes []CalendarEpisode
}

// nowLineIndex returns the index of the first not-yet-aired episode when it splits the
// list (at least one aired before it), or -1. Episodes must be sorted by airstamp.
func nowLineIndex(episodes []CalendarEpisode) int {
	for i, ep := range episodes {
		if !ep.Aired {
			if i == 0 {
				return -1
			}
			return i
		}
	}
	return -1
}

type CalendarData struct {
	Days          []CalendarDay
	WeekStart     string
	WeekEnd       string
	PrevWeek      string
	NextWeek      string
	Today         string
	IsCurrentWeek bool
}
