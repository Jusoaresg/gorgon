package service

import (
	"time"

	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
)

const EpisodeBusyMessage = "Gorgon is still working on this download. Try again in a few seconds."

// ManualPickWaitLimit is how long a manual pick waits for an automatic search or
// import on the same episodes. It is a variable so tests can shorten it.
var ManualPickWaitLimit = 15 * time.Second

// LockForManualPick keeps automatic searches and imports away from the episodes
// while a release picked by the user is added and saved.
func LockForManualPick(episodes ...model.Episode) (func(), bool) {
	ids := make([]int64, 0, len(episodes))
	for _, ep := range episodes {
		ids = append(ids, ep.ID)
	}
	return concurrency.LockEpisodesWithin(ManualPickWaitLimit, ids...)
}
