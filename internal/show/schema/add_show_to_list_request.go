package show

type AddShowToListRequest struct {
	Id           int    `json:"id"`
	TrackingType string `json:"tracking_type"`
	ScanExisting bool   `json:"scan_existing"`
}
