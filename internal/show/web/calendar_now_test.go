package web

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNowLineIndex(t *testing.T) {
	aired := CalendarEpisode{Aired: true}
	upcoming := CalendarEpisode{Aired: false}

	assert.Equal(t, -1, nowLineIndex(nil))
	assert.Equal(t, -1, nowLineIndex([]CalendarEpisode{aired}), "single episode: no line")
	assert.Equal(t, -1, nowLineIndex([]CalendarEpisode{upcoming}), "single episode: no line")
	assert.Equal(t, -1, nowLineIndex([]CalendarEpisode{aired, aired}), "all aired: no line")
	assert.Equal(t, -1, nowLineIndex([]CalendarEpisode{upcoming, upcoming}), "none aired: no line")
	assert.Equal(t, 1, nowLineIndex([]CalendarEpisode{aired, upcoming, upcoming}))
	assert.Equal(t, 2, nowLineIndex([]CalendarEpisode{aired, aired, upcoming}))
}
