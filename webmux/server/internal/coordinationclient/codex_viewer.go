package coordinationclient

// CodexViewerSelection is the current conversation observed on one private
// Codex TUI connection. An empty observation invalidates the previous one.
// A disconnected connection can retain the last settled journal association.
type CodexViewerSelection struct {
	ThreadID     string
	Path         string
	Disconnected bool
}
