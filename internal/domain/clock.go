package domain

import "time"

// SpokenClock is the layout a time of day is shown to a person in: 8:00am.
const SpokenClock = "3:04pm"

// Spoken turns a stored local HH:MM into the way it is shown. Anything else
// comes back as it is.
func Spoken(hhmm string) string {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return hhmm
	}
	return t.Format(SpokenClock)
}
