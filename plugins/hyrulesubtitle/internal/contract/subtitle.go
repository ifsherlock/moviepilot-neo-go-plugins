// Package contract defines the application types shared by subtitle generation and writeback.
package contract

const (
	Version         = 1
	HyrulePlugin    = "HyruleSubtitle"
	AIPlugin        = "AISubtitle"
	ActionGenerate  = "generate_subtitle"
	ActionCompleted = "subtitle_completed"
)

// Media identifies a file through the host storage bridge, without storage credentials.
type Media struct {
	Path       string `json:"path"`
	Storage    string `json:"storage"`
	PickCode   string `json:"pick_code,omitempty"`
	Title      string `json:"title,omitempty"`
	Year       string `json:"year,omitempty"`
	Type       string `json:"type,omitempty"`
	TMDBID     int    `json:"tmdb_id,omitempty"`
	Season     int    `json:"season,omitempty"`
	Episode    int    `json:"episode,omitempty"`
	TransferID int64  `json:"transfer_id,omitempty"`
}

// Subtitle carries a generated or uploaded subtitle, using JSON base64 for Content.
type Subtitle struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Format   string `json:"format"`
	Content  []byte `json:"content,omitempty"`
	Path     string `json:"path,omitempty"`
}

// GenerateRequest is accepted quickly; transcription runs in the internal AI queue.
type GenerateRequest struct {
	Version            int       `json:"version"`
	RequestID          string    `json:"request_id"`
	Media              Media     `json:"media"`
	ProfileID          string    `json:"profile_id,omitempty"`
	SourceLanguage     string    `json:"source_language,omitempty"`
	TargetLanguage     string    `json:"target_language,omitempty"`
	Translate          bool      `json:"translate"`
	Bilingual          bool      `json:"bilingual"`
	Callback           bool      `json:"callback"`
	SourceSubtitle     *Subtitle `json:"source_subtitle,omitempty"`
	CallbackPlugin     string    `json:"callback_plugin,omitempty"`
	SourcePolicy       string    `json:"source_policy,omitempty"`
	LanguagePreference string    `json:"language_preference,omitempty"`
	ReuseJobID         string    `json:"reuse_job_id,omitempty"`
	AlignTimeline      bool      `json:"align_timeline,omitempty"`
}

// Receipt identifies an accepted task and lets the caller query progress.
type Receipt struct {
	JobID     string `json:"job_id"`
	RequestID string `json:"request_id"`
	State     string `json:"state"`
}

// Completion is idempotently consumed by Hyrule before subtitle writeback.
type Completion struct {
	Version        int        `json:"version"`
	RequestID      string     `json:"request_id"`
	JobID          string     `json:"job_id"`
	Media          Media      `json:"media"`
	Subtitles      []Subtitle `json:"subtitles"`
	ResolvedSource string     `json:"resolved_source,omitempty"`
	SourceLanguage string     `json:"source_language,omitempty"`
	Error          string     `json:"error,omitempty"`
}
