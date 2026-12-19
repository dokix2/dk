package coretools

// Distribution is a single uncompressed dk executable. Both identifiers
// are part of the approved plan, even when the publisher reuses a filename.
type Distribution struct {
	Source    string `json:"source"`
	Version   string `json:"version"`
	ReleaseID int64  `json:"release_id"`
	AssetID   int64  `json:"asset_id"`
	Name      string `json:"asset"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
}
