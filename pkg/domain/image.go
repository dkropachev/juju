package domain

// Image represents an inline image with a data URL and MIME type.
type Image struct {
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
}
