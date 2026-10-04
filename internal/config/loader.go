package config

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type legacyTarget struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func LoadTargets(path string) ([]monitor.Monitor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var raw []legacyTarget
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	monitors := make([]monitor.Monitor, 0, len(raw))
	for _, t := range raw {
		id := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(t.Name), " ", "-"))
		monitors = append(monitors, monitor.Monitor{
			ID:     id,
			Name:   t.Name,
			Type:   monitor.TypeHTTP,
			Target: t.URL,
		})
	}
	return monitors, nil
}
