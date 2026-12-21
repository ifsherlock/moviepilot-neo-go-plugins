package aisubtitle

// Redacted copies a partition without exposing or modifying its configured keys.
func (c Config) Redacted() Config {
	c.Profiles = append([]Profile{}, c.Profiles...)
	for i := range c.Profiles {
		for _, e := range []*Endpoint{&c.Profiles[i].Transcription, &c.Profiles[i].Translation} {
			e.APIKeyConfigured = e.APIKey != ""
			e.APIKey = ""
		}
	}
	return c
}

// PreserveSecrets resolves redacted editor fields before application validation.
func PreserveSecrets(raw map[string]any, old Config) {
	profiles, ok := raw["profiles"].([]any)
	if !ok {
		return
	}
	for _, item := range profiles {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for _, prior := range old.Profiles {
			if p["id"] != prior.ID {
				continue
			}
			for name, endpoint := range map[string]Endpoint{"transcription": prior.Transcription, "translation": prior.Translation} {
				fields, ok := p[name].(map[string]any)
				if !ok {
					continue
				}
				if fields["clear_api_key"] == true {
					fields["api_key"] = ""
				} else if fields["api_key"] == nil || fields["api_key"] == "" {
					fields["api_key"] = endpoint.APIKey
				}
				delete(fields, "clear_api_key")
				delete(fields, "api_key_configured")
			}
		}
	}
}
