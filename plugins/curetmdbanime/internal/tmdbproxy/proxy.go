package tmdbproxy

import (
	"encoding/json"
	"net/http"
)

func writeError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]any{"status_message": message, "success": false}); err != nil {
		return
	}
}

// Keep the two embedded episode summaries consistent with the season table.
func remapSummary(show object, key string, links []Episode) error {
	var item object
	if show[key] == nil {
		return nil
	}
	if err := json.Unmarshal(show[key], &item); err != nil {
		return err
	}
	if item == nil {
		return nil
	}
	s, n := item.integer("season_number"), item.integer("episode_number")
	for _, link := range links {
		if link.SourceSeason == s && link.SourceEpisode == n {
			item.renumber(link)
			data, err := json.Marshal(item)
			if err != nil {
				return err
			}
			show[key] = data
			break
		}
	}
	return nil
}
