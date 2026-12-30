package schema

type ChangeEpisodeTrackingRequest struct {
	EpisodeIds []int  `json:"episode_ids"`
	Tracking   string `json:"tracking"`
	// KeepExisting only matters when Tracking is "wanted". Episodes that are already
	// downloaded or downloading then keep their status, torrent and files. Without
	// it, "wanted" discards the current download so another one can be found.
	KeepExisting bool `json:"keep_existing"`
}
