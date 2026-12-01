package updatecore

// UpdateInfo preserves existing Wails bindings while all work uses Service.
type UpdateInfo struct {
	HasUpdate      bool   `json:"hasUpdate"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseName    string `json:"releaseName"`
	ReleaseNotes   string `json:"releaseNotes"`
	ReleaseURL     string `json:"releaseUrl"`
	DownloadURL    string `json:"downloadUrl"`
	AssetName      string `json:"assetName"`
	AssetSize      int64  `json:"assetSize"`
}

func (s *Service) LegacyInfo() *UpdateInfo {
	state := s.GetState()
	for _, v := range state.Items {
		if v.ID == "app" {
			return &UpdateInfo{HasUpdate: v.State == "available", CurrentVersion: v.Current, LatestVersion: v.Latest, ReleaseNotes: v.Notes, ReleaseURL: v.Page, AssetSize: v.Size}
		}
	}
	return nil
}
