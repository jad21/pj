package model

import "time"

type Project struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Branch      string `json:"branch"`
	Commit      string `json:"commit"`
	LastUpdated int64  `json:"last_updated"`
	SizeBytes   int64  `json:"size_bytes"`
}

func (p Project) LastUpdatedTime() time.Time {
	if p.LastUpdated <= 0 {
		return time.Time{}
	}
	return time.Unix(p.LastUpdated, 0)
}
